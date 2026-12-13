package invocation

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/eventstream"
)

// Force real syncs and simulate one completed invocation per minute. The
// opt-in test uses producer timestamps 24 and 72 hours apart without sleeping.
var journalSoak = flag.Bool("journal-soak", false, "run the accelerated 72-hour durable journal test")

type countedJournal struct {
	testJournal
	lookups, pages int
}

func (j *countedJournal) LookupAction(ctx context.Context, id string) (*eventstream.ActionEvents, error) {
	j.lookups++
	return j.testJournal.LookupAction(ctx, id)
}
func (j *countedJournal) PendingActions(ctx context.Context, after string) ([]string, error) {
	j.pages++
	return j.testJournal.PendingActions(ctx, after)
}

func TestJournalRetention(t *testing.T) {
	checkpoints := []int{160}
	if *journalSoak {
		checkpoints = []int{24 * 60, 72 * 60}
	}
	root := t.TempDir()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	var m *Manager
	var store *eventstream.Store
	var j *countedJournal
	open := func() {
		t.Helper()
		var err error
		store, err = eventstream.Open(root)
		if err != nil {
			t.Fatal(err)
		}
		j = &countedJournal{testJournal: testJournal{store}}
		m, err = New(j, logger, func(string) bool { return false })
		if err != nil {
			t.Fatal(err)
		}
	}
	closeStore := func() {
		t.Helper()
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	}
	open()
	defer closeStore()
	var first Invocation
	count := 0
	epoch := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, target := range checkpoints {
		for ; count < target; count++ {
			now := epoch.Add(time.Duration(count) * time.Minute)
			m.now = func() time.Time { return now }
			value := fmt.Sprintf(`{"sample":%d,"data":"%s"}`, count, strings.Repeat("x", 1024))
			v, err := m.Start(testSpec(), func(context.Context, Reporter) (json.RawMessage, error) { return json.RawMessage(value), nil })
			if err != nil {
				t.Fatal(err)
			}
			if count == 0 {
				first = v
			}
			m.wg.Wait()
		}
		t.Logf("samples=%d active=%d cached=%d outputBytes=%d", count, len(m.runs), len(m.recent.byID), m.recent.bytes)
		if len(m.runs) != 0 || len(m.recent.byID) != maxRecent || m.recent.bytes > maxRecentBytes || m.recent.byID[first.InvocationID] != nil {
			t.Errorf("invalid active or retained run counts")
		}
		check := func() {
			t.Helper()
			v, err := m.Get(first.InvocationID)
			if err != nil || v.State != StateCompleted || v.Watch == nil || v.Watch.AfterCursor != first.Watch.AfterCursor || !strings.HasPrefix(string(v.Output), `{"sample":0,`) {
				t.Errorf("historical status missing or different: state=%q error=%v", v.State, err)
			}
		}
		check()
		closeStore()
		then := time.Now()
		open()
		t.Logf("samples=%d reopen=%s replayed=%d pendingPages=%d historyReads=%d", count, time.Since(then), store.ReplayedOnOpen(), j.pages, j.lookups)
		if store.ReplayedOnOpen() != 0 || j.lookups != 0 || j.pages != 1 {
			t.Errorf("unexpected work during indexed startup")
		}
		check()
		if j.lookups != 1 {
			t.Fatalf("expected one history lookup, got %d", j.lookups)
		}
	}
}

func TestRecentBytesAndUnconfirmedReceipts(t *testing.T) {
	m := &Manager{runs: map[string]*run{}}
	for n := 0; n < 12; n++ {
		id := fmt.Sprint(n)
		r := &run{identity: id, output: make(json.RawMessage, 1<<20)}
		m.runs[id] = r
		m.retire(r)
	}
	if len(m.runs) != 0 || len(m.recent.byID) != 8 || m.recent.bytes != maxRecentBytes || m.recent.byID["0"] != nil {
		t.Fatalf("cache entries=%d bytes=%d", len(m.recent.byID), m.recent.bytes)
	}
	m.retire(&run{identity: "uncertain", commitErr: io.ErrUnexpectedEOF})
	if m.recent.byID["uncertain"] != nil {
		t.Fatal("cached unconfirmed receipt")
	}
}

func TestRecoverySpansMultiplePagesAndExpiredCursors(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	open := func() *eventstream.Store {
		t.Helper()
		s, err := eventstream.OpenWithOptions(root, eventstream.Options{SegmentEvents: 45, ReplayWindow: 1})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	store := open()
	const count = eventstream.DefaultReplayLimit + 1
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("act_%04d", i)
		r := eventstream.AppendRequest{SessionID: id, CorrelationID: id, Stream: StreamName, Type: "action.started", ObservedAt: time.Now().UTC(),
			Source:     eventstream.Source{ModuleID: "game/test", InstanceID: id, Runtime: "fixture-v1"},
			Foreground: eventstream.Foreground{ExecutableName: "Game.exe", Revision: 1},
			Payload:    json.RawMessage(`{"state":"RUNNING","ruleId":"GAME.exe","ruleVersion":{"generation":"release"},"lifecycle":"linear","interruptible":true}`)}
		if _, err := store.Append(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	for restart := 0; restart < 2; restart++ {
		store = open()
		j := &countedJournal{testJournal: testJournal{store}}
		m, err := New(j, slog.New(slog.NewTextHandler(io.Discard, nil)), func(string) bool { return false })
		if err != nil {
			t.Fatal(err)
		}
		if restart == 0 && (j.pages != 2 || j.lookups != count) {
			t.Fatalf("pages=%d lookups=%d", j.pages, j.lookups)
		}
		if restart == 1 && (j.pages != 1 || j.lookups != 0) {
			t.Fatal("reprocessed terminal history")
		}
		if last, err := store.LastSequence(); err != nil || last != 2*count {
			t.Fatalf("terminal count %d %v", last, err)
		}
		for _, id := range []string{"act_0000", fmt.Sprintf("act_%04d", count-1)} {
			v, err := m.Stop(id)
			if err != nil || v.State != StateFailed || v.ErrorCode != "ABORTED_BY_AGENT_RESTART" || v.RuleID != "GAME.exe" || v.RuleVersion == nil || v.RuleVersion.Generation != "release" || v.Stop != nil {
				t.Fatalf("history=%+v, %v", v, err)
			}
		}
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
