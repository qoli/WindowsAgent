package actionrun

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/actionlaunch"
	"github.com/qoli/WindowsAgent/internal/actionsequence"
	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
	"github.com/qoli/WindowsAgent/internal/streamaction"
	"github.com/qoli/WindowsAgent/internal/windowsautomation"
	"github.com/qoli/WindowsAgent/internal/windowsexec"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

var errTerminalSeen = errors.New("terminal event seen")

type storeJournal struct{ store *eventstream.Store }

func (j storeJournal) JournalID() string { return j.store.Root() }

func (j storeJournal) Append(ctx context.Context, request eventstream.AppendRequest) (eventstream.Event, error) {
	return j.store.Append(ctx, request)
}

func (j storeJournal) LookupAction(ctx context.Context, id string) (*eventstream.ActionEvents, error) {
	return j.store.LookupAction(ctx, id)
}
func (j storeJournal) PendingActions(ctx context.Context, after string) ([]string, error) {
	return j.store.PendingActions(ctx, after)
}
func (j storeJournal) CheckCursor(ctx context.Context, after uint64) error {
	return j.store.CheckCursor(ctx, after)
}

func (j storeJournal) Stream(ctx context.Context, after uint64, visit func(eventstream.Event) error) error {
	cursor := after
	for {
		events, err := j.store.WaitAfter(ctx, cursor, eventstream.DefaultReplayLimit)
		if err != nil {
			return err
		}
		for _, event := range events {
			cursor = event.Sequence
			if err := visit(event); err != nil {
				return err
			}
		}
	}
}

type fakeExecutor struct {
	started          chan struct{}
	release          chan struct{}
	once             sync.Once
	output           json.RawMessage
	err              error
	emit             bool
	panic            any
	mu               sync.Mutex
	calls            []string
	validationErrors map[string]error
	directResult     inputaction.DirectPressResult
	directErr        error
	directRequest    inputaction.DirectPressRequest
	directStarted    chan struct{}
	directRelease    chan struct{}
	directOnce       sync.Once
}

func (f *fakeExecutor) RunDirectPointer(ctx context.Context, request pointeraction.DirectClickRequest) (pointeraction.DirectClickResult, error) {
	if request.DragTrace != nil {
		request.DragTrace.Steps = []windowsinput.DragStep{{Event: "leftUp", OK: f.directErr == nil}}
	}
	if f.directStarted != nil {
		f.directOnce.Do(func() { close(f.directStarted) })
	}
	if f.directRelease != nil {
		select {
		case <-ctx.Done():
			return pointeraction.DirectClickResult{}, errors.Join(ctx.Err(), f.directErr)
		case <-f.directRelease:
		}
	}
	return pointeraction.DirectClickResult{SchemaVersion: 1, Operation: request.Operation, Foreground: request.ExpectedForeground, Button: "LEFT"}, f.directErr
}

func (f *fakeExecutor) RunDirectKey(ctx context.Context, request inputaction.DirectPressRequest) (inputaction.DirectPressResult, error) {
	f.directRequest = request
	if f.directStarted != nil {
		f.directOnce.Do(func() { close(f.directStarted) })
	}
	if f.directRelease != nil {
		select {
		case <-ctx.Done():
			return inputaction.DirectPressResult{}, errors.Join(ctx.Err(), f.directErr)
		case <-f.directRelease:
		}
	}
	if f.directResult.SchemaVersion == 0 {
		f.directResult = inputaction.DirectPressResult{
			SchemaVersion: 1, Operation: "press", Foreground: request.ExpectedForeground,
			Key: request.Key, Backend: "sendinput-scancode", ScanCode: 71, Extended: true, HoldMS: int64(request.HoldMS),
		}
	}
	return f.directResult, f.directErr
}

type fakeAutomationExecutor struct {
	output  json.RawMessage
	err     error
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

type fakeExecutionExecutor struct {
	result               windowsexec.Result
	err                  error
	started              chan struct{}
	release              chan struct{}
	once                 sync.Once
	cancelErr            error
	returnResultOnCancel bool
}

func (f *fakeExecutionExecutor) Execute(ctx context.Context, _ windowsexec.Request) (windowsexec.Result, error) {
	if f.started != nil {
		f.once.Do(func() { close(f.started) })
	}
	if f.release != nil {
		select {
		case <-f.release:
		case <-ctx.Done():
			if f.returnResultOnCancel {
				return f.result, nil
			}
			if f.cancelErr != nil {
				return windowsexec.Result{}, f.cancelErr
			}
			return windowsexec.Result{}, ctx.Err()
		}
	}
	return f.result, f.err
}

func (f *fakeAutomationExecutor) Run(ctx context.Context, _ *windowsautomation.Package, _ map[string]any, _ windowsautomation.Reporter) (json.RawMessage, error) {
	if f.started != nil {
		f.once.Do(func() { close(f.started) })
	}
	if f.release != nil {
		select {
		case <-f.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return f.output, f.err
}

func (f *fakeExecutor) ValidateAction(invocation scriptlaunch.Invocation) (rules.Action, error) {
	if err := f.validationErrors[invocation.Capability]; err != nil {
		return rules.Action{}, err
	}
	switch invocation.Capability {
	case "game/finite":
		return rules.Action{ID: invocation.Capability, RuleID: "Game.exe", Runtime: rules.WindowsKeyActionRuntimeV1, Execution: rules.ActionExecution{Completion: rules.CompletionReturn}, SequenceEligible: true}, nil
	case "game/detect":
		return rules.Action{ID: invocation.Capability, RuleID: "Game.exe", Runtime: rules.CompositeActionRuntimeV1, Execution: rules.ActionExecution{Completion: rules.CompletionReturn}}, nil
	case "game/linear":
		return rules.Action{ID: invocation.Capability, RuleID: "Game.exe", Runtime: rules.StreamingActionRuntimeV1, Execution: rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: rules.LifecycleLinear, Interruptible: true}, SequenceEligible: true}, nil
	default:
		return rules.Action{}, errors.New("unknown fixture Action")
	}
}

func (f *fakeExecutor) ContractFor(inv scriptlaunch.Invocation) (actionlaunch.Contract, error) {
	actionID := inv.Capability
	action, err := f.ValidateAction(scriptlaunch.Invocation{Capability: actionID, Inputs: map[string]any{}})
	if err != nil {
		return actionlaunch.Contract{}, err
	}
	contract := actionlaunch.Contract{Action: action, Title: actionID, InputSchema: json.RawMessage(`{"type":"object","additionalProperties":true}`)}
	if actionID == "game/detect" {
		contract.OutputSchema = json.RawMessage(`{"type":"boolean"}`)
	}
	return contract, nil
}

func (f *fakeExecutor) RunAction(_ context.Context, invocation scriptlaunch.Invocation) (actionlaunch.Result, error) {
	f.mu.Lock()
	f.calls = append(f.calls, invocation.Capability)
	f.mu.Unlock()
	return actionlaunch.Result{ActionID: invocation.Capability, RuleID: "Game.exe", Runtime: "fixture-v1", Output: json.RawMessage(`{"value":1}`)}, nil
}

func (f *fakeExecutor) RunStreaming(ctx context.Context, invocation scriptlaunch.Invocation, reporter streamaction.Reporter) (actionlaunch.Result, error) {
	f.mu.Lock()
	f.calls = append(f.calls, invocation.Capability)
	f.mu.Unlock()
	if f.emit {
		if _, err := reporter.Emit(ctx, "action.phase.changed", json.RawMessage(`{"phase":"WAITING"}`)); err != nil {
			return actionlaunch.Result{}, err
		}
	}
	// Cancellation tests waiting on started must observe the fixture's initial
	// event already committed, rather than race cancellation against Emit.
	if f.started != nil {
		f.once.Do(func() { close(f.started) })
	}
	if f.panic != nil {
		panic(f.panic)
	}
	if f.release != nil {
		select {
		case <-f.release:
		case <-ctx.Done():
			return actionlaunch.Result{}, ctx.Err()
		}
	}
	return actionlaunch.Result{ActionID: invocation.Capability, RuleID: "Game.exe", Runtime: "fixture-v1", Output: f.output}, f.err
}

func (f *fakeExecutor) callSnapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func TestStreamingActionPanicFailsInvocationWithoutCrashingManager(t *testing.T) {
	executor := &fakeExecutor{panic: "live Action fault"}
	manager, _ := newTestManager(t, executor)
	response, err := manager.Invoke(context.Background(), scriptlaunch.Invocation{Capability: "game/linear", Inputs: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if got := eventTypes(events); strings.Join(got, ",") != "action.started,action.failed" {
		t.Fatalf("event types = %v", got)
	}
	status, err := manager.Get(response.InvocationID)
	if err != nil || status.State != StateFailed || !strings.Contains(status.Error, "live Action fault") {
		t.Fatalf("status = %+v, err = %v", status, err)
	}

	executor.panic = nil
	executor.output = json.RawMessage(`{"done":true}`)
	next, err := manager.Invoke(context.Background(), scriptlaunch.Invocation{Capability: "game/linear", Inputs: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	collectUntilTerminal(t, manager, next.InvocationID, next.Watch.AfterCursor)
	status, err = manager.Get(next.InvocationID)
	if err != nil || status.State != StateCompleted {
		t.Fatalf("manager did not survive panic: status = %+v, err = %v", status, err)
	}
}

func TestFiniteActionReturnsTerminalOutputWithoutEventCallback(t *testing.T) {
	manager, store := newTestManager(t, &fakeExecutor{})
	response, err := manager.Invoke(context.Background(), scriptlaunch.Invocation{Capability: "game/finite", Inputs: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if response.State != StateCompleted || response.Watch != nil || response.Stop != nil || string(response.Output) != `{"value":1}` {
		t.Fatalf("response = %+v", response)
	}
	last, err := store.LastSequence()
	if err != nil || last != 0 {
		t.Fatalf("event sequence = %d, err = %v", last, err)
	}
}

func TestEphemeralStarlarkRunsOutsideRuleAndKeepsRemoteResult(t *testing.T) {
	automation := &fakeAutomationExecutor{output: json.RawMessage(`{"remote":true}`)}
	manager, store := newTestManagerWithAutomation(t, &fakeExecutor{}, automation)
	pkg := testAutomationPackage(t)
	response, err := manager.InvokeStarlark(context.Background(), pkg, map[string]any{"value": "ok"})
	if err != nil {
		t.Fatal(err)
	}
	if response.ActionID != EphemeralStarlarkActionID || response.RuleID != "" || response.Runtime != windowsautomation.RuntimeID || response.State != StateRunning || response.Watch == nil || response.Stop == nil {
		t.Fatalf("response = %+v", response)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if got := strings.Join(eventTypes(events), ","); got != "action.started,action.completed" {
		t.Fatalf("event types = %s", got)
	}
	if events[0].Foreground.ExecutableName != "Game.exe" || events[0].Source.ModuleID != EphemeralStarlarkActionID || !strings.Contains(string(events[0].Payload), pkg.Digest) {
		t.Fatalf("start event = %+v", events[0])
	}
	status, err := manager.Get(response.InvocationID)
	if err != nil || status.State != StateCompleted || status.RuleID != "" || string(status.Output) != `{"remote":true}` {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
	last, err := store.LastSequence()
	if err != nil || last < 2 {
		t.Fatalf("last sequence = %d, err = %v", last, err)
	}
}

func TestEphemeralStarlarkPreservesTypedRuntimeFailure(t *testing.T) {
	automation := &fakeAutomationExecutor{err: &windowsautomation.Error{Code: "PROCESS_START_FAILED", Stage: "starting-process", Cause: errors.New("missing executable")}}
	manager, _ := newTestManagerWithAutomation(t, &fakeExecutor{}, automation)
	response, err := manager.InvokeStarlark(context.Background(), testAutomationPackage(t), map[string]any{"value": "ok"})
	if err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if !strings.Contains(string(events[len(events)-1].Payload), `"errorCode":"PROCESS_START_FAILED"`) ||
		!strings.Contains(string(events[len(events)-1].Payload), `"errorStage":"starting-process"`) {
		t.Fatalf("terminal event = %+v", events[len(events)-1])
	}
	status, err := manager.Get(response.InvocationID)
	if err != nil || status.State != StateFailed || status.ErrorCode != "PROCESS_START_FAILED" || status.ErrorStage != "starting-process" {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
}

func TestDirectKeyInputUsesDurableHostOwnedLifecycle(t *testing.T) {
	executor := &fakeExecutor{}
	manager, _ := newTestManager(t, executor)
	request := inputaction.DirectPressRequest{
		SchemaVersion: inputaction.DirectSchemaVersion,
		ExpectedForeground: inputaction.ExpectedForeground{
			ProcessID: 42, ExecutableName: "Game.exe", ExecutablePath: `C:\Games\Game.exe`,
		},
		Key: "Key_Home", HoldMS: 180,
	}
	response, err := manager.InvokeDirectKey(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if response.ActionID != DirectKeyInputActionID || response.RuleID != "" || response.Runtime != rules.WindowsKeyActionRuntimeV1 ||
		response.State != StateRunning || response.Watch == nil || response.Stop == nil {
		t.Fatalf("response = %+v", response)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if got := strings.Join(eventTypes(events), ","); got != "action.started,action.completed" {
		t.Fatalf("event types = %s", got)
	}
	if events[0].Source.ModuleID != DirectKeyInputActionID || !strings.Contains(string(events[0].Payload), `"key":"Key_Home"`) ||
		!strings.Contains(string(events[0].Payload), `"requestDigest":"`) {
		t.Fatalf("start event = %+v", events[0])
	}
	if executor.directRequest.Key != "Key_Home" || executor.directRequest.HoldMS != 180 {
		t.Fatalf("direct request = %+v", executor.directRequest)
	}
	status, err := manager.Get(response.InvocationID)
	if err != nil || status.State != StateCompleted || status.RuleID != "" || !strings.Contains(string(status.Output), `"operation":"press"`) {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
}

func TestDirectKeyInputPreservesTypedFailure(t *testing.T) {
	executor := &fakeExecutor{directErr: &inputaction.Error{
		Code: "INPUT_FOREGROUND_CHANGED", Stage: "revalidating-foreground", Cause: errors.New("foreground changed"),
	}}
	manager, _ := newTestManager(t, executor)
	response, err := manager.InvokeDirectKey(context.Background(), testDirectKeyRequest())
	if err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if !strings.Contains(string(events[len(events)-1].Payload), `"errorCode":"INPUT_FOREGROUND_CHANGED"`) {
		t.Fatalf("terminal event = %+v", events[len(events)-1])
	}
	status, err := manager.Get(response.InvocationID)
	if err != nil || status.State != StateFailed || status.ErrorCode != "INPUT_FOREGROUND_CHANGED" || status.ErrorStage != "revalidating-foreground" {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
}

func TestDirectKeyInputReleaseFailureOverridesCancellation(t *testing.T) {
	executor := &fakeExecutor{
		directStarted: make(chan struct{}), directRelease: make(chan struct{}),
		directErr: &inputaction.Error{Code: "INPUT_RELEASE_FAILED", Stage: "releasing-input", Cause: errors.New("key up failed")},
	}
	manager, _ := newTestManager(t, executor)
	response, err := manager.InvokeDirectKey(context.Background(), testDirectKeyRequest())
	if err != nil {
		t.Fatal(err)
	}
	<-executor.directStarted
	if _, err := manager.Stop(response.InvocationID); err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if events[len(events)-1].Type != "action.failed" || !strings.Contains(string(events[len(events)-1].Payload), `"errorCode":"INPUT_RELEASE_FAILED"`) {
		t.Fatalf("terminal event = %+v", events[len(events)-1])
	}
	status, err := manager.Get(response.InvocationID)
	if err != nil || status.State != StateFailed || status.ErrorCode != "INPUT_RELEASE_FAILED" {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
}

func testDirectKeyRequest() inputaction.DirectPressRequest {
	return inputaction.DirectPressRequest{
		SchemaVersion: inputaction.DirectSchemaVersion,
		ExpectedForeground: inputaction.ExpectedForeground{
			ProcessID: 42, ExecutableName: "Game.exe", ExecutablePath: `C:\Games\Game.exe`,
		},
		Key: "Key_Home", HoldMS: 180,
	}
}

func TestEphemeralWindowsExecutionUsesDurableLifecycle(t *testing.T) {
	manager, _ := newTestManager(t, &fakeExecutor{})
	exitCode := 0
	manager.execution = &fakeExecutionExecutor{result: windowsexec.Result{
		Runtime: windowsexec.RuntimeID, Operation: windowsexec.OperationRun,
		PID: 73, Executable: `C:\Windows\System32\whoami.exe`, ExitCode: &exitCode,
	}}
	response, err := manager.InvokeExecution(context.Background(), windowsexec.Request{
		SchemaVersion: windowsexec.SchemaVersion, Operation: windowsexec.OperationRun,
		Executable: `C:\Windows\System32\whoami.exe`, Argv: []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.ActionID != EphemeralExecutionActionID || response.RuleID != "" || response.Runtime != windowsexec.RuntimeID ||
		response.State != StateRunning || response.Watch == nil || response.Stop == nil {
		t.Fatalf("response = %+v", response)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if got := strings.Join(eventTypes(events), ","); got != "action.started,action.completed" {
		t.Fatalf("event types = %s", got)
	}
	if !strings.Contains(string(events[0].Payload), `"operation":"run"`) || !strings.Contains(string(events[0].Payload), `"requestDigest":"`) {
		t.Fatalf("start event = %+v", events[0])
	}
	status, err := manager.Get(response.InvocationID)
	if err != nil || status.State != StateCompleted || !strings.Contains(string(status.Output), `"pid":73`) {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
}

func TestEphemeralWindowsExecutionPreservesTypedFailure(t *testing.T) {
	manager, _ := newTestManager(t, &fakeExecutor{})
	manager.execution = &fakeExecutionExecutor{err: &windowsexec.Error{
		Code: "PROCESS_START_FAILED", Stage: "starting-process", Cause: errors.New("missing executable"),
	}}
	response, err := manager.InvokeExecution(context.Background(), windowsexec.Request{
		SchemaVersion: windowsexec.SchemaVersion, Operation: windowsexec.OperationRun,
		Executable: "missing.exe", Argv: []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	terminal := events[len(events)-1]
	if !strings.Contains(string(terminal.Payload), `"errorCode":"PROCESS_START_FAILED"`) ||
		!strings.Contains(string(terminal.Payload), `"errorStage":"starting-process"`) {
		t.Fatalf("terminal event = %+v", terminal)
	}
	status, err := manager.Get(response.InvocationID)
	if err != nil || status.State != StateFailed || status.ErrorCode != "PROCESS_START_FAILED" || status.ErrorStage != "starting-process" {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
}

func TestEphemeralWindowsExecutionPreservesOutputLimitEvidence(t *testing.T) {
	manager, _ := newTestManager(t, &fakeExecutor{})
	manager.execution = &fakeExecutionExecutor{err: &windowsexec.Error{
		Code: "EXEC_OUTPUT_LIMIT_EXCEEDED", Stage: "capturing-process-output", Cause: errors.New("output exceeded limit"),
		PID: 73, DurationMS: 125, StdoutBytes: 70000, StderrBytes: 12, OutputLimitBytes: windowsexec.MaxOutputBytes,
	}}
	response, err := manager.InvokeExecution(context.Background(), windowsexec.Request{
		SchemaVersion: windowsexec.SchemaVersion, Operation: windowsexec.OperationRun, Executable: "tool.exe",
	})
	if err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	terminal := events[len(events)-1]
	text := string(terminal.Payload)
	for _, fragment := range []string{
		`"errorCode":"EXEC_OUTPUT_LIMIT_EXCEEDED"`, `"pid":73`, `"durationMs":125`,
		`"stdoutBytes":70000`, `"stderrBytes":12`, `"maxOutputBytes":65536`,
	} {
		if !strings.Contains(text, fragment) {
			t.Fatalf("terminal payload missing %s: %s", fragment, text)
		}
	}
}

func TestEphemeralWindowsExecutionConvertsOversizedResultToDurableFailure(t *testing.T) {
	manager, _ := newTestManager(t, &fakeExecutor{})
	exitCode := 0
	manager.execution = &fakeExecutionExecutor{result: windowsexec.Result{
		SchemaVersion: windowsexec.SchemaVersion, Runtime: windowsexec.RuntimeID, Operation: windowsexec.OperationRun,
		PID: 73, ExitCode: &exitCode,
		Stdout: windowsexec.Output{BytesBase64: strings.Repeat("a", eventstream.MaxEventBytes), ByteLength: eventstream.MaxEventBytes},
		Stderr: windowsexec.Output{BytesBase64: "", ByteLength: 0},
	}}
	response, err := manager.InvokeExecution(context.Background(), windowsexec.Request{
		SchemaVersion: windowsexec.SchemaVersion, Operation: windowsexec.OperationRun, Executable: "tool.exe",
	})
	if err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if got := strings.Join(eventTypes(events), ","); got != "action.started,action.failed" {
		t.Fatalf("event types = %s", got)
	}
	status, err := manager.Get(response.InvocationID)
	if err != nil || status.State != StateFailed || status.ErrorCode != "EXEC_RESULT_TOO_LARGE" || status.ErrorStage != "committing-terminal-event" {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
}

func TestMaximumInlineExecutionOutputFitsDurableTerminalEvent(t *testing.T) {
	manager, _ := newTestManager(t, &fakeExecutor{})
	exitCode := 0
	text := strings.Repeat("\x00", int(windowsexec.MaxOutputBytes))
	encoded := base64.StdEncoding.EncodeToString([]byte(text))
	manager.execution = &fakeExecutionExecutor{result: windowsexec.Result{
		SchemaVersion: windowsexec.SchemaVersion, Runtime: windowsexec.RuntimeID, Operation: windowsexec.OperationRun,
		PID: 73, ExitCode: &exitCode,
		Stdout: windowsexec.Output{BytesBase64: encoded, Text: &text, ByteLength: len(text)},
		Stderr: windowsexec.Output{BytesBase64: encoded, Text: &text, ByteLength: len(text)},
	}}
	response, err := manager.InvokeExecution(context.Background(), windowsexec.Request{
		SchemaVersion: windowsexec.SchemaVersion, Operation: windowsexec.OperationRun, Executable: "tool.exe",
	})
	if err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if got := strings.Join(eventTypes(events), ","); got != "action.started,action.completed" {
		t.Fatalf("event types = %s", got)
	}
}

func TestEphemeralWindowsExecutionStopCancelsOwnedRun(t *testing.T) {
	manager, _ := newTestManager(t, &fakeExecutor{})
	execution := &fakeExecutionExecutor{started: make(chan struct{}), release: make(chan struct{})}
	manager.execution = execution
	response, err := manager.InvokeExecution(context.Background(), windowsexec.Request{
		SchemaVersion: windowsexec.SchemaVersion, Operation: windowsexec.OperationRun,
		Executable: "wait.exe", Argv: []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-execution.started:
	case <-time.After(time.Second):
		t.Fatal("execution did not start")
	}
	stopping, err := manager.Stop(response.InvocationID)
	if err != nil || stopping.State != StateCancelling {
		t.Fatalf("stop = %+v, err = %v", stopping, err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if got := eventTypes(events); got[len(got)-1] != "action.cancelled" {
		t.Fatalf("event types = %v", got)
	}
	status, err := manager.Get(response.InvocationID)
	if err != nil || status.State != StateCancelled || status.Stop != nil {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
}

func TestEphemeralWindowsExecutionCancellationFailureIsTerminalFailure(t *testing.T) {
	manager, _ := newTestManager(t, &fakeExecutor{})
	execution := &fakeExecutionExecutor{
		started: make(chan struct{}), release: make(chan struct{}),
		cancelErr: &windowsexec.Error{Code: "EXEC_CANCEL_FAILED", Stage: "cancelling-process-tree", Cause: errors.New("terminate denied")},
	}
	manager.execution = execution
	response, err := manager.InvokeExecution(context.Background(), windowsexec.Request{
		SchemaVersion: windowsexec.SchemaVersion, Operation: windowsexec.OperationRun,
		Executable: "wait.exe", Argv: []string{},
	})
	if err != nil {
		t.Fatal(err)
	}
	<-execution.started
	if _, err := manager.Stop(response.InvocationID); err != nil {
		t.Fatal(err)
	}
	collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	status, err := manager.Get(response.InvocationID)
	if err != nil || status.State != StateFailed || status.ErrorCode != "EXEC_CANCEL_FAILED" || status.ErrorStage != "cancelling-process-tree" {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
}

func TestEphemeralDetachedStartIsNonInterruptibleAndSuccessfulReceiptWinsShutdownRace(t *testing.T) {
	manager, _ := newTestManager(t, &fakeExecutor{})
	execution := &fakeExecutionExecutor{
		started: make(chan struct{}), release: make(chan struct{}), returnResultOnCancel: true,
		result: windowsexec.Result{Runtime: windowsexec.RuntimeID, Operation: windowsexec.OperationStart, PID: 91},
	}
	manager.execution = execution
	response, err := manager.InvokeExecution(context.Background(), windowsexec.Request{
		SchemaVersion: windowsexec.SchemaVersion, Operation: windowsexec.OperationStart, Executable: "app.exe",
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.Execution.Interruptible || response.Stop != nil {
		t.Fatalf("detached start response = %+v", response)
	}
	if _, err := manager.Stop(response.InvocationID); !errors.Is(err, ErrNotInterruptible) {
		t.Fatalf("stop error = %v", err)
	}
	<-execution.started
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	status, err := manager.Get(response.InvocationID)
	if err != nil || status.State != StateCompleted || !strings.Contains(string(status.Output), `"pid":91`) {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
}

func TestEphemeralWindowsExecutionDoesNotRequireForegroundWindow(t *testing.T) {
	manager, _ := newTestManager(t, &fakeExecutor{})
	manager.foreground = func() (foreground.Info, error) { return foreground.Info{}, errors.New("no foreground window") }
	manager.execution = &fakeExecutionExecutor{result: windowsexec.Result{Runtime: windowsexec.RuntimeID, Operation: windowsexec.OperationRun, PID: 92}}
	response, err := manager.InvokeExecution(context.Background(), windowsexec.Request{
		SchemaVersion: windowsexec.SchemaVersion, Operation: windowsexec.OperationRun, Executable: "tool.exe",
	})
	if err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if events[0].Foreground.Available == nil || *events[0].Foreground.Available || events[0].Foreground.ExecutableName != "" {
		t.Fatalf("foreground = %+v", events[0].Foreground)
	}
	status, err := manager.Get(response.InvocationID)
	if err != nil || status.State != StateCompleted {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
}

func TestManagerTerminalizesInterruptedInvocationDuringStartup(t *testing.T) {
	executor := &fakeExecutor{}
	previous, store := newTestManager(t, executor)
	if err := previous.Close(); err != nil {
		t.Fatal(err)
	}
	started, err := store.Append(context.Background(), eventstream.AppendRequest{
		SessionID: "act_interrupted", Stream: StreamName, Type: "action.started",
		ObservedAt:    time.Now().UTC(),
		Source:        eventstream.Source{ModuleID: "game/linear", InstanceID: "act_interrupted", Runtime: rules.StreamingActionRuntimeV1},
		Foreground:    eventstream.Foreground{ExecutableName: "Game.exe", Revision: 1},
		CorrelationID: "act_interrupted",
		Payload:       json.RawMessage(`{"state":"RUNNING","actionId":"game/linear","lifecycle":"linear","interruptible":true}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewManager(previous.rules, executor, &fakeAutomationExecutor{}, &fakeExecutionExecutor{}, storeJournal{store: store}, previous.foreground, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })

	status, err := manager.Get("act_interrupted")
	if err != nil {
		t.Fatal(err)
	}
	if status.State != StateFailed || !strings.Contains(status.Error, "process exited") || status.Stop != nil {
		t.Fatalf("status = %+v", status)
	}
	events, err := store.ReadAfter(context.Background(), started.Sequence-1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(eventTypes(events), ","); got != "action.started,action.failed" {
		t.Fatalf("event types = %s", got)
	}
	if !strings.Contains(string(events[1].Payload), `"errorCode":"ABORTED_BY_AGENT_RESTART"`) || events[1].CausationID != started.EventID {
		t.Fatalf("terminal event = %+v", events[1])
	}
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewManager(previous.rules, executor, &fakeAutomationExecutor{}, &fakeExecutionExecutor{}, storeJournal{store: store}, previous.foreground, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { restarted.Close() })
	status, err = restarted.Get("act_interrupted")
	if err != nil || status.State != StateFailed || !strings.Contains(status.Error, "process exited") {
		t.Fatalf("status after second restart = %+v, err = %v", status, err)
	}
}

func TestLinearStreamingActionReturnsWatchThenCompletesItself(t *testing.T) {
	executor := &fakeExecutor{started: make(chan struct{}), release: make(chan struct{}), output: json.RawMessage(`{"leftStation":true}`), emit: true}
	manager, store := newTestManager(t, executor)
	response, err := manager.Invoke(context.Background(), scriptlaunch.Invocation{Capability: "game/linear", Inputs: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if response.State != StateRunning || response.Watch == nil || response.Stop == nil || response.Watch.AfterCursor != 0 {
		t.Fatalf("response = %+v", response)
	}
	<-executor.started
	close(executor.release)
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if got := eventTypes(events); strings.Join(got, ",") != "action.started,action.phase.changed,action.completed" {
		t.Fatalf("event types = %v", got)
	}
	status, err := manager.Get(response.InvocationID)
	if err != nil || status.State != StateCompleted {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
	last, _ := store.LastSequence()
	if last != 3 {
		t.Fatalf("last sequence = %d", last)
	}
}

func TestInterruptibleLoopStopsAndEmitsCancelled(t *testing.T) {
	executor := &fakeExecutor{started: make(chan struct{}), release: make(chan struct{})}
	manager, _ := newTestManager(t, executor)
	response, err := manager.Invoke(context.Background(), scriptlaunch.Invocation{Capability: "game/loop", Inputs: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	<-executor.started
	stopping, err := manager.Stop(response.InvocationID)
	if err != nil || stopping.State != StateCancelling {
		t.Fatalf("stop = %+v, err = %v", stopping, err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if got := eventTypes(events); strings.Join(got, ",") != "action.started,action.cancelled" {
		t.Fatalf("event types = %v", got)
	}
	again, err := manager.Stop(response.InvocationID)
	if err != nil || again.State != StateCancelled {
		t.Fatalf("repeated stop = %+v, err = %v", again, err)
	}
}

func TestLoopNaturalReturnFailsExplicitly(t *testing.T) {
	executor := &fakeExecutor{output: json.RawMessage(`{"unexpected":true}`)}
	manager, _ := newTestManager(t, executor)
	response, err := manager.Invoke(context.Background(), scriptlaunch.Invocation{Capability: "game/loop", Inputs: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if got := eventTypes(events); strings.Join(got, ",") != "action.started,action.failed" {
		t.Fatalf("event types = %v", got)
	}
	status, _ := manager.Get(response.InvocationID)
	if status.State != StateFailed || !strings.Contains(status.Error, "returned without cancellation") {
		t.Fatalf("status = %+v", status)
	}
}

func TestNonInterruptibleLinearActionOmitsStopAndRejectsCancellation(t *testing.T) {
	executor := &fakeExecutor{output: json.RawMessage(`{"done":true}`)}
	manager, _ := newTestManager(t, executor)
	response, err := manager.Invoke(context.Background(), scriptlaunch.Invocation{Capability: "game/fixed-linear", Inputs: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if response.Stop != nil {
		t.Fatalf("non-interruptible response has stop target: %+v", response.Stop)
	}
	if _, err := manager.Stop(response.InvocationID); !errors.Is(err, ErrNotInterruptible) {
		t.Fatalf("stop error = %v", err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if got := eventTypes(events); strings.Join(got, ",") != "action.started,action.completed" {
		t.Fatalf("event types = %v", got)
	}
}

func TestActionSequencePreflightsEveryStepBeforeFirstEffect(t *testing.T) {
	executor := &fakeExecutor{validationErrors: map[string]error{"game/linear": errors.New("invalid literal input")}}
	manager, _ := newTestManager(t, executor)
	_, err := manager.InvokeSequence(context.Background(), actionsequence.Request{
		RuleID: "Game.exe",
		Steps: []actionsequence.Step{
			{Action: "game/finite", Inputs: map[string]any{}},
			{Action: "game/linear", Inputs: map[string]any{"bad": true}},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "step 2") {
		t.Fatalf("preflight error = %v", err)
	}
	if calls := executor.callSnapshot(); len(calls) != 0 {
		t.Fatalf("preflight caused effects: %v", calls)
	}
}

func TestActionSequenceRunsFiniteStepsInOrderAndForwardsOutputs(t *testing.T) {
	executor := &fakeExecutor{}
	manager, _ := newTestManager(t, executor)
	response, err := manager.InvokeSequence(context.Background(), actionsequence.Request{
		RuleID: "Game.exe",
		Steps: []actionsequence.Step{
			{Action: "game/finite", Inputs: map[string]any{"order": 1}},
			{Action: "game/finite", Inputs: map[string]any{"order": 2}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if got := strings.Join(eventTypes(events), ","); got != "action.started,action.sequence.started,action.sequence.step.started,action.sequence.child.output,action.sequence.step.completed,action.sequence.step.started,action.sequence.child.output,action.sequence.step.completed,action.completed" {
		t.Fatalf("event types = %s", got)
	}
	if calls := strings.Join(executor.callSnapshot(), ","); calls != "game/finite,game/finite" {
		t.Fatalf("calls = %s", calls)
	}
}

func TestActionSequenceForwardsStreamingChildAndCanCancelIt(t *testing.T) {
	executor := &fakeExecutor{started: make(chan struct{}), release: make(chan struct{}), emit: true}
	manager, _ := newTestManager(t, executor)
	response, err := manager.InvokeSequence(context.Background(), actionsequence.Request{
		RuleID: "Game.exe", Steps: []actionsequence.Step{{Action: "game/linear", Inputs: map[string]any{}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	<-executor.started
	if _, err := manager.Invoke(context.Background(), scriptlaunch.Invocation{Capability: "game/finite", Inputs: map[string]any{}}); !errors.Is(err, ErrRuleSequenceActive) {
		t.Fatalf("external Action conflict error = %v", err)
	}
	if _, err := manager.Stop(response.InvocationID); err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if got := strings.Join(eventTypes(events), ","); !strings.Contains(got, "action.sequence.child.event") || !strings.HasSuffix(got, "action.cancelled") {
		t.Fatalf("event types = %s", got)
	}
	status, err := manager.Get(response.InvocationID)
	if err != nil || status.State != StateCancelled {
		t.Fatalf("status = %+v, err = %v", status, err)
	}
	if _, err := manager.Invoke(context.Background(), scriptlaunch.Invocation{Capability: "game/finite", Inputs: map[string]any{}}); err != nil {
		t.Fatalf("Rule lease was not released: %v", err)
	}
}

func TestActionSequenceForwardsStreamingChildThroughNaturalCompletion(t *testing.T) {
	executor := &fakeExecutor{emit: true, output: json.RawMessage(`{"done":true}`)}
	manager, _ := newTestManager(t, executor)
	response, err := manager.InvokeSequence(context.Background(), actionsequence.Request{
		RuleID: "Game.exe", Steps: []actionsequence.Step{{Action: "game/linear", Inputs: map[string]any{}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if got := strings.Join(eventTypes(events), ","); got != "action.started,action.sequence.started,action.sequence.step.started,action.sequence.child.event,action.sequence.child.output,action.sequence.step.completed,action.completed" {
		t.Fatalf("event types = %s", got)
	}
	for _, event := range events {
		if event.CorrelationID != response.InvocationID || event.Source.ModuleID != actionsequence.ActionID {
			t.Fatalf("event escaped parent chain: %+v", event)
		}
	}
	var started map[string]any
	if err := json.Unmarshal(events[0].Payload, &started); err != nil {
		t.Fatal(err)
	}
	if _, exists := started["stepCount"]; exists {
		t.Fatalf("generic action.started contains Sequence-only metadata: %s", events[0].Payload)
	}
	var sequenceStarted actionsequence.StartedEvent
	if err := json.Unmarshal(events[1].Payload, &sequenceStarted); err != nil || sequenceStarted.StepCount != 1 {
		t.Fatalf("sequence started = %+v, err = %v", sequenceStarted, err)
	}
	var child actionsequence.ChildEvent
	if err := json.Unmarshal(events[3].Payload, &child); err != nil {
		t.Fatal(err)
	}
	if child.Type != "action.phase.changed" || child.ActionID != "game/linear" || child.ChildExecutionID == "" || string(child.Payload) != `{"phase":"WAITING"}` {
		t.Fatalf("child event = %+v", child)
	}
	if _, err := manager.Get(child.ChildExecutionID); !errors.Is(err, ErrInvocationNotFound) {
		t.Fatalf("sequence child was addressable: %v", err)
	}
}

func newTestManager(t *testing.T, executor *fakeExecutor) (*Manager, *eventstream.Store) {
	return newTestManagerWithAutomation(t, executor, &fakeAutomationExecutor{})
}

func newTestManagerWithAutomation(t *testing.T, executor *fakeExecutor, automation AutomationExecutor) (*Manager, *eventstream.Store) {
	t.Helper()
	return newTestManagerWithJournal(t, executor, automation, func(store *eventstream.Store) Journal { return storeJournal{store} })
}

func newTestManagerWithJournal(t *testing.T, executor *fakeExecutor, automation AutomationExecutor, wrap func(*eventstream.Store) Journal) (*Manager, *eventstream.Store) {
	t.Helper()
	rulesRoot := t.TempDir()
	ruleRoot := filepath.Join(rulesRoot, "Game.exe")
	for _, name := range []string{"finite", "detect", "linear", "fixed-linear", "loop"} {
		if err := os.MkdirAll(filepath.Join(ruleRoot, "Actions", name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	descriptor := `{
  "schemaVersion":7,
  "description":"Fixture.",
  "runtimeProfiles":{},
  "actions":{
    "game/finite":{"path":"Actions/finite","runtime":"windows-key-action-v1","execution":{"completion":"return"},"registrableAs":[]},
    "game/detect":{"path":"Actions/detect","runtime":"windows-composite-action-v1","execution":{"completion":"return"},"registrableAs":[]},
    "game/linear":{"path":"Actions/linear","runtime":"windows-streaming-action-v1","execution":{"completion":"stream","lifecycle":"linear","interruptible":true},"registrableAs":[]},
    "game/fixed-linear":{"path":"Actions/fixed-linear","runtime":"windows-streaming-action-v1","execution":{"completion":"stream","lifecycle":"linear","interruptible":false},"registrableAs":[]},
    "game/loop":{"path":"Actions/loop","runtime":"windows-streaming-action-v1","execution":{"completion":"stream","lifecycle":"loop","interruptible":true},"registrableAs":[]}
  },
  "ephemeralActionSequence":{"allowedActions":["game/finite","game/linear"]},
  "registrations":{}
}`
	if err := os.WriteFile(filepath.Join(ruleRoot, rules.RuleFilename), []byte(descriptor), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ruleRoot, rules.AgentsFilename), []byte("# Fixture\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ruleStore, err := rules.New(rulesRoot)
	if err != nil {
		t.Fatal(err)
	}
	store, err := eventstream.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	manager, err := NewManager(ruleStore, executor, automation, &fakeExecutionExecutor{}, wrap(store), func() (foreground.Info, error) {
		return foreground.Info{
			ObservedAt: time.Now().UTC(), ProcessID: 42, ExecutableName: "Game.exe", ExecutablePath: `C:\Games\Game.exe`,
		}, nil
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { manager.Close() })
	return manager, store
}

func testAutomationPackage(t *testing.T) *windowsautomation.Package {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"manifest.json":      `{"schemaVersion":1,"version":1,"title":"Fixture","entrypoint":"main.star","taskDocument":"TASK.md","inputSchema":"input.schema.json","outputSchema":"output.schema.json","files":["main.star","TASK.md","input.schema.json","output.schema.json"],"limits":{"wallTimeMs":1000,"maxSteps":10000,"maxResultBytes":4096,"maxProcessOutputBytes":4096}}`,
		"main.star":          "def main(ctx):\n    return {\"remote\": True}\n",
		"TASK.md":            "# Fixture\n",
		"input.schema.json":  `{"type":"object","required":["value"],"properties":{"value":{"type":"string"}},"additionalProperties":false}`,
		"output.schema.json": `{"type":"object","additionalProperties":true}`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pkg, err := windowsautomation.LoadDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func collectUntilTerminal(t *testing.T, manager *Manager, identity string, after uint64) []eventstream.Event {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var events []eventstream.Event
	err := manager.Stream(ctx, identity, after, func(event eventstream.Event) error {
		events = append(events, event)
		if event.Type == "action.completed" || event.Type == "action.failed" || event.Type == "action.cancelled" {
			return errTerminalSeen
		}
		return nil
	})
	if !errors.Is(err, errTerminalSeen) {
		t.Fatalf("stream error = %v", err)
	}
	return events
}

func eventTypes(events []eventstream.Event) []string {
	result := make([]string, len(events))
	for index, event := range events {
		result[index] = event.Type
	}
	return result
}

func TestSequenceStopsBeforeRevokedStep(t *testing.T) {
	executor := &fakeExecutor{started: make(chan struct{}), release: make(chan struct{}), output: json.RawMessage(`{}`)}
	manager, _ := newTestManager(t, executor)
	inv, err := manager.InvokeSequence(context.Background(), actionsequence.Request{
		RuleID: "Game.exe", Steps: []actionsequence.Step{
			{Action: "game/linear", Inputs: map[string]any{}},
			{Action: "game/finite", Inputs: map[string]any{}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-executor.started:
	case <-time.After(2 * time.Second):
		t.Fatal("first step did not start")
	}
	name := filepath.Join(manager.rules.Root(), "Game.exe", rules.RuleFilename)
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	data = []byte(strings.Replace(string(data), `["game/finite","game/linear"]`, `["game/linear"]`, 1))
	if err := os.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
	close(executor.release)
	events := collectUntilTerminal(t, manager, inv.InvocationID, inv.Watch.AfterCursor)
	if got := executor.callSnapshot(); len(got) != 1 || got[0] != "game/linear" {
		t.Fatalf("dispatched %v", got)
	}
	status, err := manager.Get(inv.InvocationID)
	if err != nil || status.State != StateFailed || !strings.Contains(status.Error, "not allowed") || events[len(events)-1].Type != "action.failed" {
		t.Fatalf("status=%+v err=%v", status, err)
	}
}

type packageReader struct {
	*fakeExecutor
	store *rules.Store
}

func (p packageReader) RunAction(_ context.Context, inv scriptlaunch.Invocation) (actionlaunch.Result, error) {
	a, err := inv.ResolveAction(p.store)
	if err != nil {
		return actionlaunch.Result{}, err
	}
	data, err := os.ReadFile(filepath.Join(a.Root, "content.json"))
	return actionlaunch.Result{ActionID: a.ID, RuleID: a.RuleID, Runtime: a.Runtime, Output: data}, err
}

func TestSequencePinsPackageAndRecordsGenerationAcrossReplacement(t *testing.T) {
	exec := &fakeExecutor{started: make(chan struct{}), release: make(chan struct{}), output: json.RawMessage(`{}`)}
	m, _ := newTestManager(t, exec)
	m.executor = packageReader{exec, m.rules}
	file := filepath.Join(m.rules.Root(), "Game.exe", "Actions", "finite", "content.json")
	write := func(v string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"value":1}`)
	inv, err := m.InvokeSequence(context.Background(), actionsequence.Request{RuleID: "Game.exe", Steps: []actionsequence.Step{
		{Action: "game/linear", Inputs: map[string]any{}},
		{Action: "game/finite", Inputs: map[string]any{}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-exec.started:
	case <-time.After(3 * time.Second):
		t.Fatal("first step did not start")
	}
	write(`{"value":2}`)
	close(exec.release)
	events := collectUntilTerminal(t, m, inv.InvocationID, inv.Watch.AfterCursor)
	status, err := m.Get(inv.InvocationID)
	if err != nil || status.State != StateCompleted || inv.RuleVersion == nil || status.RuleVersion == nil || *status.RuleVersion != *inv.RuleVersion {
		t.Fatalf("status %+v, err %v", status, err)
	}
	var childDigest string
	var got string
	for _, event := range events {
		switch event.Type {
		case "action.started", actionsequence.EventStepStarted:
			var start struct {
				RuleVersion *rules.Version `json:"ruleVersion"`
				Step        int            `json:"step"`
				Runtime     string         `json:"runtime"`
			}
			if err := json.Unmarshal(event.Payload, &start); err != nil || start.RuleVersion == nil || start.RuleVersion.Generation != inv.RuleVersion.Generation {
				t.Fatalf("missing start version: %s (%v)", event.Payload, err)
			}
			if start.Step == 2 && start.Runtime == rules.WindowsKeyActionRuntimeV1 {
				childDigest = start.RuleVersion.PackageSHA256
			}
		case actionsequence.EventChildOutput:
			var child actionsequence.ChildOutputEvent
			if err := json.Unmarshal(event.Payload, &child); err != nil {
				t.Fatal(err)
			}
			if child.Step == 2 {
				got = string(child.Output)
			}
		}
	}
	if len(childDigest) != 64 || got != `{"value":1}` {
		t.Fatalf("preflighted step returned %s (%s)", got, childDigest)
	}
	next, err := m.Invoke(context.Background(), scriptlaunch.Invocation{Capability: "game/finite", Inputs: map[string]any{}})
	if err != nil || next.RuleVersion == nil || next.RuleVersion.Generation == inv.RuleVersion.Generation || next.RuleVersion.PackageSHA256 == childDigest || string(next.Output) != `{"value":2}` {
		t.Fatalf("next generation %+v, err %v", next, err)
	}
}

func TestKeyboardTextNotJournaled(t *testing.T) {
	executor := &fakeExecutor{directResult: inputaction.DirectPressResult{SchemaVersion: 1, Operation: "text", Characters: 3}}
	m, _ := newTestManager(t, executor)
	r := testDirectKeyRequest()
	r.Key = ""
	r.HoldMS = 0
	r.Operation = "text"
	r.Text = "測試😀"
	inv, err := m.InvokeDirectKey(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, m, inv.InvocationID, inv.Watch.AfterCursor)
	if executor.directRequest.Text != r.Text || !strings.Contains(string(events[0].Payload), `"operation":"text"`) || strings.Contains(string(events[0].Payload), `"characters"`) {
		t.Fatal("missing text or metadata")
	}
	for _, e := range events {
		if strings.Contains(string(e.Payload), r.Text) || strings.Contains(string(e.Payload), "requestDigest") {
			t.Fatal("text exposed")
		}
	}
}

func TestChordStartUsesExistingProjectionFields(t *testing.T) {
	m, _ := newTestManager(t, &fakeExecutor{})
	r := testDirectKeyRequest()
	r.Operation = "chord"
	r.Key = ""
	r.Keys = []string{"Key_Win", "Key_D"}
	inv, err := m.InvokeDirectKey(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, m, inv.InvocationID, inv.Watch.AfterCursor)
	payload := string(events[0].Payload)
	if strings.Contains(payload, `"keys"`) || !strings.Contains(payload, `"operation":"chord"`) || !strings.Contains(payload, `"requestDigest"`) {
		t.Fatal(payload)
	}
}
