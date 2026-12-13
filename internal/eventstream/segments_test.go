package eventstream

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSegmentedJournalReplayAndRebuild(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	opts := Options{SegmentEvents: 2}
	open := func() *Store {
		t.Helper()
		s, err := OpenWithOptions(root, opts)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	req := testAppendRequest()
	req.Stream, req.SessionID, req.CorrelationID = actionStream, "act_history", "act_history"
	req.Source.InstanceID = req.SessionID
	var previous uint64
	req.ExpectedPreviousSequence = &previous
	for _, kind := range []string{"action.started", "action.progress", "action.completed"} {
		req.Type = kind
		event, err := s.Append(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		previous = event.Sequence
		if _, err = s.Append(ctx, testAppendRequest()); err != nil {
			t.Fatal(err)
		}
	}
	check := func() {
		t.Helper()
		all, err := s.ReadAfter(ctx, 0, 10)
		if err != nil || len(all) != 6 || all[5].Sequence != 6 {
			t.Fatalf("replay %d %v", len(all), err)
		}
		page, next, err := s.ReadStreamAfter(ctx, 0, actionStream, 2)
		if err != nil || len(page) != 2 || next != 3 || page[1].Sequence != 3 {
			t.Fatalf("first page %+v next=%d %v", page, next, err)
		}
		page, next, err = s.ReadStreamAfter(ctx, next, actionStream, 1)
		if err != nil || len(page) != 1 || page[0].Type != "action.completed" || next != 6 {
			t.Fatalf("terminal page %+v next=%d %v", page, next, err)
		}
		selected, err := s.ReadTimeRange(ctx, 0, req.ObservedAt, req.ObservedAt.Add(time.Minute), actionStream, 4)
		if err != nil || len(selected.Events) != 3 || !selected.Complete {
			t.Fatalf("range %+v: %v", selected, err)
		}
		result, err := s.LookupAction(ctx, req.SessionID)
		if err != nil || result == nil || result.Started.Sequence != 1 || result.Last.Sequence != 5 {
			t.Fatalf("lookup: %+v err %v", result, err)
		}
		pending, err := s.PendingActions(ctx, "")
		if err != nil || len(pending) != 0 {
			t.Fatalf("completed still pending %v %v", pending, err)
		}
		previous = 3
		if _, err = s.Append(ctx, req); !errors.Is(err, ErrCorrelationConflict) {
			t.Fatalf("accepted stale append: %v", err)
		}
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	check()
	s = open()
	if s.replayed != 0 {
		t.Fatalf("replayed checkpointed records: %d", s.replayed)
	}
	check()
	if err := os.Remove(filepath.Join(root, indexFile)); err != nil {
		t.Fatal(err)
	}
	s = open()
	if s.replayed != 6 {
		t.Fatalf("rebuilt %d, want 6", s.replayed)
	}
	check()
	if err := os.Remove(s.segmentName(3)); err != nil {
		t.Fatal(err)
	}
	if broken, err := Open(root); err == nil {
		broken.Close()
		t.Fatal("silently skipped missing segment")
	}
}

func TestCheckpointRecoversOnlyUnindexedTail(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	s, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	r := testAppendRequest()
	r.Stream = actionStream
	r.SessionID = "act_crash"
	r.CorrelationID = r.SessionID
	r.Type = "action.started"
	var prev uint64
	r.ExpectedPreviousSequence = &prev
	for n := 0; n < indexBatch+3; n++ {
		if n > 0 {
			r.Type = "action.progress"
		}
		evt, err := s.Append(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		prev = evt.Sequence
	}
	// Model termination after JSONL sync and before committing the next
	// derived index transaction. Do not run the normal Close checkpoint.
	if err := s.file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.index.close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.replayed != 3 {
		t.Fatalf("replayed=%d want=3", s.replayed)
	}
	ids, err := s.PendingActions(ctx, "")
	if err != nil || len(ids) != 1 || ids[0] != r.SessionID {
		t.Fatalf("pending %v %v", ids, err)
	}
	record, err := s.LookupAction(ctx, r.SessionID)
	if err != nil || record == nil || record.Last.Sequence != prev || record.Started.Sequence != 1 {
		t.Fatalf("restored: %+v err %v", record, err)
	}
	r.Type = "action.failed"
	if _, err = s.Append(ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Append(ctx, r); !errors.Is(err, ErrCorrelationConflict) {
		t.Fatalf("duplicate terminal: %v", err)
	}
}

func TestArchiveRejectsCorruptionAndConcurrentWriters(t *testing.T) {
	root := t.TempDir()
	s, err := OpenWithOptions(root, Options{SegmentEvents: 1})
	if err != nil {
		t.Fatal(err)
	}
	if other, err := Open(root); err == nil {
		other.Close()
		t.Fatal("second writer opened same journal")
	}
	for n := 0; n < 2; n++ {
		r := testAppendRequest()
		r.Payload = json.RawMessage(fmt.Sprintf(`{"n":%d}`, n))
		if _, err = s.Append(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	p := s.segmentName(1)
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-4] ^= 1
	if err = os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReadAfter(context.Background(), 0, 1); err == nil {
		t.Fatal("changed segment replay succeeded")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(p, time.Unix(0, 0), time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	if reopened, err := Open(root); err == nil {
		reopened.Close()
		t.Fatal("reopened corrupted archived file")
	}
}
