package realtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectorPromptTranscript(t *testing.T) {
	e, m, _ := liveEpisodeFixture(t, "READY", "ready", "CLICK button", "500,500", "READY", "updated", "DONE")
	if err := e.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(e.log.root, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var requests, completed []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var row struct {
			Event string
			Data  struct {
				Prompt        string
				ThinkingTrace *bool
				Turn          Turn
			}
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		switch row.Event {
		case "inference.thinking":
			t.Fatal("unexpected reasoning event")
		case "inference.start":
			if row.Data.ThinkingTrace == nil || *row.Data.ThinkingTrace {
				t.Fatal("expected explicitly disabled reasoning trace")
			}
			requests = append(requests, row.Data.Prompt)
		case "turn":
			for _, b := range row.Data.Turn.Budgets {
				completed = append(completed, b.Prompt)
			}
		}
	}
	if len(m.prompts) != 7 || len(requests) != 7 || len(completed) != 7 {
		t.Fatal(len(m.prompts), len(requests), len(completed))
	}
	for i, p := range m.prompts {
		if requests[i] != p || completed[i] != p {
			t.Fatalf("prompt %d changed", i)
		}
	}
}
