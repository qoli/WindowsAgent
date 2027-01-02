package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/locator"
	"github.com/qoli/WindowsAgent/internal/qwen4"
)

const directDrag = `{"action":"drag","target":{"tool":"point","x":0,"y":999},"destination":{"tool":"point","x":999,"y":0},"reason":"visible"}`

func directFixture(t *testing.T, replies ...string) (*episode, *fakeLive, *fixtureHost) {
	t.Helper()
	e, m, h := liveEpisodeFixture(t, replies...)
	e.config.Scope = DesktopScope()
	e.session.mode = Direct
	if err := e.session.SetLocators(nil, nil); err != nil {
		t.Fatal(err)
	}
	return e, m, h
}

func TestDirectDragReceipt(t *testing.T) {
	e, m, h := directFixture(t, "WAIT", "READY", directDrag, "READY", `{"action":"done"}`)
	m.guardChange = true
	e.config.DragDurationMS = 730
	e.session.task.ActPrompt = "Act guidance"
	e.session.task.ObservePrompt = "Old reading"
	e.session.task.DecidePrompt = "Old guidance"
	if err := e.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := e.result
	if len(a.ByStage) != 2 || a.ByStage[Stability].Requests != 3 || a.ByStage[Act].Requests != 2 ||
		a.Waits != 1 || a.Decisions != 3 || h.calls != 1 || a.Receipts != 1 || a.Accepted || a.End != "model_done" {
		t.Fatal(a, h.calls)
	}
	p := m.prompts[2]
	for _, want := range []string{fixtureTask.Goal, fixtureTask.Guide, fixtureTask.Condition, "Act guidance", "point", "[Image]", "DRAG"} {
		if !strings.Contains(p, want) {
			t.Fatal("missing ACT input", want)
		}
	}
	if strings.Contains(p, "Observe") || strings.Contains(p, "Old ") || strings.Contains(p, "locate-vlm") ||
		!strings.Contains(m.prompts[4], acknowledged) || !strings.Contains(m.prompts[4], "DRAG") {
		t.Fatal(m.prompts)
	}
	f, err := os.Open(filepath.Join(e.log.root, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var receipt Receipt
	d := json.NewDecoder(f)
	for d.More() {
		var row struct {
			Event string
			Data  json.RawMessage
		}
		if err := d.Decode(&row); err != nil {
			t.Fatal(err)
		}
		if row.Event == "receipt" && json.Unmarshal(row.Data, &receipt) != nil {
			t.Fatal("invalid receipt")
		}
	}
	c := receipt.Call
	if c.Op != Drag || c.Point != (Point{0, 499}) || c.To != (Point{999, 0}) || c.DurationMS != 730 ||
		c.Frame.Sequence != m.windows[1][3].Sequence || c.Guard.Sequence <= c.Frame.Sequence || m.windows[2][0].Sequence <= c.Guard.Sequence {
		t.Fatal(c)
	}
}

func TestDirectMixedEndpoints(t *testing.T) {
	const point = `{"tool":"point","x":500,"y":500}`
	for _, tc := range []struct {
		from, to string
		a, b     Point
		vlm      bool
	}{
		{point, labelRequest, Point{500, 250}, Point{50, 35}, false},
		{iconRequest, point, Point{50, 35}, Point{500, 250}, false},
		{point, visualRequest, Point{500, 250}, Point{900, 400}, true},
		{visualRequest, point, Point{900, 400}, Point{500, 250}, true},
	} {
		reply := `{"action":"drag","target":` + tc.from + `,"destination":` + tc.to + `}`
		e, m, _ := directFixture(t, "READY", reply, "900,800")
		f := &fakeDetector{result: locator.Result{Containers: []locator.Box{{Bounds: [4]float64{0, 0, 1000, 500}, Score: .9}}, Boxes: []locator.Box{{Bounds: [4]float64{20, 20, 80, 50}, Score: .9}}}}
		if err := e.session.SetLocators(locator.Tools{locator.Text, locator.Object, locator.VLM, locator.Point}, f); err != nil {
			t.Fatal(err)
		}
		tr, err := e.session.Next(context.Background(), allowBoundary)
		if err != nil || tr.Reading != "" || tr.Point != tc.a || tr.To != tc.b || len(tr.Locations) != 2 ||
			*tr.Locations[0].Point != tc.a || *tr.Locations[1].Point != tc.b || tr.Branches[1].Stage != Act || tr.Sample != m.windows[0][3] {
			t.Fatal(err, tr)
		}
		if tc.vlm {
			if len(f.frames) != 0 || len(tr.Branches) != 3 || tr.Branches[2].Stage != Locate || tr.Branches[2].Frame != tr.Frame {
				t.Fatal(tr.Branches)
			}
		} else if len(f.frames) != 1 || f.frames[0] != tr.Sample || len(tr.Branches) != 2 {
			t.Fatal(tr.Branches)
		}
	}
}

func TestDirectRejectionAndScope(t *testing.T) {
	e, m, h := directFixture(t, "READY", `{"action":"drag","target":`+labelRequest+`,"destination":{"tool":"point","x":-1,"y":0}}`,
		"READY", `{"action":"click","target":{"tool":"point","x":0,"y":0}}`, "READY", `{"action":"handoff"}`)
	e.config.Scope = fixtureConfig().Scope
	detector := &fakeDetector{}
	e.session.detector = detector
	if err := e.run(context.Background()); err != nil || e.result.Discarded != 1 || e.result.Vetoes != 1 ||
		h.calls != 0 || len(detector.frames) != 0 || !strings.Contains(m.prompts[3], "act returned LOCATE_INVALID_REQUEST") {
		t.Fatal(err, e.result, h.calls)
	}
}

func TestDirectPointContract(t *testing.T) {
	for _, bad := range []string{
		`"x":0`, `"y":0`, `"x":null,"y":0`, `"x":0,"y":1000`, `"x":-1,"y":0`, `"x":1.5,"y":0`,
		`"x":"10","y":0`, `"x":0,"y":0,"text":"x"`, `"x":0,"y":0,"x":1`, `"X":0,"y":0`,
	} {
		if _, err := (DecisionPreview{Stage: Act}).Parse(`{"action":"move","target":{"tool":"point",` + bad + `}}`); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	if _, err := (DecisionPreview{Stage: Act, Locators: locator.Tools{locator.Text}}).Parse(directDrag); !errors.Is(err, locator.ErrDisabled) {
		t.Fatal(err)
	}
	if _, err := (DecisionPreview{Stage: Decide, Locators: locator.Tools{locator.Point}}).Parse(directDrag); err == nil {
		t.Fatal("staged accepted point")
	}
	if _, err := (DecisionPreview{Stage: Act}).Parse("DONE"); err == nil {
		t.Fatal("ACT must use JSON")
	}
	if _, err := (DecisionPreview{Stage: Act, DebugDone: true}).Parse(`{"action":"done"}`); err == nil {
		t.Fatal("debug reason missing")
	}
}

func TestDirectTextRedaction(t *testing.T) {
	e, m, _ := directFixture(t, "READY", `{"action":"text","text":"private-payload","reason":"private-payload"}`, "READY", `{"action":"done"}`)
	if err := e.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := &qwen4.Answer{Partial: `{"action":"text","text":"private-payload`}
	if err := e.log.recordResponse("partial", Act, 1, a, 42, qwen4.ErrLimit); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(e.log.root, "events.jsonl"))
	if err != nil || strings.Contains(string(raw)+strings.Join(m.prompts, ""), "private-payload") || strings.Count(string(raw), `"responseRedacted":true`) < 2 {
		t.Fatal("ACT response or history redaction failed", err)
	}
}
