package scriptrunner

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

type sessionJournalBroker struct {
	entries  []any
	items    []any
	calls    []fixtureObserverCall
	failRead bool
}

func (b *sessionJournalBroker) Call(_ context.Context, namespace, operation string, args map[string]any) (any, error) {
	b.calls = append(b.calls, fixtureObserverCall{namespace: namespace, operation: operation, arguments: args})
	if namespace != "file" {
		return nil, errors.New("unexpected namespace")
	}
	if operation == "list" {
		return map[string]any{"entries": b.entries}, nil
	}
	if operation != "readJsonLines" || b.failRead {
		return nil, errors.New("SESSION_FILE_READ_FAILED")
	}
	return map[string]any{"items": b.items, "observedAt": "2026-01-01T00:00:05Z", "modifiedAt": "2026-01-01T00:00:04Z", "sizeBytes": int64(128), "offset": int64(0)}, nil
}

func (*sessionJournalBroker) BlobPath(context.Context, map[string]any) (string, error) {
	return "", errors.New("unexpected blob")
}

func (*sessionJournalBroker) RecordNative(context.Context, NativeRecord) error {
	return errors.New("unexpected native record")
}

func runSessionJournal(t *testing.T, b *sessionJournalBroker) (string, error) {
	t.Helper()
	id := "elite-dangerous/filesystem/journal-session-tail"
	pkg, err := scriptpackage.Load(eliteFilesystemPackageRoot(t, id), id)
	if err != nil {
		t.Fatal(err)
	}
	runner, err := New(b)
	if err != nil {
		t.Fatal(err)
	}
	output, err := runner.Run(context.Background(), pkg, map[string]any{})
	return string(output), err
}

func sessionJournalEntries() []any {
	return []any{
		map[string]any{"relative": "Journal.older.log", "kind": "file", "modifiedAt": "2026-01-01T00:00:01Z"},
		map[string]any{"relative": "Journal.fixture.log", "kind": "file", "modifiedAt": "2026-01-01T00:00:04Z"},
		map[string]any{"relative": "Market.json", "kind": "file", "modifiedAt": "2026-01-01T00:00:05Z"},
	}
}

func TestEliteSessionJournalBindsLatestJournalAndMinimizesFields(t *testing.T) {
	b := &sessionJournalBroker{entries: sessionJournalEntries(), items: []any{
		map[string]any{"event": "LoadGame", "timestamp": "2026-01-01T00:00:01Z", "GameMode": "Open", "Commander": "must-not-escape"},
		map[string]any{"event": "MarketBuy", "timestamp": "2026-01-01T00:00:02Z", "Secret": "must-not-escape"},
		map[string]any{"event": "Shutdown", "timestamp": "2026-01-01T00:00:02Z"},
		map[string]any{"event": "LoadGame", "timestamp": "2026-01-01T00:00:03Z", "GameMode": "Solo", "Group": "must-not-escape"},
	}}
	output, err := runSessionJournal(t, b)
	if err != nil || !strings.Contains(output, `"gameMode":"Solo"`) || strings.Contains(output, "must-not-escape") || strings.Contains(output, "MarketBuy") || len(b.calls) != 2 {
		t.Fatalf("output=%s err=%v calls=%v", output, err, b.calls)
	}
	read := b.calls[1]
	path := read.arguments["path"].(map[string]any)
	if path["root"] != "elite-dangerous-journal" || path["relative"] != "Journal.fixture.log" || read.arguments["maxBytes"] != int64(262144) || read.arguments["maxLines"] != int64(128) {
		t.Fatalf("unexpected read authority: %#v", read)
	}
}

func TestEliteSessionJournalAbsenceIsExplicit(t *testing.T) {
	b := &sessionJournalBroker{entries: []any{}}
	output, err := runSessionJournal(t, b)
	if err != nil || !strings.Contains(output, `"state":"ABSENT"`) || !strings.Contains(output, `"loadGame":null`) || len(b.calls) != 1 {
		t.Fatalf("output=%s err=%v calls=%v", output, err, b.calls)
	}
	b = &sessionJournalBroker{entries: sessionJournalEntries(), items: []any{}}
	output, err = runSessionJournal(t, b)
	if err != nil || !strings.Contains(output, `"state":"AVAILABLE"`) || !strings.Contains(output, `"loadGame":null`) {
		t.Fatalf("output=%s err=%v", output, err)
	}
}

func TestEliteSessionJournalDoesNotHideMalformedOrFailedRead(t *testing.T) {
	for _, b := range []*sessionJournalBroker{
		{entries: sessionJournalEntries(), failRead: true},
		{entries: sessionJournalEntries(), items: []any{map[string]any{"event": "LoadGame", "timestamp": "2026-01-01T00:00:03Z"}}},
		{entries: sessionJournalEntries(), items: []any{map[string]any{"event": "Shutdown", "timestamp": "invalid"}}},
	} {
		output, err := runSessionJournal(t, b)
		if err == nil || (!strings.Contains(err.Error(), "SESSION_FILE_READ_FAILED") && !strings.Contains(err.Error(), "ED_SESSION_EVENT_INVALID")) {
			t.Fatalf("output=%s err=%v", output, err)
		}
	}
}
