package watchdog

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

type fakeScheduledTask struct {
	description  string
	states       []uint32
	stateIndex   int
	stopErr      error
	runErr       error
	calls        []string
	beforeVerify func(bool)
}

func testRecoveryRequest() RecoveryRequest {
	return RecoveryRequest{RecoveryConfig: RecoveryConfig{ScheduledTaskName: "task", ExpectedTaskDescription: "owned"},
		ExecutablePath: `C:\Agent\target.exe`, RequireInteractiveSession: true, ObservedPID: 123}
}

func (f *fakeScheduledTask) Verify(_ context.Context, r RecoveryRequest, stopping bool) error {
	f.calls = append(f.calls, "verify")
	if f.beforeVerify != nil {
		f.beforeVerify(stopping)
	}
	if f.description != r.ExpectedTaskDescription {
		return errTaskIdentity
	}
	return nil
}

func (f *fakeScheduledTask) State() (uint32, error) {
	f.calls = append(f.calls, "state")
	if len(f.states) == 0 {
		return 0, errors.New("missing fake state")
	}
	state := f.states[f.stateIndex]
	if f.stateIndex < len(f.states)-1 {
		f.stateIndex++
	}
	return state, nil
}

func (f *fakeScheduledTask) Stop() error {
	f.calls = append(f.calls, "stop")
	return f.stopErr
}

func (f *fakeScheduledTask) Run() error {
	f.calls = append(f.calls, "run")
	return f.runErr
}

func TestRestartScheduledTaskStartsStoppedOwnedTask(t *testing.T) {
	task := &fakeScheduledTask{description: "owned", states: []uint32{3}}
	recovery := testRecoveryRequest()
	if err := restartScheduledTask(context.Background(), recovery, task); err != nil {
		t.Fatalf("restartScheduledTask: %v", err)
	}
	want := []string{"state", "verify", "run"}
	if !reflect.DeepEqual(task.calls, want) {
		t.Fatalf("calls = %v, want %v", task.calls, want)
	}
}

func TestRestartScheduledTaskStopsRunningTaskBeforeStart(t *testing.T) {
	task := &fakeScheduledTask{description: "owned", states: []uint32{taskStateRunning, 3}}
	recovery := testRecoveryRequest()
	if err := restartScheduledTask(context.Background(), recovery, task); err != nil {
		t.Fatalf("restartScheduledTask: %v", err)
	}
	want := []string{"state", "verify", "stop", "state", "verify", "run"}
	if !reflect.DeepEqual(task.calls, want) {
		t.Fatalf("calls = %v, want %v", task.calls, want)
	}
}

func TestRestartScheduledTaskRejectsDescriptionMismatch(t *testing.T) {
	task := &fakeScheduledTask{description: "other", states: []uint32{3}}
	recovery := testRecoveryRequest()
	if err := restartScheduledTask(context.Background(), recovery, task); err == nil {
		t.Fatal("restartScheduledTask unexpectedly succeeded")
	}
	want := []string{"state", "verify"}
	if !reflect.DeepEqual(task.calls, want) {
		t.Fatalf("calls = %v, want %v", task.calls, want)
	}
}
