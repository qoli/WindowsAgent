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
		{`{"action":"click","target":{"tool":"locate-text","description":"Save"},"modifierKeys":["Key_LeftShift"]}`, Click},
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
	for _, bad := range []string{`{"action":"drag","target":{"tool":"locate-object","description":"card"}}`, `{"action":"click","target":{"tool":"locate-text","description":"25,30"}}`, `{"action":"wait","action":"done"}`, `{"action":"click","target":{"tool":"locate-text","description":"OK"},"modifierKeys":["Key_A"]}`, `{"action":"click","target":{"tool":"locate-text","description":"Help"},"destination":"other"}`, `{"action":"text","text":"\ud800"}`, `{"action":"press","keys":["Key_A","Key_B"]}`, `{"action":"wait"}{}`, `{"action":"unknown"}`} {
		if _, e := parseJSONDecision(bad, false, nil); e == nil {
			t.Fatal(bad)
		}
	}
}

func TestJSONDragSelectsEnabledLocatorsOnPinnedFrame(t *testing.T) {
	const reply = `{
 "action":"drag", "target":{"tool":"locate-text","description":"Help label"}, "destination":{"tool":"locate-object","description":"blue tile"}, "reason":"visible"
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
	if err != nil || tr.TargetTool != locator.Text || tr.DestinationTool != locator.Object || tr.Target != "Help label" || tr.Destination != "blue tile" || tr.Reason != "visible" || len(f.frames) != 2 || f.frames[0] != tr.Sample || f.frames[1] != tr.Sample || len(m.prompts) != 5 {
		t.Fatal(tr, err)
	}
	p := m.prompts[2]
	if !strings.Contains(p, "Observe：\nchoices\nsecond line\n[Image]") || !strings.Contains(p, locator.Text) || !strings.Contains(p, locator.Object) || strings.Contains(p, locator.VLM) || strings.Contains(p, "Earlier turns") || strings.Contains(p, "DRAG <") {
		t.Fatal(p)
	}
	for i, target := range []string{tr.Target, tr.Destination} {
		if strings.Contains(m.prompts[i+3], []string{locator.Object, locator.Text}[i]) || tr.Budgets[i+3].Stage != Locate || !strings.Contains(m.prompts[i+3], target) || strings.Contains(m.prompts[i+3], locator.VLM) {
			t.Fatal(m.prompts)
		}
	}
}

func TestJSONDecisionArchivedInputs(t *testing.T) {
	s := Session{task: fixtureTask, scope: DesktopScope(), priorInputs: []string{"CLICK icon"}}
	s.task.ObservePrompt = "Find a move"
	p, err := s.buildDecisionPrompt("first\nsecond", false)
	if err != nil || !strings.HasSuffix(p.Prefix, "\n") || !strings.Contains(p.Prefix, "CLICK icon") || p.Current != "Observe：\nfirst\nsecond" || p.System != decisionSystem(nil) {
		t.Fatal(p, err)
	}
}

func TestJSONToolSelection(t *testing.T) {
	const reply = `{"action":"drag","target":{"tool":"locate-object","description":"blue tile"},"destination":{"tool":"locate-vlm","description":"left slot"}}`
	s, m := fixtureSession(t, "READY", "tiles", reply)
	m.scriptDecisions = false
	s.task.ObservePrompt = "Suggest a move."
	if err := s.SetLocators(nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Next(context.Background(), allowBoundary); err != locator.ErrDisabled || len(m.prompts) != 3 {
		t.Fatal(err, m.prompts)
	}
	tools := locator.Tools{locator.Object, locator.VLM}
	if strings.Contains(decisionSystem(tools), locator.Text) || !strings.Contains(decisionSystem(tools), locator.VLM) {
		t.Fatal(decisionSystem(tools))
	}
	d, err := (DecisionPreview{Locators: tools}).Parse(reply)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	r, err := d.locatorRequests(fixtureTask, func(prompt string) (string, error) {
		calls++
		if strings.Contains(prompt, locator.VLM) || strings.Contains(prompt, "roi") || !strings.Contains(prompt, locator.Object) {
			t.Fatal(prompt)
		}
		return iconRequest, nil
	})
	if err != nil || calls != 1 || len(r) != 2 || r[0].Tool != locator.Object || r[1].Tool != locator.VLM || r[1].Target != "left slot" {
		t.Fatal(err, calls, r)
	}
	if _, err = d.locatorRequests(fixtureTask, func(string) (string, error) { return labelRequest, nil }); err != locator.ErrDisabled {
		t.Fatal(err)
	}
}

func TestJSONEndpointRequiresToolAndDescription(t *testing.T) {
	for _, bad := range []string{`"card"`, `{"description":"card"}`, `{"tool":"locate-object"}`, `{"tool":"locate-text","description":" "}`, `{"tool":"locate-object","tool":"locate-text","description":"label"}`} {
		if _, err := (DecisionPreview{}).Parse(`{"action":"click","target":` + bad + `}`); err == nil {
			t.Fatal(bad)
		}
	}
}
