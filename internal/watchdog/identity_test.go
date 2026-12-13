package watchdog

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"
)

func TestIdentityRequiresUniqueProcessAndRootTask(t *testing.T) {
	for name, change := range map[string]func(*Target){
		"task case alias":   func(t *Target) { t.Recovery.ScheduledTaskName = "AGENT EVENT STREAM" },
		"nested task":       func(t *Target) { t.Recovery.ScheduledTaskName = `Folder\Target` },
		"same executable":   func(t *Target) { t.Probes[0].ExecutablePath = `c:/Agent/test/../WINDOWS-EVENT-STREAM.exe` },
		"self":              func(t *Target) { t.Probes[0].ExecutablePath = `C:\install\Windows-Watchdog.exe` },
		"missing process":   func(t *Target) { t.Probes = t.Probes[1:] },
		"duplicate process": func(t *Target) { t.Probes = append(t.Probes, t.Probes[0]) },
		"late process":      func(t *Target) { t.Probes[0], t.Probes[1] = t.Probes[1], t.Probes[0] },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := progressConfig(t, 2)
			change(&cfg.Targets[1])
			if err := cfg.Validate(); err == nil {
				t.Fatal("unsafe configuration allowed")
			}
		})
	}
}

func TestIdentityRequiresCurrentAccountAndOneExactCommand(t *testing.T) {
	const definition = `<?xml version="1.0" encoding="UTF-16"?>
<Task xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
 <RegistrationInfo><Description>owned</Description></RegistrationInfo>
 <Principals><Principal><UserId>fixture</UserId><LogonType>InteractiveToken</LogonType></Principal></Principals>
 <Actions><Exec><Command>c:/AGENT/target.exe</Command><Arguments>private</Arguments></Exec></Actions>
</Task>`
	req := testRecoveryRequest()
	owns := func(user string) (bool, error) { return user == "fixture", nil }
	if err := verifyTaskDefinition(definition, req, owns); err != nil {
		t.Fatal(err)
	}
	for _, tc := range [][2]string{
		{"owned", "wrong"},
		{"target.exe", "other.exe"},
		{"fixture", "other-account"},
		{"<UserId>fixture</UserId>", "<GroupId>fixture</GroupId>"},
		{"InteractiveToken", "ServiceAccount"},
		{"</Actions>", "<ComHandler/></Actions>"},
		{"</Exec>", "</Exec><Exec><Command>other.exe</Command></Exec>"},
		{"</Principals>", "<Principal/></Principals>"},
	} {
		err := verifyTaskDefinition(strings.Replace(definition, tc[0], tc[1], 1), req, owns)
		if !errors.Is(err, errTaskIdentity) || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "other-account") {
			t.Fatalf("unexpected error %v", err)
		}
	}
	if err := verifyTaskDefinition(definition, req, func(string) (bool, error) { return false, io.ErrUnexpectedEOF }); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
}

func TestIdentityChecksSurviveTaskStop(t *testing.T) {
	for _, phase := range []string{"changed", "cancel-before-stop", "cancel-before-run"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			task := &fakeScheduledTask{description: "owned", states: []uint32{taskStateRunning, taskStateReady}}
			task.beforeVerify = func(stop bool) {
				if !stop && phase == "changed" {
					task.description = "changed"
				}
				if (stop && phase == "cancel-before-stop") || (!stop && phase == "cancel-before-run") {
					cancel()
				}
			}
			err := restartScheduledTask(ctx, testRecoveryRequest(), task)
			want := []string{"state", "verify", "stop", "state", "verify"}
			if phase == "cancel-before-stop" {
				want = want[:2]
			} else if err == nil || !strings.Contains(err.Error(), "restart unconfirmed") {
				t.Fatal(err)
			}
			cause := error(context.Canceled)
			if phase == "changed" {
				cause = errTaskIdentity
			}
			if !errors.Is(err, cause) || !reflect.DeepEqual(task.calls, want) {
				t.Fatalf("err=%v calls=%v", err, task.calls)
			}
		})
	}
}

func TestIdentityRejectsStalePIDAndWrongSession(t *testing.T) {
	req := testRecoveryRequest()
	good := ProcessInfo{PID: req.ObservedPID, SessionID: 1}
	for _, ps := range [][]ProcessInfo{nil, {good, good}, {{PID: 456, SessionID: 1}}, {{PID: req.ObservedPID, SessionID: 2}}} {
		if !errors.Is(verifyProcessBeforeMutation(req, true, 1, ps), errTaskIdentity) {
			t.Fatal(ps)
		}
	}
	if err := verifyProcessBeforeMutation(req, true, 1, []ProcessInfo{good}); err != nil {
		t.Fatal(err)
	}
	if err := verifyProcessBeforeMutation(req, false, 1, []ProcessInfo{good}); !errors.Is(err, errTaskIdentity) {
		t.Fatal(err)
	}
	if err := verifyProcessBeforeMutation(req, false, 0, nil); !errors.Is(err, errTaskIdentity) {
		t.Fatal(err)
	}
	req.RequireInteractiveSession = false
	if err := verifyProcessBeforeMutation(req, true, 0, []ProcessInfo{good}); err != nil {
		t.Fatal(err)
	}
}

func TestIdentityMismatchDoesNotRepeatRecovery(t *testing.T) {
	o := &fakeObserver{}
	r := &fakeRecoverer{err: errTaskIdentity}
	e, err := NewEngine(progressConfig(t, 1), o, r, &memoryStatusSink{}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err = e.Cycle(context.Background()); err != nil {
			t.Fatal(err)
		}
		if e.targets["event-stream"].status.State != StateRepairRequired {
			t.Fatal("missing rejection")
		}
	}
	if r.calls != 1 {
		t.Fatal(r.calls)
	}
	o.observation.Healthy = true
	if err = e.Cycle(context.Background()); err != nil || e.targets["event-stream"].status.State != StateHealthy {
		t.Fatal(err)
	}
}
