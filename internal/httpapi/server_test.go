package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/actionrun"
	"github.com/qoli/WindowsAgent/internal/actionsequence"
	"github.com/qoli/WindowsAgent/internal/artifact"
	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/processinventory"
	"github.com/qoli/WindowsAgent/internal/reactionaction"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
	"github.com/qoli/WindowsAgent/internal/windowsautomation"
	"github.com/qoli/WindowsAgent/internal/windowsexec"
)

type fakeCapturer struct {
	status      capture.Status
	result      capture.Result
	statusError error
	captureErr  error
	started     chan struct{}
	release     chan struct{}
	once        sync.Once
	request     capture.Request
}

type fakeScriptExecutor struct {
	result     json.RawMessage
	err        error
	invocation scriptlaunch.Invocation
	calls      int
}

type fakeActionService struct {
	cursorErr       error
	invokeResult    actionrun.Invocation
	invokeErr       error
	getResult       actionrun.Invocation
	getErr          error
	stopResult      actionrun.Invocation
	stopErr         error
	events          []eventstream.Event
	invocation      scriptlaunch.Invocation
	sequence        actionsequence.Request
	sequenceResult  actionrun.Invocation
	sequenceErr     error
	reaction        reactionaction.Request
	reactionResult  actionrun.Invocation
	reactionErr     error
	toolSchema      actionsequence.ToolSchema
	toolSchemaErr   error
	after           uint64
	starlarkPackage *windowsautomation.Package
	starlarkInputs  map[string]any
	starlarkResult  actionrun.Invocation
	starlarkErr     error
	execution       windowsexec.Request
	executionResult actionrun.Invocation
	executionErr    error
	directKey       inputaction.DirectPressRequest
	directKeyResult actionrun.Invocation
	directKeyErr    error
	directPointer   pointeraction.DirectClickRequest
}

func (f *fakeActionService) InvokeDirectPointer(_ context.Context, request pointeraction.DirectClickRequest) (actionrun.Invocation, error) {
	f.directPointer = request
	return f.directKeyResult, f.directKeyErr
}

type fakeProcessCollector struct {
	result processinventory.Snapshot
	err    error
	calls  int
}

func (f *fakeProcessCollector) Snapshot(context.Context) (processinventory.Snapshot, error) {
	f.calls++
	return f.result, f.err
}

func (f *fakeActionService) Invoke(_ context.Context, invocation scriptlaunch.Invocation) (actionrun.Invocation, error) {
	f.invocation = invocation
	return f.invokeResult, f.invokeErr
}

func (f *fakeActionService) InvokeSequence(_ context.Context, request actionsequence.Request) (actionrun.Invocation, error) {
	f.sequence = request
	return f.sequenceResult, f.sequenceErr
}

func (f *fakeActionService) RegisterReaction(_ context.Context, request reactionaction.Request) (actionrun.Invocation, error) {
	f.reaction = request
	return f.reactionResult, f.reactionErr
}

func (f *fakeActionService) InvokeStarlark(_ context.Context, pkg *windowsautomation.Package, inputs map[string]any) (actionrun.Invocation, error) {
	f.starlarkPackage = pkg
	f.starlarkInputs = inputs
	return f.starlarkResult, f.starlarkErr
}

func (f *fakeActionService) InvokeExecution(_ context.Context, request windowsexec.Request) (actionrun.Invocation, error) {
	f.execution = request
	return f.executionResult, f.executionErr
}

func (f *fakeActionService) InvokeDirectKey(_ context.Context, request inputaction.DirectPressRequest) (actionrun.Invocation, error) {
	f.directKey = request
	return f.directKeyResult, f.directKeyErr
}

func (f *fakeActionService) SequenceToolSchema(string) (actionsequence.ToolSchema, error) {
	return f.toolSchema, f.toolSchemaErr
}

func (f *fakeActionService) Get(string) (actionrun.Invocation, error) {
	return f.getResult, f.getErr
}

func (f *fakeActionService) Stop(string) (actionrun.Invocation, error) {
	return f.stopResult, f.stopErr
}

func (f *fakeActionService) CheckCursor(context.Context, uint64) error { return f.cursorErr }
func (f *fakeActionService) Stream(_ context.Context, _ string, after uint64, visit func(eventstream.Event) error) error {
	f.after = after
	for _, event := range f.events {
		if err := visit(event); err != nil {
			return err
		}
	}
	return nil
}

func (f *fakeScriptExecutor) RunPublicScript(ctx context.Context, script rules.Script, inputs map[string]any) (json.RawMessage, error) {
	return f.Run(ctx, scriptlaunch.Invocation{Capability: script.ID, Inputs: inputs, PublicRuleID: script.RuleID})
}

func (f *fakeScriptExecutor) Run(_ context.Context, invocation scriptlaunch.Invocation) (json.RawMessage, error) {
	f.calls++
	f.invocation = invocation
	return f.result, f.err
}

func (f *fakeCapturer) Status(context.Context) (capture.Status, error) {
	return f.status, f.statusError
}

func (f *fakeCapturer) Capture(ctx context.Context, request capture.Request) (capture.Result, error) {
	f.request = request
	if f.started != nil {
		f.once.Do(func() { close(f.started) })
	}
	if f.release != nil {
		select {
		case <-f.release:
		case <-ctx.Done():
			return capture.Result{}, ctx.Err()
		}
	}
	if f.captureErr != nil {
		return capture.Result{}, f.captureErr
	}
	result := f.result
	result.IncludeCursor = request.IncludeCursor
	return result, nil
}

func TestHealthReportsReleaseAndListenerIdentity(t *testing.T) {
	server, _ := newTestServer(t, &fakeCapturer{status: testStatus(), result: testResult()})
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var health map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &health); err != nil {
		t.Fatal(err)
	}
	if health["status"] != "ok" || health["service"] != "windows-capture-agent" || health["version"] != "test" || health["listen"] != "127.0.0.1:8787" {
		t.Fatalf("health = %#v", health)
	}
}

func TestProcessInventoryReturnsOsqueryShapedSnapshot(t *testing.T) {
	server, _ := newTestServer(t, &fakeCapturer{status: testStatus(), result: testResult()})
	path := `C:\Windows\System32\svchost.exe`
	cmdline := `C:\Windows\System32\svchost.exe -k netsvcs -p`
	state := "STILL_ACTIVE"
	startTime := int64(1789400000)
	sessionID := uint32(0)
	collector := &fakeProcessCollector{result: processinventory.Snapshot{
		SchemaVersion: processinventory.SchemaVersion,
		Runtime:       processinventory.RuntimeID,
		ObservedAt:    time.Date(2026, 9, 15, 2, 0, 0, 0, time.UTC),
		Processes: []processinventory.Process{{
			PID: 1200, Parent: 800, Name: "svchost.exe", Path: &path, Cmdline: &cmdline,
			State: &state, StartTime: &startTime, SessionID: &sessionID, Threads: 12,
		}},
		Services: []processinventory.Service{{
			PID: 1200, Name: "BITS", DisplayName: "Background Intelligent Transfer Service",
			Status: "RUNNING", ServiceType: "SHARE_PROCESS",
		}, {
			PID: 0, Name: "stopped-service", DisplayName: "Stopped Service",
			Status: "STOPPED", ServiceType: "OWN_PROCESS",
		}},
	}}
	server.processes = collector

	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/processes", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", response.Header().Get("Cache-Control"))
	}
	var snapshot processinventory.Snapshot
	if err := json.Unmarshal(response.Body.Bytes(), &snapshot); err != nil {
		t.Fatal(err)
	}
	if collector.calls != 1 || snapshot.Runtime != processinventory.RuntimeID || len(snapshot.Processes) != 1 || len(snapshot.Services) != 2 {
		t.Fatalf("snapshot = %+v, calls = %d", snapshot, collector.calls)
	}
	if snapshot.Processes[0].PID != snapshot.Services[0].PID || snapshot.Processes[0].Cmdline == nil || *snapshot.Processes[0].Cmdline != cmdline {
		t.Fatalf("process/service PID relation = %+v / %+v", snapshot.Processes[0], snapshot.Services[0])
	}
	if snapshot.Services[1].PID != 0 || snapshot.Services[1].Status != "STOPPED" {
		t.Fatalf("non-hosted service = %+v", snapshot.Services[1])
	}
}

func TestProcessInventoryRejectsNonGetMethod(t *testing.T) {
	server, _ := newTestServer(t, &fakeCapturer{status: testStatus(), result: testResult()})
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/processes", nil))
	if response.Code != http.StatusMethodNotAllowed || response.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("status = %d, Allow = %q", response.Code, response.Header().Get("Allow"))
	}
	assertErrorCode(t, response.Body.Bytes(), "method_not_allowed")
}

func TestProcessInventoryRejectsQueryParameters(t *testing.T) {
	server, _ := newTestServer(t, &fakeCapturer{status: testStatus(), result: testResult()})
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/processes?pid=1200", nil))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	assertErrorCode(t, response.Body.Bytes(), "invalid_process_inventory_request")
}

func TestProcessInventoryReturnsStableCollectorError(t *testing.T) {
	server, _ := newTestServer(t, &fakeCapturer{status: testStatus(), result: testResult()})
	server.processes = &fakeProcessCollector{err: &processinventory.Error{
		Code: "process_inventory_service_list_failed", Stage: "enumerating-services", Cause: errors.New("SCM unavailable"),
	}}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/processes", nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	assertErrorCode(t, response.Body.Bytes(), "process_inventory_service_list_failed")
}

func TestCaptureAndDownload(t *testing.T) {
	capturer := &fakeCapturer{status: testStatus(), result: testResult()}
	server, _ := newTestServer(t, capturer)
	request := httptest.NewRequest(http.MethodPost, "/v1/captures", bytes.NewBufferString(`{"include_cursor":false}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var metadata artifact.Metadata
	if err := json.Unmarshal(response.Body.Bytes(), &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata.IncludeCursor {
		t.Fatal("include_cursor was not propagated")
	}
	if metadata.Profile != capture.ProfileNativeJPEG || metadata.Format != "jpeg" {
		t.Fatalf("default profile metadata = %q/%q", metadata.Profile, metadata.Format)
	}
	if capturer.request.Profile != capture.ProfileNativeJPEG {
		t.Fatalf("capture profile = %q, want default native-jpeg", capturer.request.Profile)
	}
	if metadata.Foreground.ExecutableName != "game.exe" || metadata.Foreground.ProcessID != 42 {
		t.Fatalf("foreground process metadata = %+v", metadata.Foreground)
	}
	if metadata.Rule.Status != rules.StatusMatched || metadata.Rule.ID != "game.exe" || metadata.Rule.Agents == nil {
		t.Fatalf("rule navigation = %+v", metadata.Rule)
	}
	if metadata.Rule.Description != "Read the live Rule before acting." {
		t.Fatalf("rule description = %q", metadata.Rule.Description)
	}

	agentsRequest := httptest.NewRequest(http.MethodGet, metadata.Rule.Agents.URL, nil)
	agentsResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(agentsResponse, agentsRequest)
	if agentsResponse.Code != http.StatusOK {
		t.Fatalf("AGENTS status = %d, body = %s", agentsResponse.Code, agentsResponse.Body.String())
	}
	if agentsResponse.Header().Get("Content-Type") != "text/markdown; charset=utf-8" ||
		agentsResponse.Header().Get("ETag") != "" ||
		agentsResponse.Body.String() != "# Game guidance\n" {
		t.Fatal("AGENTS response does not match capture navigation")
	}

	contentRequest := httptest.NewRequest(http.MethodGet, metadata.ContentURL, nil)
	contentResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(contentResponse, contentRequest)
	if contentResponse.Code != http.StatusOK {
		t.Fatalf("content status = %d", contentResponse.Code)
	}
	if contentResponse.Header().Get("ETag") != `"`+metadata.SHA256+`"` {
		t.Fatal("missing or invalid ETag")
	}
	if contentResponse.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("content type = %q", contentResponse.Header().Get("Content-Type"))
	}
	if !bytes.Equal(contentResponse.Body.Bytes(), testResult().Content) {
		t.Fatal("downloaded content differs from capture")
	}
}

func TestCapturePropagatesExplicitProfile(t *testing.T) {
	capturer := &fakeCapturer{status: testStatus(), result: testResult()}
	server, _ := newTestServer(t, capturer)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(
		http.MethodPost, "/v1/captures",
		bytes.NewBufferString(`{"include_cursor":true,"profile":"1080p-jpeg"}`),
	))
	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if capturer.request.Profile != capture.Profile1080pJPEG {
		t.Fatalf("capture profile = %q", capturer.request.Profile)
	}
}

func TestCaptureRejectsUnknownProfile(t *testing.T) {
	server, _ := newTestServer(t, &fakeCapturer{status: testStatus(), result: testResult()})
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(
		http.MethodPost, "/v1/captures",
		bytes.NewBufferString(`{"include_cursor":true,"profile":"fastest"}`),
	))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	assertErrorCode(t, response.Body.Bytes(), "invalid_request")
}

func TestRuleDescriptionAndDocumentUpdateWithoutReload(t *testing.T) {
	server, _, ruleRoot := newTestServerAndRuleRoot(t, &fakeCapturer{status: testStatus(), result: testResult()}, time.Second)
	if err := os.WriteFile(
		filepath.Join(ruleRoot, rules.RuleFilename),
		[]byte(`{"schemaVersion":6,"description":"Updated live.","runtimeProfiles":{},"actions":{},"ephemeralActionSequence":{"allowedActions":[]},"registrations":{}}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ruleRoot, rules.AgentsFilename), []byte("# Updated live\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	captureResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(
		captureResponse,
		httptest.NewRequest(http.MethodPost, "/v1/captures", bytes.NewBufferString(`{"include_cursor":true}`)),
	)
	if captureResponse.Code != http.StatusCreated {
		t.Fatalf("capture status = %d, body = %s", captureResponse.Code, captureResponse.Body.String())
	}
	var metadata artifact.Metadata
	if err := json.Unmarshal(captureResponse.Body.Bytes(), &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata.Rule.Description != "Updated live." {
		t.Fatalf("rule description = %q", metadata.Rule.Description)
	}

	agentsResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(
		agentsResponse,
		httptest.NewRequest(http.MethodGet, metadata.Rule.Agents.URL, nil),
	)
	if agentsResponse.Code != http.StatusOK || agentsResponse.Body.String() != "# Updated live\n" {
		t.Fatalf("AGENTS status = %d, body = %q", agentsResponse.Code, agentsResponse.Body.String())
	}
}

func TestCaptureReportsUnmatchedRuleExplicitly(t *testing.T) {
	result := testResult()
	result.Foreground.ExecutableName = "explorer.exe"
	result.Foreground.ExecutablePath = `C:\Windows\explorer.exe`
	server, _ := newTestServer(t, &fakeCapturer{status: testStatus(), result: result})
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/captures", bytes.NewBufferString(`{"include_cursor":true}`)))
	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var metadata artifact.Metadata
	if err := json.Unmarshal(response.Body.Bytes(), &metadata); err != nil {
		t.Fatal(err)
	}
	if metadata.Rule.Status != rules.StatusUnmatched ||
		metadata.Rule.Description != rules.UnmatchedDescription ||
		metadata.Rule.ID != "" ||
		metadata.Rule.Agents != nil ||
		metadata.Rule.Scripts != nil ||
		metadata.Rule.Actions != nil ||
		metadata.Rule.Registrations != nil {
		t.Fatalf("rule navigation = %+v", metadata.Rule)
	}
}

func TestRuleScriptsCatalogLoadsLivePackageContract(t *testing.T) {
	server, _, ruleRoot := newTestServerAndRuleRoot(
		t,
		&fakeCapturer{status: testStatus(), result: testResult()},
		time.Second,
	)
	scriptRoot := filepath.Join(ruleRoot, "Actions", "status")
	writeTestScriptPackage(t, scriptRoot)
	descriptor := `{
	  "schemaVersion": 6,
	  "description": "Read the live Rule before acting.",
	  "runtimeProfiles": {},
	  "actions": {
	    "game/status": {
	      "path": "Actions/status",
	      "runtime": "windows-observation-v1",
	      "execution": {"completion":"return"},
	      "registrableAs": ["monitor", "reaction"]
	    }
	  },
	  "ephemeralActionSequence": {"allowedActions": []},
	  "registrations": {}
	}`
	if err := os.WriteFile(filepath.Join(ruleRoot, rules.RuleFilename), []byte(descriptor), 0o600); err != nil {
		t.Fatal(err)
	}

	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(
		response,
		httptest.NewRequest(http.MethodGet, "/v1/rules/game.exe/scripts", nil),
	)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var catalog scriptCatalogResponse
	if err := json.Unmarshal(response.Body.Bytes(), &catalog); err != nil {
		t.Fatal(err)
	}
	if catalog.RuleID != "game.exe" || len(catalog.Scripts) != 1 {
		t.Fatalf("catalog = %+v", catalog)
	}
	script := catalog.Scripts[0]
	if script.ID != "game/status" ||
		script.Runtime != rules.ObservationRuntimeV1 ||
		script.Title != "Read game status" ||
		script.Version != 1 ||
		script.Launcher.Method != http.MethodPost ||
		script.Launcher.URL != "/v1/scripts/run" ||
		script.Launcher.Authentication != "none" {
		t.Fatalf("script = %+v", script)
	}
	var inputSchema map[string]any
	if err := json.Unmarshal(script.InputSchema, &inputSchema); err != nil {
		t.Fatal(err)
	}
	if inputSchema["type"] != "object" {
		t.Fatalf("input schema = %#v", inputSchema)
	}
}

func TestRuleActionAndRegistrationCatalogsReturnExplicitContracts(t *testing.T) {
	server, _, ruleRoot := newTestServerAndRuleRoot(
		t,
		&fakeCapturer{status: testStatus(), result: testResult()},
		time.Second,
	)
	for _, relative := range []string{"Actions/read", "Actions/open"} {
		if err := os.MkdirAll(filepath.Join(ruleRoot, filepath.FromSlash(relative)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	descriptor := `{
	  "schemaVersion": 6,
	  "description": "Read the live Rule before acting.",
	  "runtimeProfiles": {},
	  "actions": {
	    "game/read": {"path":"Actions/read","runtime":"windows-observation-v1","execution":{"completion":"return"},"registrableAs":["monitor","reaction"]},
	    "game/open": {"path":"Actions/open","runtime":"windows-action-v1","execution":{"completion":"return"},"registrableAs":["reaction"]}
	  },
	  "ephemeralActionSequence": {"allowedActions": []},
	  "registrations": {
	    "game/read-fast": {
	      "type":"monitor",
	      "action":"game/read",
	      "input":{},
	      "monitor":{"intervalMs":2000,"emit":{"stream":"game.test","eventType":"game.status"}}
	    },
	    "game/open-ready": {
	      "type":"reaction",
	      "action":"game/open",
	      "input":{},
	      "reaction":{"stream":"game.test","eventType":"game.ready","match":{"payload.state":"^ready$"}}
	    }
	  }
	}`
	if err := os.WriteFile(filepath.Join(ruleRoot, rules.RuleFilename), []byte(descriptor), 0o600); err != nil {
		t.Fatal(err)
	}

	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(
		response,
		httptest.NewRequest(http.MethodGet, "/v3/rules/game.exe/actions", nil),
	)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var actions actionCatalogResponse
	if err := json.Unmarshal(response.Body.Bytes(), &actions); err != nil {
		t.Fatal(err)
	}
	if actions.RuleID != "game.exe" || len(actions.Actions) != 2 ||
		actions.Actions[0].ID != "game/open" ||
		actions.Actions[0].Runtime != "windows-action-v1" ||
		actions.Actions[1].ID != "game/read" ||
		len(actions.Actions[1].RegistrableAs) != 2 {
		t.Fatalf("actions = %+v", actions)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("action catalog must not be cached")
	}

	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(
		response,
		httptest.NewRequest(http.MethodGet, "/v3/rules/game.exe/registrations", nil),
	)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var registrations registrationCatalogResponse
	if err := json.Unmarshal(response.Body.Bytes(), &registrations); err != nil {
		t.Fatal(err)
	}
	if registrations.RuleID != "game.exe" || len(registrations.Registrations) != 2 ||
		registrations.Registrations[0].ID != "game/open-ready" ||
		registrations.Registrations[0].Type != rules.RegistrationReaction ||
		registrations.Registrations[1].ID != "game/read-fast" ||
		registrations.Registrations[1].ActionID != "game/read" {
		t.Fatalf("registrations = %+v", registrations)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("registration catalog must not be cached")
	}
}

func TestScriptRunUsesGenericInvocationWithoutAuthentication(t *testing.T) {
	executor := &fakeScriptExecutor{
		result: json.RawMessage(`{"ok":true,"capability":"game/status","output":{"ready":true}}`),
	}
	server, _ := newTestServerWithExecutor(
		t,
		&fakeCapturer{status: testStatus(), result: testResult()},
		time.Second,
		executor,
	)
	body := `{"capability":"game/status","inputs":{"detail":true}}`
	request := httptest.NewRequest(http.MethodPost, "/v1/scripts/run", strings.NewReader(body))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if executor.calls != 1 ||
		executor.invocation.Capability != "game/status" ||
		executor.invocation.Inputs["detail"] != true {
		t.Fatalf("executor = %+v", executor)
	}
}

func TestScriptRunRejectsDuplicateJSONAndReportsLaunchFailure(t *testing.T) {
	executor := &fakeScriptExecutor{err: errors.New("owning Rule process mismatch")}
	server, _ := newTestServerWithExecutor(
		t,
		&fakeCapturer{status: testStatus(), result: testResult()},
		time.Second,
		executor,
	)
	duplicate := httptest.NewRequest(
		http.MethodPost,
		"/v1/scripts/run",
		strings.NewReader(`{"capability":"one","capability":"two","inputs":{}}`),
	)
	duplicateResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(duplicateResponse, duplicate)
	if duplicateResponse.Code != http.StatusBadRequest || executor.calls != 0 {
		t.Fatalf("duplicate status = %d, calls = %d", duplicateResponse.Code, executor.calls)
	}

	removedRoots := httptest.NewRequest(
		http.MethodPost,
		"/v1/scripts/run",
		strings.NewReader(`{"capability":"game/status","inputs":{},"fileRoots":{"caller":"C:\\data"}}`),
	)
	removedRootsResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(removedRootsResponse, removedRoots)
	if removedRootsResponse.Code != http.StatusBadRequest || executor.calls != 0 {
		t.Fatalf("removed roots status = %d, calls = %d", removedRootsResponse.Code, executor.calls)
	}

	failed := httptest.NewRequest(
		http.MethodPost,
		"/v1/scripts/run",
		strings.NewReader(`{"capability":"game/status","inputs":{}}`),
	)
	failedResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(failedResponse, failed)
	if failedResponse.Code != http.StatusUnprocessableEntity {
		t.Fatalf("failure status = %d, body = %s", failedResponse.Code, failedResponse.Body.String())
	}
	assertErrorCode(t, failedResponse.Body.Bytes(), "script_launch_failed")
}

func TestActionInvokeFiniteAndStreamingContracts(t *testing.T) {
	finite := &fakeActionService{invokeResult: actionrun.Invocation{
		InvocationID: "act_finite", ActionID: "game/read", RuleID: "game.exe", Runtime: "windows-action-v1",
		State: actionrun.StateCompleted, Execution: rules.ActionExecution{Completion: rules.CompletionReturn},
		Output: json.RawMessage(`{"ready":true}`),
	}}
	server, _ := newTestServerWithActionService(t, finite)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(
		http.MethodPost, "/v1/actions/invoke", strings.NewReader(`{"actionId":"game/read","inputs":{}}`),
	))
	if response.Code != http.StatusOK || response.Header().Get("Location") != "" {
		t.Fatalf("finite status = %d, location = %q, body = %s", response.Code, response.Header().Get("Location"), response.Body.String())
	}
	if finite.invocation.Capability != "game/read" {
		t.Fatalf("finite invocation = %+v", finite.invocation)
	}

	streaming := &fakeActionService{invokeResult: actionrun.Invocation{
		InvocationID: "act_stream", ActionID: "game/workflow", RuleID: "game.exe", Runtime: rules.StreamingActionRuntimeV1,
		State:     actionrun.StateRunning,
		Execution: rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: rules.LifecycleLinear, Interruptible: true},
		Watch:     &actionrun.WatchTarget{URL: "/v1/action-invocations/act_stream/events?after=7", ContentType: "application/x-ndjson", AfterCursor: 7},
		Stop:      &actionrun.StopTarget{Method: http.MethodPost, URL: "/v1/action-invocations/act_stream/stop"},
	}}
	server, _ = newTestServerWithActionService(t, streaming)
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(
		http.MethodPost, "/v1/actions/invoke", strings.NewReader(`{"actionId":"game/workflow","inputs":{}}`),
	))
	if response.Code != http.StatusAccepted || response.Header().Get("Location") != "/v1/action-invocations/act_stream" {
		t.Fatalf("stream status = %d, location = %q, body = %s", response.Code, response.Header().Get("Location"), response.Body.String())
	}
}

func TestEphemeralStarlarkActionUploadAndStrictRequest(t *testing.T) {
	archive := testStarlarkArchive(t)
	service := &fakeActionService{starlarkResult: actionrun.Invocation{
		InvocationID: "act_starlark", ActionID: actionrun.EphemeralStarlarkActionID,
		Runtime: windowsautomation.RuntimeID, State: actionrun.StateRunning,
		Execution: rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: rules.LifecycleLinear, Interruptible: true},
		Watch:     &actionrun.WatchTarget{URL: "/v1/action-invocations/act_starlark/events?after=4", ContentType: "application/x-ndjson", AfterCursor: 4},
		Stop:      &actionrun.StopTarget{Method: http.MethodPost, URL: "/v1/action-invocations/act_starlark/stop"},
	}}
	server, _ := newTestServerWithActionService(t, service)
	body, err := json.Marshal(map[string]any{
		"schemaVersion": 1, "packageBase64": base64.StdEncoding.EncodeToString(archive),
		"inputs": map[string]any{"value": "remote"},
	})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/starlark-actions/invoke", bytes.NewReader(body)))
	if response.Code != http.StatusAccepted || response.Header().Get("Location") != "/v1/action-invocations/act_starlark" {
		t.Fatalf("status = %d, location = %q, body = %s", response.Code, response.Header().Get("Location"), response.Body.String())
	}
	if service.starlarkPackage == nil || service.starlarkPackage.Digest == "" || service.starlarkInputs["value"] != "remote" {
		t.Fatalf("uploaded package = %+v, inputs = %+v", service.starlarkPackage, service.starlarkInputs)
	}

	for _, invalid := range []string{
		`{"schemaVersion":1,"schemaVersion":1,"packageBase64":"x","inputs":{}}`,
		`{"schemaVersion":1,"packageBase64":"not-base64","inputs":{}}`,
		`{"schemaVersion":1,"packageBase64":"eA==","inputs":{},"unknown":true}`,
	} {
		failed := httptest.NewRecorder()
		server.Handler().ServeHTTP(failed, httptest.NewRequest(http.MethodPost, "/v1/starlark-actions/invoke", strings.NewReader(invalid)))
		if failed.Code != http.StatusBadRequest {
			t.Fatalf("invalid request %q status = %d, body = %s", invalid, failed.Code, failed.Body.String())
		}
		assertErrorCode(t, failed.Body.Bytes(), "invalid_starlark_action")
	}
}

func TestWindowsExecutionInvokeStrictRequest(t *testing.T) {
	service := &fakeActionService{executionResult: actionrun.Invocation{
		InvocationID: "act_exec", ActionID: actionrun.EphemeralExecutionActionID,
		Runtime: windowsexec.RuntimeID, State: actionrun.StateRunning,
		Execution: rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: rules.LifecycleLinear, Interruptible: true},
		Watch:     &actionrun.WatchTarget{URL: "/v1/action-invocations/act_exec/events?after=8", ContentType: "application/x-ndjson", AfterCursor: 8},
		Stop:      &actionrun.StopTarget{Method: http.MethodPost, URL: "/v1/action-invocations/act_exec/stop"},
	}}
	server, _ := newTestServerWithActionService(t, service)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(
		http.MethodPost, "/v1/executions/invoke",
		strings.NewReader(`{"schemaVersion":1,"operation":"run","executable":"whoami.exe","argv":[]}`),
	))
	if response.Code != http.StatusAccepted || response.Header().Get("Location") != "/v1/action-invocations/act_exec" {
		t.Fatalf("status = %d, location = %q, body = %s", response.Code, response.Header().Get("Location"), response.Body.String())
	}
	if service.execution.Operation != windowsexec.OperationRun || service.execution.Executable != "whoami.exe" || service.execution.Argv == nil {
		t.Fatalf("execution request = %+v", service.execution)
	}
	for _, invalid := range []string{
		`{"schemaVersion":1,"schemaVersion":1,"operation":"run","executable":"whoami.exe","argv":[]}`,
		`{"schemaVersion":2,"operation":"run","executable":"whoami.exe","argv":[]}`,
		`{"schemaVersion":1,"operation":"shell","executable":"whoami.exe","argv":[]}`,
		`{"schemaVersion":1,"operation":"run","executable":"whoami.exe","argv":[],"command":"whoami"}`,
	} {
		failed := httptest.NewRecorder()
		server.Handler().ServeHTTP(failed, httptest.NewRequest(http.MethodPost, "/v1/executions/invoke", strings.NewReader(invalid)))
		if failed.Code != http.StatusBadRequest {
			t.Fatalf("invalid request %q status = %d, body = %s", invalid, failed.Code, failed.Body.String())
		}
		assertErrorCode(t, failed.Body.Bytes(), "invalid_execution_request")
	}
}

func TestDirectKeyInputInvokeStrictRequest(t *testing.T) {
	service := &fakeActionService{directKeyResult: actionrun.Invocation{
		InvocationID: "act_key", ActionID: actionrun.DirectKeyInputActionID,
		Runtime: rules.WindowsKeyActionRuntimeV1, State: actionrun.StateRunning,
		Execution: rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: rules.LifecycleLinear, Interruptible: true},
		Watch:     &actionrun.WatchTarget{URL: "/v1/action-invocations/act_key/events?after=9", ContentType: "application/x-ndjson", AfterCursor: 9},
		Stop:      &actionrun.StopTarget{Method: http.MethodPost, URL: "/v1/action-invocations/act_key/stop"},
	}}
	server, _ := newTestServerWithActionService(t, service)
	body := `{"schemaVersion":1,"expectedForeground":{"processId":42,"executableName":"Game.exe","executablePath":"C:\\Games\\Game.exe"},"key":"Key_Home","holdMs":180}`
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/key-inputs/invoke", strings.NewReader(body)))
	if response.Code != http.StatusAccepted || response.Header().Get("Location") != "/v1/action-invocations/act_key" {
		t.Fatalf("status = %d, location = %q, body = %s", response.Code, response.Header().Get("Location"), response.Body.String())
	}
	if service.directKey.Key != "Key_Home" || service.directKey.HoldMS != 180 || service.directKey.ExpectedForeground.ProcessID != 42 {
		t.Fatalf("direct key request = %+v", service.directKey)
	}

	for _, invalid := range []string{
		`{"schemaVersion":1,"schemaVersion":1,"expectedForeground":{"processId":42,"executableName":"Game.exe","executablePath":"C:\\Games\\Game.exe"},"key":"Key_Home","holdMs":40}`,
		`{"schemaVersion":1,"expectedForeground":{"processId":42,"executableName":"Game.exe","executablePath":"C:\\Games\\Game.exe"},"key":"Key_Home","holdMs":40,"unknown":true}`,
		`{"schemaVersion":1,"expectedForeground":{"processId":0,"executableName":"Game.exe","executablePath":"C:\\Games\\Game.exe"},"key":"Key_Home","holdMs":40}`,
		`{"schemaVersion":1,"expectedForeground":{"processId":42,"executableName":"Game.exe","executablePath":"C:\\Games\\Game.exe"},"key":"Home","holdMs":40}`,
	} {
		failed := httptest.NewRecorder()
		server.Handler().ServeHTTP(failed, httptest.NewRequest(http.MethodPost, "/v1/key-inputs/invoke", strings.NewReader(invalid)))
		if failed.Code != http.StatusBadRequest {
			t.Fatalf("invalid request %q status = %d, body = %s", invalid, failed.Code, failed.Body.String())
		}
		assertErrorCode(t, failed.Body.Bytes(), "invalid_key_input_request")
	}
}

func TestActionSequenceToolAndInvokeContracts(t *testing.T) {
	service := &fakeActionService{
		toolSchema: actionsequence.ToolSchema{
			Type: "function", Name: "run_action_sequence", Strict: true,
			Parameters: map[string]any{"type": "object"},
		},
		sequenceResult: actionrun.Invocation{
			InvocationID: "act_sequence", ActionID: actionsequence.ActionID, RuleID: "game.exe", Runtime: actionsequence.RuntimeID,
			State:     actionrun.StateRunning,
			Execution: rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: rules.LifecycleLinear, Interruptible: true},
			Watch:     &actionrun.WatchTarget{URL: "/v1/action-invocations/act_sequence/events?after=0", ContentType: "application/x-ndjson"},
			Stop:      &actionrun.StopTarget{Method: http.MethodPost, URL: "/v1/action-invocations/act_sequence/stop"},
		},
	}
	server, _ := newTestServerWithActionService(t, service)

	schemaResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(schemaResponse, httptest.NewRequest(http.MethodGet, "/v3/rules/game.exe/action-sequence-tool", nil))
	if schemaResponse.Code != http.StatusOK || !strings.Contains(schemaResponse.Body.String(), `"name":"run_action_sequence"`) {
		t.Fatalf("schema status = %d, body = %s", schemaResponse.Code, schemaResponse.Body.String())
	}

	invokeResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(invokeResponse, httptest.NewRequest(
		http.MethodPost, "/v1/action-sequences/invoke",
		strings.NewReader(`{"ruleId":"game.exe","steps":[{"action":"game/read","inputs":{"enabled":true}}]}`),
	))
	if invokeResponse.Code != http.StatusAccepted || invokeResponse.Header().Get("Location") != "/v1/action-invocations/act_sequence" {
		t.Fatalf("invoke status = %d, location = %q, body = %s", invokeResponse.Code, invokeResponse.Header().Get("Location"), invokeResponse.Body.String())
	}
	if service.sequence.RuleID != "game.exe" || len(service.sequence.Steps) != 1 || service.sequence.Steps[0].Action != "game/read" {
		t.Fatalf("sequence = %+v", service.sequence)
	}
}

func TestActionSequenceToolReportsUndeclaredCapabilityWithoutInternalError(t *testing.T) {
	service := &fakeActionService{toolSchemaErr: actionsequence.ErrNoAllowedActions}
	server, _ := newTestServerWithActionService(t, service)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v3/rules/game.exe/action-sequence-tool", nil))
	if response.Code != http.StatusNotFound || !strings.Contains(response.Body.String(), `"code":"action_sequence_unavailable"`) {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
}

func TestActionSequenceRequestRejectsUnknownShapeAndRuleConflict(t *testing.T) {
	service := &fakeActionService{sequenceErr: actionrun.ErrRuleSequenceActive}
	server, _ := newTestServerWithActionService(t, service)

	invalid := httptest.NewRecorder()
	server.Handler().ServeHTTP(invalid, httptest.NewRequest(
		http.MethodPost, "/v1/action-sequences/invoke",
		strings.NewReader(`{"ruleId":"game.exe","steps":[],"loop":true}`),
	))
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid status = %d, body = %s", invalid.Code, invalid.Body.String())
	}
	assertErrorCode(t, invalid.Body.Bytes(), "invalid_action_sequence_request")

	conflict := httptest.NewRecorder()
	server.Handler().ServeHTTP(conflict, httptest.NewRequest(
		http.MethodPost, "/v1/action-sequences/invoke",
		strings.NewReader(`{"ruleId":"game.exe","steps":[{"action":"game/read","inputs":{}}]}`),
	))
	if conflict.Code != http.StatusConflict {
		t.Fatalf("conflict status = %d, body = %s", conflict.Code, conflict.Body.String())
	}
	assertErrorCode(t, conflict.Body.Bytes(), "rule_action_conflict")
}

func TestActionInvocationWatchStatusAndStop(t *testing.T) {
	service := &fakeActionService{
		getResult: actionrun.Invocation{
			InvocationID: "act_stream", State: actionrun.StateRunning,
			Execution: rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: rules.LifecycleLoop, Interruptible: true},
		},
		stopResult: actionrun.Invocation{
			InvocationID: "act_stream", State: actionrun.StateCancelling,
			Execution: rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: rules.LifecycleLoop, Interruptible: true},
		},
		events: []eventstream.Event{
			{SchemaVersion: 1, Sequence: 8, EventID: "evt_8", Type: "action.started", CorrelationID: "act_stream", Payload: json.RawMessage(`{"state":"RUNNING"}`)},
			{SchemaVersion: 1, Sequence: 9, EventID: "evt_9", Type: "action.completed", CorrelationID: "act_stream", Payload: json.RawMessage(`{"state":"COMPLETED"}`)},
		},
	}
	server, _ := newTestServerWithActionService(t, service)

	statusResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(statusResponse, httptest.NewRequest(http.MethodGet, "/v1/action-invocations/act_stream", nil))
	if statusResponse.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", statusResponse.Code, statusResponse.Body.String())
	}

	stopResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(stopResponse, httptest.NewRequest(http.MethodPost, "/v1/action-invocations/act_stream/stop", nil))
	if stopResponse.Code != http.StatusAccepted || !strings.Contains(stopResponse.Body.String(), actionrun.StateCancelling) {
		t.Fatalf("stop status = %d, body = %s", stopResponse.Code, stopResponse.Body.String())
	}

	eventsResponse := httptest.NewRecorder()
	server.Handler().ServeHTTP(eventsResponse, httptest.NewRequest(http.MethodGet, "/v1/action-invocations/act_stream/events?after=7", nil))
	if eventsResponse.Code != http.StatusOK || eventsResponse.Header().Get("Content-Type") != "application/x-ndjson" || service.after != 7 {
		t.Fatalf("events status = %d, after = %d, headers = %+v", eventsResponse.Code, service.after, eventsResponse.Header())
	}
	lines := strings.Split(strings.TrimSpace(eventsResponse.Body.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[1], "action.completed") {
		t.Fatalf("event lines = %q", lines)
	}
}

func TestActionInvocationErrorsAreExplicit(t *testing.T) {
	service := &fakeActionService{getErr: actionrun.ErrInvocationNotFound, stopErr: actionrun.ErrNotInterruptible}
	server, _ := newTestServerWithActionService(t, service)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/action-invocations/missing", nil))
	if response.Code != http.StatusNotFound {
		t.Fatalf("get status = %d, body = %s", response.Code, response.Body.String())
	}
	response = httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/action-invocations/act_fixed/stop", nil))
	if response.Code != http.StatusConflict {
		t.Fatalf("stop status = %d, body = %s", response.Code, response.Body.String())
	}
}

func TestRuleDocumentRejectsUnknownAndNonCanonicalIDs(t *testing.T) {
	server, _ := newTestServer(t, &fakeCapturer{status: testStatus(), result: testResult()})
	for _, path := range []string{
		"/v1/rules/unknown.exe/AGENTS.md",
		"/v1/rules/GAME.EXE/AGENTS.md",
	} {
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusNotFound {
			t.Fatalf("path %q status = %d, want 404", path, response.Code)
		}
		assertErrorCode(t, response.Body.Bytes(), "rule_not_found")
	}
}

func TestCaptureRequestIsStrict(t *testing.T) {
	server, _ := newTestServer(t, &fakeCapturer{status: testStatus(), result: testResult()})
	tests := []string{
		`{}`,
		`{"include_cursor":true,"unknown":1}`,
		`{"include_cursor":true} {}`,
	}
	for _, body := range tests {
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/captures", bytes.NewBufferString(body)))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("body %q status = %d, want 400", body, response.Code)
		}
		assertErrorCode(t, response.Body.Bytes(), "invalid_request")
	}
}

func TestConcurrentCaptureReturnsBusy(t *testing.T) {
	fake := &fakeCapturer{
		status:  testStatus(),
		result:  testResult(),
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	server, _ := newTestServer(t, fake)
	firstDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/captures", bytes.NewBufferString(`{"include_cursor":true}`)))
		firstDone <- response
	}()
	<-fake.started

	second := httptest.NewRecorder()
	server.Handler().ServeHTTP(second, httptest.NewRequest(http.MethodPost, "/v1/captures", bytes.NewBufferString(`{"include_cursor":true}`)))
	if second.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", second.Code)
	}
	assertErrorCode(t, second.Body.Bytes(), "capture_busy")
	close(fake.release)
	if response := <-firstDone; response.Code != http.StatusCreated {
		t.Fatalf("first capture status = %d", response.Code)
	}
}

func TestCaptureTimeoutHasStableError(t *testing.T) {
	fake := &fakeCapturer{
		status:  testStatus(),
		result:  testResult(),
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	server, _ := newTestServerWithTimeout(t, fake, 10*time.Millisecond)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/captures", bytes.NewBufferString(`{"include_cursor":true}`)))
	if response.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, want 504", response.Code)
	}
	assertErrorCode(t, response.Body.Bytes(), "capture_timeout")
}

func TestCaptureFailureDoesNotCreateArtifact(t *testing.T) {
	fake := &fakeCapturer{
		status:     testStatus(),
		captureErr: capture.Failure("desktop_unavailable", "interactive desktop is unavailable", errors.New("locked")),
	}
	server, store := newTestServer(t, fake)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/captures", bytes.NewBufferString(`{"include_cursor":true}`)))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
	assertErrorCode(t, response.Body.Bytes(), "desktop_unavailable")
	count, err := store.Count(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("artifact count = %d, want 0", count)
	}
}

func TestLatestMissingReturnsStableError(t *testing.T) {
	server, _ := newTestServer(t, &fakeCapturer{status: testStatus(), result: testResult()})
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/captures/latest", nil))
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.Code)
	}
	assertErrorCode(t, response.Body.Bytes(), "artifact_not_found")
}

func newTestServer(t *testing.T, capturer capture.Capturer) (*Server, *artifact.Store) {
	t.Helper()
	return newTestServerWithTimeout(t, capturer, time.Second)
}

func newTestServerWithTimeout(t *testing.T, capturer capture.Capturer, timeout time.Duration) (*Server, *artifact.Store) {
	t.Helper()
	server, store, _ := newTestServerAndRuleRoot(t, capturer, timeout)
	return server, store
}

func newTestServerWithExecutor(
	t *testing.T,
	capturer capture.Capturer,
	timeout time.Duration,
	executor PublicScriptExecutor,
) (*Server, *artifact.Store) {
	t.Helper()
	server, store, ruleRoot := newTestServerAndRuleRootWithExecutor(t, capturer, timeout, executor)
	if err := os.MkdirAll(filepath.Join(ruleRoot, "Actions", "status"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(ruleRoot, rules.RuleFilename),
		[]byte(`{"schemaVersion":6,"description":"Read the live Rule before acting.","runtimeProfiles":{},"actions":{"game/status":{"path":"Actions/status","runtime":"windows-observation-v1","execution":{"completion":"return"},"registrableAs":[]}},"ephemeralActionSequence":{"allowedActions":[]},"registrations":{}}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	return server, store
}

func newTestServerWithActionService(t *testing.T, actions ActionService) (*Server, *artifact.Store) {
	t.Helper()
	server, store, _ := newTestServerAndRuleRootWithServices(
		t,
		&fakeCapturer{status: testStatus(), result: testResult()},
		time.Second,
		&fakeScriptExecutor{result: json.RawMessage(`{"ok":true}`)},
		actions,
	)
	return server, store
}

func newTestServerAndRuleRoot(t *testing.T, capturer capture.Capturer, timeout time.Duration) (*Server, *artifact.Store, string) {
	t.Helper()
	return newTestServerAndRuleRootWithExecutor(
		t,
		capturer,
		timeout,
		&fakeScriptExecutor{result: json.RawMessage(`{"ok":true}`)},
	)
}

func newTestServerAndRuleRootWithExecutor(
	t *testing.T,
	capturer capture.Capturer,
	timeout time.Duration,
	executor PublicScriptExecutor,
) (*Server, *artifact.Store, string) {
	t.Helper()
	return newTestServerAndRuleRootWithServices(t, capturer, timeout, executor, &fakeActionService{})
}

func newTestServerAndRuleRootWithServices(
	t *testing.T,
	capturer capture.Capturer,
	timeout time.Duration,
	executor PublicScriptExecutor,
	actions ActionService,
) (*Server, *artifact.Store, string) {
	t.Helper()
	store, err := artifact.New(t.TempDir(), 100)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	rulesRoot := t.TempDir()
	ruleRoot := filepath.Join(rulesRoot, "game.exe")
	if err := os.Mkdir(ruleRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(ruleRoot, rules.RuleFilename),
		[]byte(`{"schemaVersion":6,"description":"Read the live Rule before acting.","runtimeProfiles":{},"actions":{},"ephemeralActionSequence":{"allowedActions":[]},"registrations":{}}`),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ruleRoot, rules.AgentsFilename), []byte("# Game guidance\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ruleStore, err := rules.New(rulesRoot)
	if err != nil {
		t.Fatal(err)
	}
	server, err := New(
		capturer,
		store,
		ruleStore,
		executor,
		actions,
		&fakeProcessCollector{result: processinventory.Snapshot{
			SchemaVersion: processinventory.SchemaVersion,
			Runtime:       processinventory.RuntimeID,
			ObservedAt:    time.Date(2026, 9, 15, 1, 2, 3, 0, time.UTC),
			Processes:     []processinventory.Process{},
			Services:      []processinventory.Service{},
		}},
		timeout,
		"test",
		"127.0.0.1:8787",
		logger,
	)
	if err != nil {
		t.Fatal(err)
	}
	return server, store, ruleRoot
}

func testStatus() capture.Status {
	return capture.Status{
		Supported: true,
		Monitor: capture.Monitor{
			DeviceName: "\\\\.\\DISPLAY1",
			Width:      1920,
			Height:     1080,
			ColorSpace: "RGB_FULL_G22_NONE_P709",
		},
	}
}

func testStarlarkArchive(t *testing.T) []byte {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"manifest.json":      `{"schemaVersion":1,"version":1,"title":"HTTP fixture","entrypoint":"main.star","taskDocument":"TASK.md","inputSchema":"input.schema.json","outputSchema":"output.schema.json","files":["main.star","TASK.md","input.schema.json","output.schema.json"],"limits":{"wallTimeMs":1000,"maxSteps":10000,"maxResultBytes":4096,"maxProcessOutputBytes":4096}}`,
		"main.star":          "def main(ctx):\n    return {\"value\": ctx.inputs[\"value\"]}\n",
		"TASK.md":            "# HTTP fixture\n",
		"input.schema.json":  `{"type":"object","required":["value"],"properties":{"value":{"type":"string"}},"additionalProperties":false}`,
		"output.schema.json": `{"type":"object","required":["value"],"properties":{"value":{"type":"string"}},"additionalProperties":false}`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	archive, err := windowsautomation.ArchiveDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	return archive
}

func testResult() capture.Result {
	var encoded bytes.Buffer
	imageValue := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	imageValue.SetNRGBA(0, 0, color.NRGBA{R: 10, G: 20, B: 30, A: 255})
	if err := jpeg.Encode(&encoded, imageValue, &jpeg.Options{Quality: 90}); err != nil {
		panic(err)
	}
	monitor := testStatus().Monitor
	monitor.Width = 1
	monitor.Height = 1
	return capture.Result{
		Content: encoded.Bytes(), Profile: capture.ProfileNativeJPEG,
		Format: "jpeg", ContentType: "image/jpeg", FileExtension: ".jpg",
		Quality: 90, ChromaSubsampling: "444",
		Width: 1, Height: 1, Monitor: monitor,
		Foreground: foreground.Info{
			ObservedAt:     time.Date(2026, 7, 27, 1, 2, 3, 4, time.UTC),
			ProcessID:      42,
			ExecutableName: "game.exe",
			ExecutablePath: `C:\Games\game.exe`,
			WindowTitle:    "Game",
		},
		CapturePixelFormat: "B8G8R8A8_UNORM",
	}
}

func assertErrorCode(t *testing.T, body []byte, want string) {
	t.Helper()
	var envelope ErrorEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Error.Code != want {
		t.Fatalf("error code = %q, want %q", envelope.Error.Code, want)
	}
}

func writeTestScriptPackage(t *testing.T, root string) {
	t.Helper()
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"manifest.json": `{
		  "schemaVersion": 2,
		  "version": 1,
		  "title": "Read game status",
		  "entrypoint": "main.star",
		  "taskDocument": "TASK.md",
		  "inputSchema": "input.schema.json",
		  "outputSchema": "output.schema.json",
		  "files": ["main.star", "TASK.md", "input.schema.json", "output.schema.json"],
		  "permissions": {
		    "memory": null,
		    "file": {
		      "roots": [{
		        "id": "game-files",
		        "resolver": {
		          "kind": "windows-known-folder",
		          "knownFolder": "LocalAppData",
		          "relative": "Game/files"
		        }
		      }],
		      "operations": ["stat"],
		      "maxCalls": 1,
		      "maxBytesRead": 1024
		    }
		  },
		  "limits": {
		    "wallTimeMs": 1000,
		    "maxSteps": 1000,
		    "maxResultBytes": 1024,
		    "maxLogBytes": 1024
		  }
		}`,
		"main.star":         "def main(ctx):\n    return {\"ok\": True}\n",
		"TASK.md":           "# Read status\n",
		"input.schema.json": `{"type":"object","additionalProperties":false}`,
		"output.schema.json": `{
		  "type": "object",
		  "additionalProperties": false,
		  "required": ["ok"],
		  "properties": {"ok": {"type": "boolean"}}
		}`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWatchRejectsExpiredCursorBeforeWritingHeaders(t *testing.T) {
	service := &fakeActionService{cursorErr: eventstream.ErrCursorExpired}
	server, _ := newTestServerWithActionService(t, service)
	recorder := httptest.NewRecorder()
	server.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/action-invocations/act_history/events?after=1", nil))
	if recorder.Code != http.StatusGone || service.after != 0 {
		t.Fatalf("status=%d stream after=%d", recorder.Code, service.after)
	}
	assertErrorCode(t, recorder.Body.Bytes(), "event_cursor_expired")
}

func TestCaptureAdvertisesLiveSkillsWithoutCompanion(t *testing.T) {
	server, _, rule := newTestServerAndRuleRoot(t, &fakeCapturer{status: testStatus(), result: testResult()}, 3*time.Second)
	captureOnce := func() rules.Resolution {
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/captures", strings.NewReader(`{"include_cursor":false}`)))
		var m artifact.Metadata
		if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &m) != nil || m.Rule.Validate() != nil {
			t.Fatalf("capture %d %s", w.Code, w.Body)
		}
		return m.Rule
	}
	if r := captureOnce(); r.Skills != nil {
		t.Fatal("advertised undeclared Skills")
	}
	dir := filepath.Join(rule, "Skills", "example")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(file, data string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(rule, "rule.json"), `{"schemaVersion":6,"description":"Game","skills":["Skills/example"],"runtimeProfiles":{},"actions":{},"ephemeralActionSequence":{"allowedActions":[]},"registrations":{}}`)
	write(filepath.Join(dir, "SKILL.md"), "---\nname: example\ndescription: Test guide.\n---\nInstructions\n")
	first := captureOnce()
	if len(first.Skills) != 1 || first.Skills[0].Entry != "/v1/skills/game.exe/example/SKILL.md" || first.Skills[0].Description != "Test guide." {
		t.Fatal(first)
	}
	write(filepath.Join(dir, "read.py"), "print('test')\n")
	second := captureOnce()
	if len(second.Skills) != 1 || first.Skills[0].SHA256 == second.Skills[0].SHA256 {
		t.Fatal("new helper did not change digest")
	}
	second.Skills[0].Download = "https://invalid.example/download"
	if second.Validate() == nil {
		t.Fatal("accepted external Skill URL")
	}
	write(filepath.Join(dir, "SKILL.md"), "incomplete")
	invalid := httptest.NewRecorder()
	server.Handler().ServeHTTP(invalid, httptest.NewRequest(http.MethodPost, "/v1/captures", strings.NewReader(`{"include_cursor":false}`)))
	if invalid.Code != http.StatusServiceUnavailable || strings.Contains(invalid.Body.String(), filepath.Base(rule)+"/Skills") {
		t.Fatalf("invalid Skill publication: %d %s", invalid.Code, invalid.Body)
	}
	assertErrorCode(t, invalid.Body.Bytes(), "skill_publication_invalid")
	write(filepath.Join(dir, "SKILL.md"), "---\nname: example\ndescription: Restored guide.\n---\nInstructions\n")
	if restored := captureOnce(); len(restored.Skills) != 1 || restored.Skills[0].Description != "Restored guide." {
		t.Fatal("failed to rediscover the repaired guide")
	}
	r := httptest.NewRequest(http.MethodGet, "/v1/companion", nil)
	r.Header.Set("Connection", "Upgrade")
	r.Header.Set("Upgrade", "windowsagent-companion/1")
	w := httptest.NewRecorder()
	server.Handler().ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatalf("legacy endpoint status %d", w.Code)
	}
}
