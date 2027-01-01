package realtime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/locator"
)

func TestDecisionJSON(t *testing.T) {
	for _, tc := range []struct {
		reply string
		op    Operation
	}{
		{`{"action":"wait"}`, Wait},
		{`{"action":"click","target":"Save","modifierKeys":["Key_LeftShift"]}`, Click},
		{`{"action":"press","keys":["Key_A"]}`, Press},
		{`{"action":"hold","keys":["Key_A"],"holdMs":120}`, Hold},
		{`{"action":"chord","keys":["Key_LeftShift","Key_A"]}`, Chord},
		{`{"action":"text","text":"secret","reason":"secret"}`, Text},
	} {
		d, e := (DecisionPreview{}).Parse(tc.reply)
		if e != nil || d.Op != tc.op {
			t.Fatal(tc, e)
		}
		if d.Op == Text {
			b, _ := json.Marshal(d)
			if strings.Contains(string(b), "secret") || d.Text != "secret" {
				t.Fatal("text redaction")
			}
		}
	}
	for _, bad := range []string{`{"action":"drag","target":"card"}`, `{"action":"click","target":"25,30"}`, `{"action":"wait","action":"done"}`, `{"action":"click","target":"OK","modifierKeys":["Key_A"]}`, `{"action":"click","target":"Help","destination":"other"}`, `{"action":"text","text":"\ud800"}`, `{"action":"press","keys":["Key_A","Key_B"]}`, `{"action":"wait"}{}`, `{"action":"unknown"}`} {
		if _, e := parseJSONDecision(bad, false); e == nil {
			t.Fatal(bad)
		}
	}
}

func TestJSONDragSelectsEnabledLocatorsOnPinnedFrame(t *testing.T) {
	const reply = `{
 "action":"drag", "target":"Help label", "destination":"blue tile", "reason":"visible"
 }`
	e, m, _ := liveEpisodeFixture(t, "READY", "choices\nsecond line", reply, labelRequest, iconRequest)
	f := &fakeDetector{result: locator.Result{Boxes: []locator.Box{{Bounds: [4]float64{20, 20, 80, 50}, Score: .9}}}}
	s := e.session
	s.scope = DesktopScope()
	s.task.ObservePrompt = "Suggest a move."
	if err := s.SetLocators(nil, f); err != nil {
		t.Fatal(err)
	}
	tr, err := s.Next(context.Background(), allowBoundary)
	if err != nil || tr.Target != "Help label" || tr.Destination != "blue tile" || tr.Reason != "visible" || len(f.frames) != 2 || f.frames[0] != tr.Sample || f.frames[1] != tr.Sample || len(m.prompts) != 5 {
		t.Fatal(tr, err)
	}
	p := m.prompts[2]
	if !strings.Contains(p, "Observe：\nchoices\nsecond line\n[Image]") || strings.Contains(p, "locate-") || strings.Contains(p, "Earlier turns") || strings.Contains(p, "DRAG <") {
		t.Fatal(p)
	}
	for i, target := range []string{tr.Target, tr.Destination} {
		if tr.Budgets[i+3].Stage != Locate || !strings.Contains(m.prompts[i+3], target) || strings.Contains(m.prompts[i+3], locator.VLM) {
			t.Fatal(m.prompts)
		}
	}
}

func TestJSONDecisionArchivedInputs(t *testing.T) {
	s := Session{task: fixtureTask, scope: DesktopScope(), priorInputs: []string{"CLICK icon"}}
	s.task.ObservePrompt = "Find a move"
	p, err := s.buildDecisionPrompt("first\nsecond", false)
	if err != nil || !strings.HasSuffix(p.Prefix, "\n") || !strings.Contains(p.Prefix, "CLICK icon") || p.Current != "Observe：\nfirst\nsecond" || p.System != decisionSystem {
		t.Fatal(p, err)
	}
}
