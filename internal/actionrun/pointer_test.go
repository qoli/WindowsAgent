package actionrun

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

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
