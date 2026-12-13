package eventstream

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAppendReplayAndReopen(t *testing.T) {
	root := t.TempDir()
	store, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	store.now = func() time.Time { return time.Date(2026, 8, 6, 1, 2, 3, 0, time.UTC) }
	store.random = strings.NewReader("0123456789abcdef")

	first, err := store.Append(context.Background(), testAppendRequest())
	if err != nil {
		t.Fatal(err)
	}
	if first.Sequence != 1 || first.EventID != "evt_30313233343536373839616263646566" {
		t.Fatalf("unexpected first event: %#v", first)
	}
	secondRequest := testAppendRequest()
	secondRequest.Type = "screenparser.change"
	store.random = strings.NewReader("fedcba9876543210")
	second, err := store.Append(context.Background(), secondRequest)
	if err != nil {
		t.Fatal(err)
	}
	if second.Sequence != 2 {
		t.Fatalf("second sequence = %d", second.Sequence)
	}

	events, err := store.ReadAfter(context.Background(), 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Type != "screenparser.change" {
		t.Fatalf("unexpected replay: %#v", events)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	last, err := reopened.LastSequence()
	if err != nil {
		t.Fatal(err)
	}
	if last != 2 {
		t.Fatalf("last sequence = %d", last)
	}
	var next int64
	for seq := uint64(1); seq <= 2; seq++ {
		point, err := reopened.index.point(seq)
		if err != nil || point.offset != next || point.length == 0 {
			t.Fatalf("sequence %d offset %d, expected %d: %v", seq, point.offset, next, err)
		}
		next += int64(point.length)
	}
}

func TestReadAfterUsesIndexedRecordOffset(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for index := 0; index < 3; index++ {
		store.random = strings.NewReader("0123456789abcdef")
		request := testAppendRequest()
		request.Type = []string{"test.first", "test.second", "test.third"}[index]
		if _, err := store.Append(context.Background(), request); err != nil {
			t.Fatal(err)
		}
	}
	var next int64
	for seq := uint64(1); seq <= 3; seq++ {
		point, err := store.index.point(seq)
		if err != nil || point.offset != next || point.length == 0 {
			t.Fatalf("sequence %d offset %d, expected %d: %v", seq, point.offset, next, err)
		}
		next += int64(point.length)
	}
	events, err := store.ReadAfter(context.Background(), 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Sequence != 2 || events[0].Type != "test.second" {
		t.Fatalf("events = %+v", events)
	}
}

func TestReadStreamAfterFiltersEventsAndAdvancesAcrossUnmatchedRecords(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for index, stream := range []string{"screen/ui", "action.runs", "screen/ui", "action.runs", "screen/ui"} {
		store.random = strings.NewReader("0123456789abcdef")
		request := testAppendRequest()
		request.Stream = stream
		request.Type = "test.event"
		request.Payload = json.RawMessage(`{"index":` + string(rune('0'+index)) + `}`)
		if _, err := store.Append(context.Background(), request); err != nil {
			t.Fatal(err)
		}
	}
	first, next, err := store.ReadStreamAfter(context.Background(), 0, "action.runs", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || first[0].Sequence != 2 || next != 2 {
		t.Fatalf("first=%+v next=%d", first, next)
	}
	second, next, err := store.ReadStreamAfter(context.Background(), next, "action.runs", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 1 || second[0].Sequence != 4 || next != 5 {
		t.Fatalf("second=%+v next=%d", second, next)
	}
}

func TestAppendRejectsInvalidPayloadWithoutWriting(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	request := testAppendRequest()
	request.Payload = json.RawMessage(`{"duplicate":1,"duplicate":2}`)
	if _, err := store.Append(context.Background(), request); err == nil {
		t.Fatal("expected duplicate payload key to fail")
	}
	last, err := store.LastSequence()
	if err != nil {
		t.Fatal(err)
	}
	if last != 0 {
		t.Fatalf("last sequence = %d", last)
	}
}

func TestReadRejectsCursorAhead(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	_, err = store.ReadAfter(context.Background(), 1, 10)
	if !errors.Is(err, ErrCursorAhead) {
		t.Fatalf("error = %v", err)
	}
}

func TestReadTimeRangeFiltersByObservedAtAndStreamWithCursorPagination(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	base := time.Date(2026, 8, 11, 1, 0, 0, 0, time.UTC)
	for index := 0; index < 5; index++ {
		store.random = strings.NewReader("0123456789abcdef")
		request := testAppendRequest()
		request.ObservedAt = base.Add(time.Duration(index) * time.Second)
		if index == 2 {
			request.Stream = "actions"
		}
		if _, err := store.Append(context.Background(), request); err != nil {
			t.Fatal(err)
		}
	}
	first, err := store.ReadTimeRange(context.Background(), 0, base.Add(time.Second), base.Add(5*time.Second), "screen/ui", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Events) != 2 || first.Events[0].Sequence != 2 || first.Events[1].Sequence != 4 || first.Complete || first.NextCursor != 4 {
		t.Fatalf("first range = %+v", first)
	}
	second, err := store.ReadTimeRange(context.Background(), first.NextCursor, base.Add(time.Second), base.Add(5*time.Second), "screen/ui", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Events) != 1 || second.Events[0].Sequence != 5 || !second.Complete || second.NextCursor != 5 {
		t.Fatalf("second range = %+v", second)
	}
}

func TestWaitAfterUnblocksOnCommittedEvent(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	result := make(chan []Event, 1)
	errorsChannel := make(chan error, 1)
	go func() {
		events, err := store.WaitAfter(context.Background(), 0, 10)
		if err != nil {
			errorsChannel <- err
			return
		}
		result <- events
	}()
	if _, err := store.Append(context.Background(), testAppendRequest()); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errorsChannel:
		t.Fatal(err)
	case events := <-result:
		if len(events) != 1 || events[0].Sequence != 1 {
			t.Fatalf("events = %+v", events)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("WaitAfter did not unblock")
	}
}

func TestWriteFailurePoisonsStoreAndWakesWaiter(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close() // the injected file failure leaves the index open
	waitError := make(chan error, 1)
	go func() {
		_, err := store.WaitAfter(context.Background(), 0, 10)
		waitError <- err
	}()
	if err := store.file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(context.Background(), testAppendRequest()); err == nil {
		t.Fatal("expected append to closed journal file to fail")
	}
	select {
	case err := <-waitError:
		if err == nil || !strings.Contains(err.Error(), "unavailable after a write failure") {
			t.Fatalf("wait error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not wake after journal write failure")
	}
	if _, err := store.LastSequence(); err == nil || !strings.Contains(err.Error(), "unavailable after a write failure") {
		t.Fatalf("last sequence error = %v", err)
	}
}

func TestValidateAppendRequestRejectsEventThatCannotFitJournal(t *testing.T) {
	request := testAppendRequest()
	payload, err := json.Marshal(map[string]string{"output": strings.Repeat("x", MaxEventBytes)})
	if err != nil {
		t.Fatal(err)
	}
	request.Payload = payload
	err = ValidateAppendRequest(request)
	if !errors.Is(err, ErrEventTooLarge) {
		t.Fatalf("error = %v, want ErrEventTooLarge", err)
	}
}

func TestOpenRejectsUnterminatedRecord(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, JournalFilename), []byte(`{"schemaVersion":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Open(root)
	if err == nil || !strings.Contains(err.Error(), "not newline terminated") {
		t.Fatalf("error = %v", err)
	}
}

func TestOpenRejectsSequenceGap(t *testing.T) {
	root := t.TempDir()
	store, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	store.random = strings.NewReader("0123456789abcdef")
	event, err := store.Append(context.Background(), testAppendRequest())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	event.Sequence = 3
	encoded, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(filepath.Join(root, JournalFilename), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(append(encoded, '\n')); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = Open(root)
	if err == nil || !strings.Contains(err.Error(), "expected 2") {
		t.Fatalf("error = %v", err)
	}
}

func testAppendRequest() AppendRequest {
	return AppendRequest{
		SessionID:  "session_20260806",
		Stream:     "screen/ui",
		Type:       "screenparser.snapshot",
		ObservedAt: time.Date(2026, 8, 6, 1, 2, 2, 0, time.UTC),
		Source: Source{
			ModuleID:   "screen/ui",
			InstanceID: "module_1",
			Runtime:    "screenparser-v2",
		},
		Foreground: Foreground{
			ExecutableName: "EliteDangerous64.exe",
			Revision:       1,
		},
		Payload: json.RawMessage(`{"elements":[]}`),
	}
}

func TestAppendAcceptsExplicitlyUnavailableForeground(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	request := testAppendRequest()
	available := false
	request.Foreground = Foreground{Available: &available}
	event, err := store.Append(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if event.Foreground.Available == nil || *event.Foreground.Available || event.Foreground.ExecutableName != "" || event.Foreground.Revision != 0 {
		t.Fatalf("foreground = %+v", event.Foreground)
	}
}

func TestConditionalAppendRejectsLateWriterAcrossReopen(t *testing.T) {
	root := t.TempDir()
	store, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	req := testAppendRequest()
	seq := uint64(0)
	req.ExpectedPreviousSequence = &seq
	if _, err := store.Append(context.Background(), req); err == nil {
		t.Fatal("missing correlation accepted")
	}
	req.CorrelationID = "run_1"
	start, err := store.Append(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	seq = start.Sequence
	req.Type = "fixture.done"
	if _, err := store.Append(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	req.Type = "fixture.aborted"
	if _, err := store.Append(context.Background(), req); !errors.Is(err, ErrCorrelationConflict) {
		t.Fatalf("stale append: %v", err)
	}
	seq = 0
	req.Stream = "other"
	ev, err := store.Append(context.Background(), req)
	if err != nil || ev.Sequence != 3 {
		t.Fatalf("independent stream: %+v %v", ev, err)
	}
}
