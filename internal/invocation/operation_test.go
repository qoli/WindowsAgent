package invocation

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/rules"
)

type testJournal struct{ *eventstream.Store }

func (j testJournal) JournalID() string { return j.Root() }
func (j testJournal) ReplayStream(ctx context.Context, after uint64, limit int, stream string) ([]eventstream.Event, uint64, uint64, error) {
	events, next, err := j.ReadStreamAfter(ctx, after, stream, limit)
	if err != nil {
		return nil, 0, 0, err
	}
	last, err := j.LastSequence()
	return events, next, last, err
}
func (j testJournal) Stream(ctx context.Context, after uint64, visit func(eventstream.Event) error) error {
	for {
		events, err := j.WaitAfter(ctx, after, 64)
		if err != nil {
			return err
		}
		for _, e := range events {
			if err := visit(e); err != nil {
				return err
			}
			after = e.Sequence
		}
	}
}
func newTestRuntime(t *testing.T) (*Manager, *eventstream.Store) {
	t.Helper()
	store, err := eventstream.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	m, err := New(testJournal{store}, slog.New(slog.NewTextHandler(io.Discard, nil)), func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	return m, store
}
func testSpec() Spec {
	return Spec{Action: rules.Action{ID: "test/work", Runtime: "fixture-v1", RuleID: "Fixture.exe", Execution: rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: rules.LifecycleLinear, Interruptible: true}}, Foreground: foreground.Info{ExecutableName: "Fixture.exe"}}
}

func TestOperationOwnsNoLifecycleState(t *testing.T) {
	m, store := newTestRuntime(t)
	spec := testSpec()
	spec.Metadata = map[string]any{"actionId": "wrong"}
	var reporter Reporter
	v, err := m.Start(spec, func(ctx context.Context, r Reporter) (json.RawMessage, error) {
		reporter = r
		if _, err := r.Emit(ctx, "action.completed", json.RawMessage(`{}`)); err == nil {
			return nil, errors.New("accepted a forged terminal")
		}
		if _, err := r.Emit(ctx, "action.progress", json.RawMessage(`{"id":9007199254740993}`)); err != nil {
			return nil, err
		}
		return json.RawMessage(`{"ok":true}`), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	m.wg.Wait()
	if reporter.ID() != v.InvocationID || spec.Metadata["actionId"] != "wrong" {
		t.Fatal("caller state was modified")
	}
	if _, err := reporter.Emit(context.Background(), "action.late", json.RawMessage(`{}`)); err == nil {
		t.Fatal("late progress after terminal")
	}
	events, err := store.ReadAfter(context.Background(), 0, 5)
	if err != nil || len(events) != 3 || events[2].Type != "action.completed" || string(events[1].Payload) != `{"id":9007199254740993}` {
		t.Fatalf("events=%+v, err=%v", events, err)
	}
}

func TestExclusiveOperationReleasesAfterPanicAndStartFailure(t *testing.T) {
	m, _ := newTestRuntime(t)
	spec := testSpec()
	spec.Exclusive = true
	spec.Metadata = map[string]any{"invalid": make(chan int)}
	op := func(context.Context, Reporter) (json.RawMessage, error) { panic("boom") }
	if _, err := m.Start(spec, op); err == nil {
		t.Fatal("accepted invalid start payload")
	}
	spec.Metadata = nil
	spec.PanicCode = "PANIC"
	spec.PanicStage = "running"
	for i := 0; i < 2; i++ {
		v, err := m.Start(spec, op)
		if err != nil {
			t.Fatal(err)
		}
		m.wg.Wait()
		got, err := m.Get(v.InvocationID)
		if err != nil || got.State != StateFailed || got.ErrorCode != "PANIC" || got.ErrorStage != "running" {
			t.Fatalf("%+v %v", got, err)
		}
	}
}
