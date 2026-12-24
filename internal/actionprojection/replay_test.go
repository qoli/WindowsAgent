package actionprojection

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/actionosd"
	"github.com/qoli/WindowsAgent/internal/actionrun"
	"github.com/qoli/WindowsAgent/internal/actionsequence"
	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/eventweb"
)

type history struct {
	events      []eventstream.Event
	tail        uint64
	pending     []string
	parent      *eventstream.ActionEvents
	prefixError error
	prefixCalls int
	whenPending func()
	onSubscribe func(uint64, func(eventstream.Event) error)
}

func (h *history) Health(context.Context) error                 { return nil }
func (h *history) LastSequence(context.Context) (uint64, error) { return h.tail, nil }
func (h *history) Replay(_ context.Context, after uint64, limit int) ([]eventstream.Event, uint64, uint64, error) {
	end := uint64(len(h.events))
	next := min(after+uint64(limit), end)
	return h.events[after:next], next, end, nil
}
func (h *history) ReplayStream(_ context.Context, after uint64, limit int, stream string) ([]eventstream.Event, uint64, uint64, error) {
	h.prefixCalls++
	end := uint64(len(h.events))
	var page []eventstream.Event
	for _, e := range h.events[after:] {
		if e.Stream == stream {
			page = append(page, e)
			if len(page) == limit {
				return page, e.Sequence, end, h.prefixError
			}
		}
	}
	return page, end, end, h.prefixError
}
func (h *history) PendingActions(context.Context, string) ([]string, error) {
	if h.whenPending != nil {
		h.whenPending()
		h.whenPending = nil
	}
	return h.pending, nil
}
func (h *history) LookupAction(_ context.Context, id string) (*eventstream.ActionEvents, error) {
	if id != "parent" {
		return nil, errors.New("unexpected lookup")
	}
	return h.parent, nil
}
func (h *history) Subscribe(_ context.Context, cursor uint64, connected func(), apply func(eventstream.Event) error) error {
	connected()
	h.onSubscribe(cursor, apply)
	return nil
}

func (h *history) add(kind, data string) {
	h.tail++
	h.events = append(h.events, eventstream.Event{Sequence: h.tail, Type: kind, Stream: actionrun.StreamName,
		CorrelationID: "parent", Source: eventstream.Source{ModuleID: actionsequence.ActionID}, Payload: json.RawMessage(data)})
}
func (h *history) quiet(n int) {
	for i := 0; i < n; i++ {
		h.tail++
		h.events = append(h.events, eventstream.Event{Sequence: h.tail, Stream: "other"})
	}
}

const child = `{"step":1,"actionId":"fixture/a","childExecutionId":"act_child","type":"action.activity","payload":{"message":"Working","level":"info"}}`

func sequenceHistory(n int, completed bool) *history {
	h := new(history)
	h.add("action.started", `{"state":"RUNNING","actionId":"system/ephemeral-action-sequence","lifecycle":"linear","interruptible":true}`)
	h.add(actionsequence.EventStarted, `{"stepCount":1}`)
	h.add(actionsequence.EventStepStarted, `{"step":1,"totalSteps":1,"actionId":"fixture/a","childExecutionId":"act_child","completion":"stream"}`)
	for i := 0; i < n; i++ {
		h.add(actionsequence.EventChildEvent, child)
	}
	if completed {
		h.add(actionsequence.EventChildOutput, `{"step":1,"actionId":"fixture/a","childExecutionId":"act_child","output":{}}`)
		h.add(actionsequence.EventStepCompleted, `{"step":1,"totalSteps":1,"actionId":"fixture/a","childExecutionId":"act_child"}`)
		h.add("action.completed", `{"state":"COMPLETED"}`)
	} else {
		h.pending = []string{"parent"}
	}
	h.parent = &eventstream.ActionEvents{Started: h.events[0], Last: h.events[h.tail-1]}
	return h
}

func newProjection(h *history, apply func(eventstream.Event) error) *Consumer {
	return New(h, apply, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), "fixture")
}

func TestReconstructAllSequenceCuts(t *testing.T) {
	for cut := 0; cut <= 7; cut++ {
		h := sequenceHistory(1, true)
		h.quiet(eventstream.DefaultReplayLimit + cut - len(h.events))
		for name, apply := range map[string]func(eventstream.Event) error{"osd": new(actionosd.Model).Apply, "web": new(eventweb.Projection).Apply} {
			var seen uint64
			c := newProjection(h, func(e eventstream.Event) error {
				if e.Sequence <= seen {
					t.Fatalf("duplicate %d after %d", e.Sequence, seen)
				}
				seen = e.Sequence
				return apply(e)
			})
			if err := c.Reconstruct(context.Background(), 0); err != nil || c.Rejected() || c.State().Cursor != h.tail {
				t.Fatalf("cut %d %s: %v %+v", cut, name, err, c.State())
			}
		}
	}
}

func TestReconstructPagedPrefixOnlyForRequiredParent(t *testing.T) {
	h := sequenceHistory(700, true)
	// This incompatible unrelated record is outside the normal window.
	h.events[12] = eventstream.Event{Sequence: 13, Stream: actionrun.StreamName, Type: "action.started", CorrelationID: "other", Source: eventstream.Source{ModuleID: "other"}, Payload: json.RawMessage(`{}`)}
	model := new(actionosd.Model)
	c := newProjection(h, model.Apply)
	if err := c.Reconstruct(context.Background(), 0); err != nil || c.Rejected() || h.prefixCalls != 2 || c.State().Cursor != h.tail {
		t.Fatalf("err=%v calls=%d %+v", err, h.prefixCalls, c.State())
	}
	if s := model.Snapshot(time.Now()); s.Status != actionosd.StatusDone || s.ActionID != "fixture/a" || len(s.Activities) != 2 {
		t.Fatal(s)
	}
}

func TestReconstructQuietPendingSequenceAndSubscribeFromSnapshot(t *testing.T) {
	h := sequenceHistory(0, false)
	h.quiet(300)
	snapshot := h.tail
	h.add(actionsequence.EventChildEvent, child)
	h.tail = snapshot // live event is already available during Replay
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := newProjection(h, new(actionosd.Model).Apply)
	if err := c.Reconstruct(ctx, 0); err != nil || c.Rejected() || c.State().Cursor != snapshot {
		t.Fatalf("%v %+v", err, c.State())
	}
	h.onSubscribe = func(after uint64, apply func(eventstream.Event) error) {
		defer cancel()
		if after != snapshot {
			t.Fatalf("subscribe after %d", after)
		}
		if err := apply(h.events[snapshot]); err != nil {
			t.Fatal(err)
		}
	}
	var notified int
	c.Follow(ctx, time.Millisecond, func(e eventstream.Event) { notified++ })
	if c.Rejected() || c.State().Cursor != snapshot+1 || notified != 1 {
		t.Fatalf("%+v notified %d", c.State(), notified)
	}
}

func TestTerminalDuringPendingEnumeration(t *testing.T) {
	h := sequenceHistory(0, false)
	h.quiet(300)
	h.whenPending = func() {
		h.add(actionsequence.EventChildEvent, child)
		h.add("action.completed", `{}`)
		h.parent.Last = h.events[h.tail-1]
		h.pending = nil
	}
	c := newProjection(h, new(eventweb.Projection).Apply)
	if err := c.Reconstruct(context.Background(), 0); err != nil || c.Rejected() || c.State().Cursor != h.tail || h.prefixCalls != 1 {
		t.Fatalf("%v %+v", err, c.State())
	}
}

func TestSequenceHistoryFailuresRemainVisible(t *testing.T) {
	for _, test := range []struct {
		name    string
		minimum uint64
		change  func(*history)
		failed  uint64
		wantErr bool
	}{
		{"minimum", 1, func(*history) {}, 51, false},
		{"missing", 0, func(h *history) { h.parent = nil }, 51, false},
		{"wrong index", 0, func(h *history) { h.parent.Started.CorrelationID = "other" }, 0, true},
		{"expired", 0, func(h *history) { h.prefixError = eventstream.ErrCursorExpired }, 0, true},
		{"bad prefix", 0, func(h *history) { h.events[11].Payload = json.RawMessage(`{}`) }, 12, false},
		{"bad tail", 0, func(h *history) { h.events[50].Payload = json.RawMessage(`{}`) }, 51, false},
		{"gap", 0, func(h *history) { h.events[51].Sequence++ }, 0, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := sequenceHistory(300, true)
			test.change(h)
			c := newProjection(h, new(actionosd.Model).Apply)
			err := c.Reconstruct(context.Background(), test.minimum)
			s := c.State()
			if (err != nil) != test.wantErr || s.FailedSequence != test.failed || (test.failed > 0 && (s.Status != "blocked" || s.Cursor != test.failed-1)) {
				t.Fatalf("%v %+v", err, s)
			}
			if test.minimum > 0 && h.prefixCalls != 0 {
				t.Fatal("crossed migration boundary")
			}
		})
	}
}
