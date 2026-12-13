//go:build windows

package runtimeacceptance

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/eventstream"
)

// No desktop is needed for this test. Terminate the writer with an
// uncheckpointed tail and check both sides of a real segment boundary.
func TestNativeEventServiceRestart(t *testing.T) {
	f := newFixture(t)
	writer := f.startEvents(t, "256", "0")
	res, err := f.http.Get("http://" + f.events + "/v1/events/actions?pendingAfter=")
	requireOK(t, err)
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("index without token returned %d", res.StatusCode)
	}
	const id = "act_fixture"
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var previous uint64
	r := eventstream.AppendRequest{ExpectedPreviousSequence: &previous, SessionID: id, Stream: "action.runs", Type: "action.started",
		Source:     eventstream.Source{ModuleID: "fixture/stream", InstanceID: id, Runtime: "fixture-v1"},
		Foreground: eventstream.Foreground{ExecutableName: "Fixture.exe", Revision: 1}, CorrelationID: id,
		Payload: json.RawMessage(`{"state":"RUNNING","lifecycle":"linear","interruptible":true}`)}
	for n := 1; n <= 259; n++ {
		r.ObservedAt = time.Now().UTC()
		event, err := f.client.Append(ctx, r)
		requireOK(t, err)
		if event.Sequence != uint64(n) {
			t.Fatalf("unexpected cursor %d for record %d", event.Sequence, n)
		}
		r.Type = "action.progress"
		r.Payload = json.RawMessage(`{}`)
		r.CausationID = event.EventID
		previous = event.Sequence
	}
	writer.stop(t)
	writer = f.startEvents(t, "256", "0")
	page, next, last, err := f.client.ReplayStream(ctx, 254, 8, r.Stream)
	requireOK(t, err)
	if len(page) != 5 || next != 259 || last != next || page[0].Sequence != 255 || page[4].EventID != r.CausationID {
		t.Fatal("cross-segment replay differs after forced exit")
	}
	ids, err := f.client.PendingActions(ctx, "")
	requireOK(t, err)
	if len(ids) != 1 || ids[0] != id {
		t.Fatalf("pending after restart: %v", ids)
	}
	r.Type = "action.completed"
	r.Payload = json.RawMessage(`{"state":"COMPLETED","output":{"ok":true}}`)
	term, err := f.client.Append(ctx, r)
	requireOK(t, err)
	writer.stop(t)
	f.startEvents(t, "256", "1")
	if _, err := f.client.Append(ctx, r); err == nil || !strings.Contains(err.Error(), "event_correlation_conflict") {
		t.Fatalf("stale writer result: %v", err)
	}
	if _, _, _, err := f.client.Replay(ctx, 0, 1); !errors.Is(err, eventstream.ErrCursorExpired) {
		t.Fatalf("expired cursor result: %v", err)
	}
	events, err := f.client.LookupAction(ctx, id)
	requireOK(t, err)
	if events == nil || events.Started.Sequence != 1 || events.Last.EventID != term.EventID || events.Last.Sequence != 260 {
		t.Fatal("lost indexed history")
	}
	ids, err = f.client.PendingActions(ctx, "")
	requireOK(t, err)
	if len(ids) != 0 {
		t.Fatal("terminal action still pending")
	}
	t.Log("260 events, 2 forced restarts, pending index, stale writer, cursor expiration and terminal receipt verified")
}
