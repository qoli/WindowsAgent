package realtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/qwen4"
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

func TestJournalResponsePrivacyAndPartial(t *testing.T) {
	e, _, _ := liveEpisodeFixture(t)
	for i, text := range []string{
		"TEXT \"private\"",
		`{"action":"te\u0078t","te\u0078t":"private"}`,
		`{"action":"text","text":"private`,
		`{"action":"text","action":"click","text":"private"}`,
		`{"action":"drag","target":`,
	} {
		a := &qwen4.Answer{Partial: text}
		a.Finish = "length"
		if err := e.log.recordResponse("test", Decide, i, a, 42, qwen4.ErrLimit); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(e.log.root, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	log := string(raw)
	if strings.Contains(log, "private") || strings.Count(log, `"responseRedacted":true`) != 4 ||
		strings.Count(log, `"truncated":true`) != 5 || !strings.Contains(log, "drag") {
		t.Fatal("response privacy or partial retention failed")
	}
}
