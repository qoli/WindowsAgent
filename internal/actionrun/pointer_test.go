package actionrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/inputaction"
	lifecycle "github.com/qoli/WindowsAgent/internal/invocation"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

func TestRuleMoveReadbackTerminalEvidence(t *testing.T) {
	const detail = "move-screen cursor or button readback mismatch reason=position requested=(38,40) before=(7,9) observed=(37,40)"
	move := &windowsinput.Error{Code: "INPUT_POINTER_MOVED", Stage: "verifying-move-screen", Cause: errors.New(detail)}
	wrapped := fmt.Errorf("child Action game/child failed: %w", fmt.Errorf("child Action game/move failed: %w", move))
	manager, _ := newTestManager(t, &fakeExecutor{err: wrapped})
	resp, err := manager.Invoke(context.Background(), scriptlaunch.Invocation{Capability: "game/linear", Inputs: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, resp.InvocationID, resp.Watch.AfterCursor)
	if names := strings.Join(eventTypes(events), ","); names != "action.started,action.failed" {
		t.Fatalf("events=%s", names)
	}
	var terminal Invocation
	if err := json.Unmarshal(events[1].Payload, &terminal); err != nil {
		t.Fatal(err)
	}
	status, err := manager.Get(resp.InvocationID)
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []Invocation{terminal, status} {
		if record.State != StateFailed || record.Error != wrapped.Error() || record.ErrorCode != move.Code || record.ErrorStage != move.Stage || len(record.Output) != 0 {
			t.Fatalf("lost terminal diagnostic %+v", record)
		}
	}
}

func TestJoinedMoveFailureKeepsReleasePriority(t *testing.T) {
	move := &windowsinput.Error{Code: "INPUT_POINTER_BUSY", Stage: "verifying-move-screen", Cause: errors.New("buttons after move")}
	release := &windowsinput.Error{Code: "INPUT_RELEASE_FAILED", Stage: "releasing-input", Cause: errors.New("release failed")}
	var failure *lifecycle.Failure
	other := &windowsinput.Error{Code: "INPUT_FOREGROUND_CHANGED", Stage: "checking-foreground", Cause: errors.New("foreground changed")}
	for _, err := range []error{move, errors.Join(move, other)} {
		if !errors.As(inputFailure(err), &failure) || failure.OverridesCancellation || failure.Code != move.Code || failure.Stage != move.Stage {
			t.Fatalf("ordinary failure changed priority: %v", err)
		}
	}
	err := fmt.Errorf("child Action failed: %w", errors.Join(move, fmt.Errorf("compensation: %w", release)))
	got := inputFailure(err)
	if !errors.As(got, &failure) || !failure.OverridesCancellation || failure.Code != release.Code || failure.Stage != release.Stage || !errors.Is(got, move) || !errors.Is(got, release) {
		t.Fatalf("release failure not preserved: %v", got)
	}
}

func TestDirectDragRecordsNativePathWithoutRule(t *testing.T) {
	manager, _ := newTestManager(t, &fakeExecutor{})
	x, y, toX, toY := 200, 50, 0, 210
	request := pointeraction.DirectClickRequest{SchemaVersion: 1, Operation: windowsinput.PointerDragOperation,
		ExpectedForeground: testDirectKeyRequest().ExpectedForeground, X: &x, Y: &y, ToX: &toX, ToY: &toY, DurationMS: 200}
	response, err := manager.InvokeDirectPointer(context.Background(), request)
	if err != nil || response.RuleID != "" || response.ActionID != DirectPointerInputActionID || response.Watch == nil {
		t.Fatalf("response=%+v err=%v", response, err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if got := strings.Join(eventTypes(events), ","); got != "action.started,action.completed" {
		t.Fatalf("events=%s", got)
	}
	var started pointeraction.DirectClickRequest
	if err := json.Unmarshal(events[0].Payload, &started); err != nil ||
		started.Operation != request.Operation || started.X == nil || *started.X != x || started.Y == nil || *started.Y != y ||
		started.ToX == nil || *started.ToX != toX || started.ToY == nil || *started.ToY != toY || started.DurationMS != request.DurationMS {
		t.Fatalf("started=%s err=%v", events[0].Payload, err)
	}
}

func TestDirectPointerRunsOutsideRuleAndReplaysTerminalResult(t *testing.T) {
	manager, _ := newTestManager(t, &fakeExecutor{})
	request := pointeraction.DirectClickRequest{SchemaVersion: 1, Operation: pointeraction.OperationClickCurrentPosition,
		ExpectedForeground: testDirectKeyRequest().ExpectedForeground, HoldMS: 40}
	response, err := manager.InvokeDirectPointer(context.Background(), request)
	if err != nil || response.RuleID != "" || response.ActionID != DirectPointerInputActionID || response.Watch == nil || response.Stop == nil {
		t.Fatalf("response=%+v err=%v", response, err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if got := strings.Join(eventTypes(events), ","); got != "action.started,action.completed" {
		t.Fatalf("events=%s", got)
	}
	status, err := manager.Get(response.InvocationID)
	if err != nil || status.State != StateCompleted || !strings.Contains(string(status.Output), `"button":"LEFT"`) {
		t.Fatalf("status=%+v err=%v", status, err)
	}
}

func TestDirectPointerReleaseFailureOverridesCancellation(t *testing.T) {
	executor := &fakeExecutor{directStarted: make(chan struct{}), directRelease: make(chan struct{}),
		directErr: &inputaction.Error{Code: "INPUT_RELEASE_FAILED", Stage: "releasing-input", Cause: errors.New("release failed")}}
	manager, _ := newTestManager(t, executor)
	request := pointeraction.DirectClickRequest{SchemaVersion: 1, Operation: pointeraction.OperationClickCurrentPosition,
		ExpectedForeground: testDirectKeyRequest().ExpectedForeground, HoldMS: 40}
	response, err := manager.InvokeDirectPointer(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	<-executor.directStarted
	if _, err := manager.Stop(response.InvocationID); err != nil {
		t.Fatal(err)
	}
	events := collectUntilTerminal(t, manager, response.InvocationID, response.Watch.AfterCursor)
	if last := events[len(events)-1]; last.Type != "action.failed" || !strings.Contains(string(last.Payload), "INPUT_RELEASE_FAILED") {
		t.Fatalf("terminal=%+v", last)
	}
}

func TestDragDiagnosticsSurviveTerminal(t *testing.T) {
	for _, mode := range []string{"completed", "failed", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			f := &fakeExecutor{}
			if mode == "failed" {
				f.directErr = &windowsinput.Error{Code: "INPUT_RELEASE_FAILED", Stage: "releasing-input", Cause: errors.New("failed")}
			}
			if mode == "cancelled" {
				f.directStarted = make(chan struct{})
				f.directRelease = make(chan struct{})
			}
			m, _ := newTestManager(t, f)
			x, y := 1, 2
			req := pointeraction.DirectClickRequest{SchemaVersion: 1, Operation: windowsinput.PointerDragOperation, ExpectedForeground: testDirectKeyRequest().ExpectedForeground, X: &x, Y: &y, ToX: &y, ToY: &x, DurationMS: 275}
			v, err := m.InvokeDirectPointer(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "cancelled" {
				<-f.directStarted
				if _, err := m.Stop(v.InvocationID); err != nil {
					t.Fatal(err)
				}
			}
			events := collectUntilTerminal(t, m, v.InvocationID, v.Watch.AfterCursor)
			last := events[len(events)-1]
			status, err := m.Get(v.InvocationID)
			if err != nil || last.Type != "action."+mode || !strings.Contains(string(last.Payload), "leftUp") || !strings.Contains(string(status.Diagnostics), "leftUp") || (mode != "completed" && len(status.Output) > 0) {
				t.Fatal(err, status, string(last.Payload))
			}
		})
	}
}
