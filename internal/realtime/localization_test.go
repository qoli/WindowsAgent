package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/locator"
)

type fakeDetector struct {
	frames []*evidencereader.Sample
	result locator.Result
	err    error
}

func (f *fakeDetector) Detect(_ context.Context, p *evidencereader.Sample, _ locator.Request) (locator.Result, error) {
	f.frames = append(f.frames, p)
	return f.result, f.err
}

const labelRequest = `{"tool":"locate-text","text":"Help","roi":[1,1]}`
const iconRequest = `{"tool":"locate-object","object":"blue gem","container":"panel","relation":"LEFT@2, TOP@1"}`
const visualRequest = `{"tool":"locate-vlm","target":"blue icon"}`

func TestObjectPromptSeparatesSingleShapeFromContainer(t *testing.T) {
	const example = `"object":"black square","container":"grid"`
	for _, tool := range []string{locator.Object, locator.Text} {
		tools := locator.Tools{tool}
		for stage, prompt := range map[string]string{
			"decide": decisionSystem(tools),
			"act":    actSystem(DesktopScope(), tools),
			"legacy": tools.Policy(),
		} {
			if strings.Contains(prompt, example) != (tool == locator.Object) {
				t.Errorf("%s with %s: unexpected object example visibility", stage, tool)
			}
		}
	}
}

func TestTypedLocatorDrag(t *testing.T) {
	e, s, _ := liveEpisodeFixture(t, "READY", "labels", "DRAG "+labelRequest+" | "+iconRequest)
	f := &fakeDetector{result: locator.Result{Containers: []locator.Box{{Bounds: [4]float64{0, 0, 1000, 500}, Score: .95}}, Boxes: []locator.Box{{Bounds: [4]float64{20, 20, 80, 50}, Score: .9}}}}
	if err := e.session.SetLocators(nil, f); err != nil {
		t.Fatal(err)
	}
	e.session.scope = DesktopScope()
	e.session.journal = e.log
	turn, err := e.session.Next(context.Background(), allowBoundary)
	if err != nil || len(f.frames) != 2 || f.frames[0] != turn.Sample || f.frames[1] != turn.Sample || turn.Point != (Point{50, 35}) || turn.To != turn.Point || len(turn.Locations) != 2 || len(s.prompts) != 3 {
		t.Fatalf("%+v %v", turn, err)
	}
	raw, err := os.ReadFile(filepath.Join(e.log.root, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var row struct {
			Event string
			Data  struct {
				ID       string
				Index    int
				Request  locator.Request
				Location Localization
			}
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(row.Event, "locator.") {
			continue
		}
		if n >= 4 || row.Data.ID != turn.ID || row.Data.Index != n/2 {
			t.Fatal(row)
		}
		want := turn.Locations[n/2]
		if n%2 == 0 {
			if row.Event != "locator.start" || row.Data.Request.Tool != want.Request.Tool {
				t.Fatal(row)
			}
		} else if row.Event != "locator.result" || row.Data.Location.Point == nil || *row.Data.Location.Point != *want.Point || row.Data.Location.ElapsedMS != want.ElapsedMS {
			t.Fatal(row)
		}
		n++
	}
	if n != 4 {
		t.Fatal(n)
	}
	prompt := s.prompts[2]
	if !strings.Contains(prompt, `"relation":"LEFT@1, BOTTOM@2"`) || strings.Contains(prompt, locator.VLM) || !strings.Contains(prompt, locator.Text) || !strings.Contains(prompt, locator.Object) {
		t.Fatal(prompt)
	}
}

func TestLocatorRejection(t *testing.T) {
	for _, cmd := range []string{"DRAG " + iconRequest + " | " + visualRequest, "CLICK " + visualRequest, "CLICK plain", "CLICK " + labelRequest} {
		e, m, h := liveEpisodeFixture(t, "READY", "read", cmd, "READY", "again", "HANDOFF")
		f := &fakeDetector{result: locator.Result{Miss: "TEXT_NOT_FOUND"}}
		if err := e.session.SetLocators(nil, f); err != nil {
			t.Fatal(err)
		}
		if err := e.run(context.Background()); err != nil || e.result.Discarded != 1 || len(m.prompts) != 6 || h.calls != 0 || h.preflight != 0 {
			t.Fatal(err, e.result)
		}
		if cmd == "CLICK "+labelRequest {
			if len(f.frames) != 1 || !strings.Contains(m.prompts[5], "TEXT_NOT_FOUND") {
				t.Fatal(m.prompts[5])
			}
		} else if len(f.frames) > 0 {
			t.Fatal("detected before validating both targets")
		}
	}
}

func TestLocatorWorkerErrorDiscardsTurn(t *testing.T) {
	e, m, h := liveEpisodeFixture(t, "READY", "read", "CLICK "+iconRequest, "READY", "fresh", "HANDOFF")
	fault := errors.New("worker failure")
	if err := e.session.SetLocators(nil, &fakeDetector{err: fault}); err != nil {
		t.Fatal(err)
	}
	if err := e.run(context.Background()); err != nil || h.calls != 0 || e.result.Discarded != 1 ||
		e.result.End != "handoff" || m.barriers != 1 || strings.Contains(m.prompts[5], fault.Error()) {
		t.Fatal(err, e.result)
	}
}

func TestExplicitVLM(t *testing.T) {
	e, m, _ := liveEpisodeFixture(t, "READY", "read", "CLICK "+visualRequest, "500,500")
	if err := e.session.SetLocators(locator.Tools{locator.Text, locator.VLM}, nil); err != nil {
		t.Fatal(err)
	}
	e.session.scope = DesktopScope()
	turn, err := e.session.Next(context.Background(), allowBoundary)
	if err != nil || len(m.prompts) != 4 || m.prompts[3] != locatePrompt("blue icon") || !strings.Contains(m.prompts[2], locator.VLM) || strings.Contains(m.prompts[2], locator.Object) || turn.Point != (Point{500, 250}) {
		t.Fatal(err, m.prompts)
	}
}

func TestIgnoreObjectROIWithoutReplanning(t *testing.T) {
	cmd := `MOVE {"tool":"locate-object","object":"blue tile","container":"panel","roi":[99,0]}`
	e, m, _ := liveEpisodeFixture(t, "READY", "read", cmd)
	f := &fakeDetector{result: locator.Result{Containers: []locator.Box{{Bounds: [4]float64{0, 0, 1000, 500}, Score: .95}}, Boxes: []locator.Box{{Bounds: [4]float64{900, 400, 960, 460}, Score: .97}}}}
	if err := e.session.SetLocators(nil, f); err != nil {
		t.Fatal(err)
	}
	e.session.scope = DesktopScope()
	turn, err := e.session.Next(context.Background(), allowBoundary)
	if err != nil || len(f.frames) != 1 || len(m.prompts) != 3 || len(turn.Locations) != 1 || turn.Locations[0].Request.ROI != nil || turn.Point != (Point{930, 430}) {
		t.Fatal(err, turn.Point, turn.Locations)
	}
}
