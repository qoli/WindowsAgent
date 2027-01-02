package realtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMixedEpisodeGuardsDecisionsAndChecksEffect(t *testing.T) {
	// The scripted stream owns all answers, including the choice to correct
	// an unexpected effect. Only the click should consume a location answer.
	e, f, h := episodeFixture(t,
		"CLICK input", "500,500",
		"PRESS Key_9", "PRESS Key_Backspace",
		"PRESS Key_9", "PRESS Key_7",
		"DONE")
	e.config.Scope.Keyboard = &KeyboardScope{Keys: []string{"Key_9", "Key_7", "Key_Backspace"}}
	e.config.Scope.Operations = append(e.config.Scope.Operations, Press)
	e.config.Limits.Actions = 5
	if err := e.config.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := e.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := e.result
	if a.Decisions != 6 || a.Receipts != 5 || a.Inputs != 5 || h.preflight != 5 || h.calls != 5 || f.barriers != 5 ||
		len(f.prompts) != 7 || a.End != "model_done" || a.Accepted {
		t.Fatalf("wrong episode lifecycle %+v, %d prompts", a, len(f.prompts))
	}
	if !strings.Contains(f.prompts[3], acknowledged) || !strings.Contains(f.prompts[3], `"keys":["Key_9"]`) {
		t.Fatal("missing evidence to reconsider the previous key")
	}
}

func TestDesktopGuideChoosesArguments(t *testing.T) {
	e, _, h := liveEpisodeFixture(t, "READY", "ready", "PRESS Key_Escape", "READY", "menu", "CHORD Key_LeftAlt Key_Tab", "READY", "window", "CLICK Key_LeftShift corner", "0,0", "READY", "result", "DONE")
	e.config.Scope = DesktopScope()
	if err := e.config.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := e.run(context.Background()); err != nil || h.calls != 3 || e.result.End != "model_done" {
		t.Fatal(err, e.result)
	}
}

func TestEpisodeKeyLimitsAndBarriers(t *testing.T) {
	for _, tc := range []struct {
		name          string
		first, second string
		fail          error
		calls         int
	}{
		{"two vetoes", "PRESS Key_A", "CHORD Key_A Key_LeftControl", nil, 0},
		{"blocked holds", "HOLD 501 Key_W", "HOLD 1 Key_9", nil, 0},
		{"blocked text", `TEXT "tooLong"`, `TEXT "tooLong"`, nil, 0},
		{"repeat", "PRESS Key_9", "PRESS Key_9", nil, 2},
		{"different keys", "PRESS Key_9", "PRESS Key_7", nil, 2},
		{"different lengths", "HOLD 200 Key_W", "HOLD 300 Key_W", nil, 2},
		{"same text", `TEXT "once"`, `TEXT "once"`, nil, 2},
		{"different text", `TEXT "once"`, `TEXT "next"`, nil, 2},
		{"budget", "PRESS Key_9", "HOLD 50 Key_W", nil, 1},
		{"last decision", "PRESS Key_9", "WAIT", nil, 1},
		{"superseded", "PRESS Key_9", "HANDOFF", nil, 0},
		{"preflight", "PRESS Key_9", "WAIT", nil, 0},
		{"journal", "PRESS Key_9", "WAIT", ErrJournal, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, f, h := episodeFixture(t, tc.first, tc.second, "HANDOFF")
			e.config = keysConfig()
			switch tc.name {
			case "budget":
				e.config.Limits.Actions = 1
			case "last decision":
				e.config.Limits.Decisions = 1
			case "superseded":
				f.revoke = true
			case "preflight":
				h.failure = ErrBinding
			case "journal":
				h.failure = ErrJournal
			}
			err := e.run(context.Background())
			if tc.name == "preflight" {
				if err != nil || h.preflight != 1 || h.calls != 0 || e.result.Receipts != 0 || e.result.Discarded != 1 ||
					e.result.Waits != 1 || f.barriers != 2 || e.result.End != "handoff" {
					t.Fatal("failed key preflight must leave the next turn available", err, e.result)
				}
			} else if !errors.Is(err, tc.fail) || h.calls != tc.calls || e.result.Receipts != tc.calls || f.barriers != tc.calls+e.result.Vetoes {
				t.Fatalf("error=%v, calls=%d, barriers=%d, result=%+v", err, h.calls, f.barriers, e.result)
			}
			if tc.name == "last decision" && e.result.End != "decision_budget" {
				t.Fatal(e.result)
			}
			if tc.fail == nil && tc.name != "last decision" && tc.name != "superseded" && tc.name != "preflight" && (h.preflight != tc.calls || e.result.Vetoes != 2-tc.calls || e.result.End != "handoff") {
				t.Fatal("blocked key was sent or ended the episode")
			}
			if tc.name == "superseded" && e.result.Discarded != 1 {
				t.Fatal("unsafe dispatch boundary")
			}
			data, err := os.ReadFile(filepath.Join(e.log.root, "events.jsonl"))
			if err != nil || strings.Contains(string(data), `"point"`) || strings.Contains(string(data), "once") || strings.Contains(string(data), "tooLong") {
				t.Fatalf("keyboard journal exposed text or a spurious point: %v", err)
			}
		})
	}
}
