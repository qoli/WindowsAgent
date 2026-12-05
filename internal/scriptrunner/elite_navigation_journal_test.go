package scriptrunner

import (
	"context"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

func TestEliteNavigationJournalProjectsDockedSystemWithinExistingTail(t *testing.T) {
	id := "elite-dangerous/filesystem/journal-navigation-tail"
	pkg, err := scriptpackage.Load(eliteFilesystemPackageRoot(t, id), id)
	if err != nil {
		t.Fatal(err)
	}
	broker := &sessionJournalBroker{entries: sessionJournalEntries(), items: []any{
		map[string]any{"event": "Docked", "timestamp": "2026-01-01T00:00:01Z", "StarSystem": "Test Origin",
			"SystemAddress": int64(100), "StationName": "private fixture station"},
		map[string]any{"event": "MarketBuy", "timestamp": "2026-01-01T00:00:02Z"},
	}}
	runner, err := New(broker)
	if err != nil {
		t.Fatal(err)
	}
	output, err := runner.Run(context.Background(), pkg, map[string]any{})
	if err != nil || !strings.Contains(string(output), `"event":"Docked"`) ||
		!strings.Contains(string(output), `"StarSystem":"Test Origin"`) ||
		!strings.Contains(string(output), `"SystemAddress":100`) ||
		strings.Contains(string(output), "private fixture station") || strings.Contains(string(output), "MarketBuy") {
		t.Fatalf("output=%s err=%v", output, err)
	}
	if len(broker.calls) != 2 || broker.calls[1].arguments["maxLines"] != int64(128) || broker.calls[1].arguments["maxBytes"] != int64(262144) {
		t.Fatalf("unexpected Journal projection authority: %#v", broker.calls)
	}
}
