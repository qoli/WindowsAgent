package realtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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
		{`{"action":"click","target":{"tool":"locate-text","text":"Save","roi":[2,4]},"modifierKeys":["Key_LeftShift"]}`, Click},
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
	for _, bad := range []string{`{"action":"drag","target":{"tool":"locate-object","description":"card"}}`, `{"action":"click","target":{"tool":"locate-text","description":"25,30"}}`, `{"action":"wait","action":"done"}`, `{"action":"click","target":{"tool":"locate-text","text":"OK","roi":[2,4]},"modifierKeys":["Key_A"]}`, `{"action":"click","target":{"tool":"locate-text","text":"Help","roi":[2,4]},"destination":"other"}`, `{"action":"text","text":"\ud800"}`, `{"action":"press","keys":["Key_A","Key_B"]}`, `{"action":"wait"}{}`, `{"action":"unknown"}`} {
		if _, e := parseJSONDecision(bad, false, nil); e == nil {
			t.Fatal(bad)
		}
	}
}

func TestJSONDragSelectsEnabledLocatorsOnPinnedFrame(t *testing.T) {
	const reply = `{
 "action":"drag", "target":{"tool":"locate-text","text":"Settings","roi":[2,4]}, "destination":{"tool":"locate-object","object":"red jewel","container":"grid","position":"left","relation":"LEFT@1, BOTTOM@2"}, "reason":"visible"
 }`
	e, m, _ := liveEpisodeFixture(t, "READY", "choices\nsecond line", reply)
	f := &fakeDetector{result: locator.Result{Containers: []locator.Box{{Bounds: [4]float64{0, 0, 1000, 500}, Score: .95}}, Boxes: []locator.Box{{Bounds: [4]float64{20, 20, 80, 50}, Score: .9}}}}
	s := e.session
	s.scope = DesktopScope()
	s.task.ObservePrompt = "Suggest a move."
	if err := s.SetLocators(nil, f); err != nil {
		t.Fatal(err)
	}
	tr, err := s.Next(context.Background(), allowBoundary)
	if err != nil || tr.TargetTool != locator.Text || tr.DestinationTool != locator.Object || len(tr.Locations) != 2 || tr.Reason != "visible" || len(f.frames) != 2 || f.frames[0] != tr.Sample || f.frames[1] != tr.Sample || len(m.prompts) != 3 {
		t.Fatal(tr, err)
	}
	p := m.prompts[2]
	if !strings.Contains(p, "Observe：\nchoices\nsecond line\n[Image]") || !strings.Contains(p, locator.Text) || !strings.Contains(p, locator.Object) || strings.Contains(p, locator.VLM) || strings.Contains(p, "Earlier turns") || strings.Contains(p, "DRAG <") {
		t.Fatal(p)
	}
	src, dst := tr.Locations[0].Request, tr.Locations[1].Request
	if src.Text != "Settings" || len(src.ROI) != 2 || src.ROI[0] != 2 || src.ROI[1] != 4 || dst.Object != "red jewel" || dst.Container != "grid" || dst.Position != "left" || !strings.Contains(p, "九宮格方位") || tr.Locations[1].Result.SelectedContainer == nil || *tr.Locations[1].Result.SelectedContainer != 0 || strings.Join(dst.Relation, ", ") != "LEFT@1, BOTTOM@2" {
		t.Fatal(src, dst)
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
	const reply = `{"action":"drag","target":{"tool":"locate-object","object":"red jewel","container":"left grid","relation":"LEFT@1, BOTTOM@2"},"destination":{"tool":"locate-vlm","target":"left slot"}}`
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
	r, err := requests(tools, d)
	if err != nil || len(r) != 2 || r[0].Tool != locator.Object || r[1].Tool != locator.VLM || r[1].Target != "left slot" {
		t.Fatal(err, r)
	}
}

func TestDragEqualPriorityDestination(t *testing.T) {
	const reply = `{"action":"drag","target":{"tool":"locate-object","object":"green jewel","container":"bottom row of left grid","relation":"RIGHT@1, TOP@2"},"destination":{"tool":"locate-object","object":"empty slot","container":"right side of left grid","relation":"TOP@1, RIGHT@1"}}`
	e, _, _ := liveEpisodeFixture(t, "READY", "choices", reply)
	f := &fakeDetector{result: locator.Result{
		Containers: []locator.Box{{Bounds: [4]float64{0, 0, 100, 100}, Score: .95}},
		Boxes: []locator.Box{
			{Bounds: [4]float64{90, 80, 100, 90}, Score: .99},
			{Bounds: [4]float64{10, 0, 20, 10}, Score: .95},
			{Bounds: [4]float64{70, 20, 80, 30}, Score: .8},
		},
	}}
	s := e.session
	s.scope = DesktopScope()
	s.task.ObservePrompt = "Suggest a move."
	if err := s.SetLocators(nil, f); err != nil {
		t.Fatal(err)
	}
	turn, err := s.Next(context.Background(), allowBoundary)
	if err != nil || len(turn.Locations) != 2 || turn.Point != (Point{95, 85}) || turn.To != (Point{75, 25}) {
		t.Fatal(turn, err)
	}
}

func TestJSONEndpointRequiresLocatorArguments(t *testing.T) {
	for _, bad := range []string{`"card"`, `{"tool":"locate-object","object":"red jewel"}`, `{"tool":"locate-text","text":"Settings"}`, `{"description":"card"}`, `{"tool":"locate-object"}`, `{"tool":"locate-text","description":" "}`, `{"tool":"locate-object","tool":"locate-text","description":"label"}`} {
		if _, err := (DecisionPreview{}).Parse(`{"action":"click","target":` + bad + `}`); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestIncompleteDragNeverRunsDetector(t *testing.T) {
	for _, dst := range []string{`{"tool":"locate-text","text":"Settings"}`, `{"tool":"locate-object","object":"red jewel","container":" "}`} {
		reply := `{"action":"drag","target":` + labelRequest + `,"destination":` + dst + `}`
		e, m, _ := liveEpisodeFixture(t, "READY", "items", reply)
		f := &fakeDetector{}
		s := e.session
		s.journal = e.log
		s.task.ObservePrompt = "Find a move"
		s.scope = DesktopScope()
		if err := s.SetLocators(nil, f); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Next(context.Background(), allowBoundary); err != locator.ErrRequest || len(f.frames) != 0 || len(m.prompts) != 3 {
			t.Fatal(err, len(f.frames), m.prompts)
		}
		raw, err := os.ReadFile(filepath.Join(e.log.root, "events.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var row struct {
				Event string
				Data  struct {
					ID, Stage, Text string
					Index           int
				}
			}
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				t.Fatal(err)
			}
			if row.Event == "inference.response" && row.Data.Stage == "decide" {
				count++
				if row.Data.Text != reply || row.Data.Index != 2 || row.Data.ID == "" {
					t.Fatal(row)
				}
			}
		}
		if count != 1 {
			t.Fatal("missing or duplicate response", count)
		}
	}
}
