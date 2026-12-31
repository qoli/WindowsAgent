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
	e, m, _ := episodeFixture(t, "screen", "CLICK button", "500,500", "done", "DONE")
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
				Prompt string
				Turn   Turn
			}
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		switch row.Event {
		case "inference.start":
			requests = append(requests, row.Data.Prompt)
		case "turn":
			for _, b := range row.Data.Turn.Budgets {
				completed = append(completed, b.Prompt)
			}
		}
	}
	if len(m.prompts) != 5 || len(requests) != 5 || len(completed) != 5 {
		t.Fatal(len(m.prompts), len(requests), len(completed))
	}
	for i, p := range m.prompts {
		if requests[i] != p || completed[i] != p {
			t.Fatalf("prompt %d changed", i)
		}
	}
}
