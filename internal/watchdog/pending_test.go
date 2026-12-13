package watchdog

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type interruptedTask struct {
	*fakeScheduledTask
	cancelAt string
	cancel   context.CancelFunc
}

func (t interruptedTask) State() (uint32, error) {
	state, err := t.fakeScheduledTask.State()
	if t.cancelAt == "state" {
		t.cancel()
	}
	return state, err
}

func (t interruptedTask) Stop() error {
	err := t.fakeScheduledTask.Stop()
	if t.cancelAt == "stop" {
		t.cancel()
	}
	return err
}

func TestCancellationAroundStop(t *testing.T) {
	for _, test := range []struct {
		at   string
		want []string
	}{
		{"before", nil},
		{"state", []string{"description", "state"}},
		{"stop", []string{"description", "state", "stop"}},
	} {
		t.Run(test.at, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			task := interruptedTask{&fakeScheduledTask{description: "owned", states: []uint32{taskStateRunning, 3}}, test.at, cancel}
			if test.at == "before" {
				cancel()
			}
			err := restartScheduledTask(ctx, RecoveryConfig{ScheduledTaskName: "fixture", ExpectedTaskDescription: "owned"}, task)
			if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(task.calls, test.want) {
				t.Fatalf("calls=%v err=%v", task.calls, err)
			}
			if test.at == "stop" && !strings.Contains(err.Error(), "restart unconfirmed") {
				t.Fatal(err)
			}
		})
	}
}

type blockedTask struct {
	release chan struct{}
	calls   atomic.Int32
	ready   atomic.Bool
	checked atomic.Int32
}

func (b *blockedTask) RestartScheduledTask(_ context.Context, _ RecoveryConfig) error {
	b.calls.Add(1)
	<-b.release
	b.ready.Store(true)
	return context.DeadlineExceeded
}

func (b *blockedTask) Observe(_ context.Context, target Target) (Observation, error) {
	if target.ID == "independent" {
		b.checked.Add(1)
		return Observation{Healthy: true}, nil
	}
	return Observation{Healthy: b.ready.Load()}, nil
}

type published chan Status

func (s published) Write(v Status) error {
	if v.Watchdog.State != StateObserving {
		s <- v
	}
	return nil
}

func TestRunIsolatesBlockedRecovery(t *testing.T) {
	for _, end := range []string{"late_return", "cancel"} {
		t.Run(end, func(t *testing.T) {
			cfg, err := ParseConfig([]byte(validConfigJSON()))
			if err != nil {
				t.Fatal(err)
			}
			cfg.CheckIntervalMS = 250
			cfg.Targets[0].Recovery.ActionTimeoutMS = 100
			cfg.Targets[0].Recovery.BackoffMS = 1
			for _, id := range []string{"dependent", "independent"} {
				target := cfg.Targets[0]
				target.ID = id
				target.Recovery.ScheduledTaskName = id
				target.Probes = append([]ProbeConfig(nil), target.Probes...)
				target.Probes[0].ExecutablePath = "C:\\Agent\\" + id + ".exe"
				if id == "dependent" {
					target.StartAfterHealthy = []string{"event-stream"}
				}
				cfg.Targets = append(cfg.Targets, target)
			}
			task := &blockedTask{release: make(chan struct{})}
			release := sync.OnceFunc(func() { close(task.release) })
			defer release()
			sink := make(published, 32)
			e, err := NewEngine(cfg, task, task, sink, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- e.Run(ctx) }()
			wait := func(want string) Status {
				t.Helper()
				for {
					select {
					case <-ctx.Done():
						t.Fatal("no matching complete cycle: " + want)
					case s := <-sink:
						if s.Targets[1].ID != "event-stream" {
							t.Fatal(s)
						}
						if s.Targets[1].State == want {
							return s
						}
					}
				}
			}
			wait(StateRecoveryFailed)
			blocked := wait(StateRecoveryFailed)
			if blocked.Targets[0].State != StateBlocked || blocked.Targets[2].State != StateHealthy || task.checked.Load() < 3 || task.calls.Load() != 1 {
				t.Fatalf("independent checks=%d calls=%d status=%+v", task.checked.Load(), task.calls.Load(), blocked)
			}
			if end == "late_return" {
				release()
				recovered := wait(StateHealthy)
				if recovered.Targets[0].State != StateHealthy || task.calls.Load() != 1 {
					t.Fatal(recovered)
				}
			}
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("Run blocked at shutdown")
			}
			if end == "cancel" {
				last := <-sink
				if last.Watchdog.State != StateStopped || last.Targets[1].State != StateRecoveryFailed {
					t.Fatal(last)
				}
			}
		})
	}
}
