package actionrun

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/actionsequence"
	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
)

type interruptedJournal struct {
	storeJournal
	beforeWrite bool
	offline     bool
	attempts    int
}

func (j *interruptedJournal) Append(ctx context.Context, req eventstream.AppendRequest) (eventstream.Event, error) {
	if req.Type == "action.started" {
		return j.storeJournal.Append(ctx, req)
	}
	j.attempts++
	if j.attempts == 1 {
		if !j.beforeWrite {
			if _, err := j.storeJournal.Append(ctx, req); err != nil {
				return eventstream.Event{}, err
			}
		}
		return eventstream.Event{}, io.ErrUnexpectedEOF
	}
	return j.storeJournal.Append(ctx, req)
}

func (j *interruptedJournal) ReplayStream(ctx context.Context, after uint64, limit int, stream string) ([]eventstream.Event, uint64, uint64, error) {
	if j.offline {
		return nil, 0, 0, io.ErrUnexpectedEOF
	}
	return j.storeJournal.ReplayStream(ctx, after, limit, stream)
}

func TestTerminalCommitAgreement(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		beforeWrite, offline bool
		runErr               error
		wantState, wantEvent string
		attempts             int
	}{
		{"lost-reply", false, false, nil, StateCompleted, "action.completed", 1},
		{"lost-failure-reply", false, false, errors.New("fixture failed"), StateFailed, "action.failed", 1},
		{"temporarily-unreadable", false, true, nil, StateCompleted, "action.completed", 1},
		{"lost-before-write", true, false, nil, StateCompleted, "action.completed", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executor := &fakeExecutor{output: []byte(`{"ok":true}`), err: tc.runErr}
			j := &interruptedJournal{beforeWrite: tc.beforeWrite}
			m, store := newTestManagerWithJournal(t, executor, &fakeAutomationExecutor{}, func(store *eventstream.Store) Journal {
				j.storeJournal = storeJournal{store}
				return j
			})
			j.offline = tc.offline
			inv, err := m.Invoke(context.Background(), scriptlaunch.Invocation{Capability: "game/linear", Inputs: map[string]any{}})
			if err != nil {
				t.Fatal(err)
			}
			deadline := time.Now().Add(2 * time.Second)
			for {
				current, getErr := m.Get(inv.InvocationID)
				if getErr != nil || current.State != StateRunning {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("invocation did not settle")
				}
				time.Sleep(time.Millisecond)
			}
			if tc.offline {
				for _, op := range []func(string) (Invocation, error){m.Get, m.Stop} {
					if _, err := op(inv.InvocationID); !errors.Is(err, ErrTerminalUnconfirmed) {
						t.Fatalf("unconfirmed commit: %v", err)
					}
				}
				j.offline = false
			}
			status, err := m.Get(inv.InvocationID)
			if err != nil || status.State != tc.wantState || j.attempts != tc.attempts || len(executor.callSnapshot()) != 1 {
				t.Fatalf("status=%+v attempts=%d calls=%v err=%v", status, j.attempts, executor.callSnapshot(), err)
			}
			if tc.runErr == nil && string(status.Output) != `{"ok":true}` {
				t.Fatalf("output=%s", status.Output)
			}
			if tc.runErr != nil && (status.Error != tc.runErr.Error() || len(status.Output) != 0) {
				t.Fatalf("failure=%+v", status)
			}
			events, err := store.ReadAfter(context.Background(), 0, 10)
			if err != nil || strings.Join(eventTypes(events), ",") != "action.started,"+tc.wantEvent {
				t.Fatalf("events=%v err=%v", eventTypes(events), err)
			}
		})
	}
}

type gatedStartJournal struct {
	storeJournal
	entered, release chan struct{}
}

func (j gatedStartJournal) Append(ctx context.Context, req eventstream.AppendRequest) (eventstream.Event, error) {
	if req.Type == "action.started" {
		close(j.entered)
		select {
		case <-j.release:
		case <-ctx.Done():
			return eventstream.Event{}, ctx.Err()
		}
	}
	return j.storeJournal.Append(ctx, req)
}

func TestJournalOwnershipCoversStartingSequenceAndShutdown(t *testing.T) {
	j := gatedStartJournal{entered: make(chan struct{}), release: make(chan struct{})}
	m, store := newTestManagerWithJournal(t, &fakeExecutor{}, &fakeAutomationExecutor{}, func(store *eventstream.Store) Journal {
		j.storeJournal = storeJournal{store}
		return j
	})
	started := make(chan error, 1)
	go func() {
		_, err := m.InvokeSequence(context.Background(), actionsequence.Request{RuleID: "Game.exe", Steps: []actionsequence.Step{{Action: "game/finite", Inputs: map[string]any{}}}})
		started <- err
	}()
	select {
	case <-j.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("no start")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- m.Close() }()
	cancelled := m.lifecycle.Closing()
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown did not cancel pending start")
	}
	other, err := NewManager(m.rules, m.executor, m.automation, m.execution, storeJournal{store}, m.foreground, m.logger)
	if other != nil {
		other.Close()
	}
	if !errors.Is(err, ErrJournalOwned) {
		t.Errorf("second owner: %v", err)
	}
	select {
	case <-stopped:
		t.Fatal("Close returned before start settled")
	default:
	}
	close(j.release)
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	events, err := store.ReadAfter(context.Background(), 0, 10)
	if err != nil || len(events) < 2 || events[len(events)-1].Type != "action.cancelled" {
		t.Fatalf("events=%v err=%v", eventTypes(events), err)
	}
}
