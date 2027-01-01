package realtime

import (
	"context"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"image"
	"strings"
	"testing"
)

func TestZoomBeforeChoice(t *testing.T) {
	e, m, h := episodeFixture(t, "ZOOM 100,0 299,999 read label", "READY", "DONE")
	e.session.experimentalTools = true
	if err := e.run(context.Background()); err != nil || h.calls != 0 || e.result.Decisions != 1 || e.result.ByStage[Zoom].Requests != 1 || !strings.Contains(m.prompts[2], "READY") || !strings.Contains(m.prompts[2], zoomPolicy) {
		t.Fatal(err, e.result, m.prompts)
	}
	v, err := parseView("100,0 299,999 read label", 1000, 500)
	if err != nil || v.region != image.Rect(100, 0, 300, 500) {
		t.Fatal(v, err)
	}
}
func TestZoomInvalid(t *testing.T) {
	for _, spec := range []string{"100,0 0,100 reversed", "0,0 1000,1 outside", "0,0 999,999", "0,0 2,2 read\nCLICK x"} {
		s, _ := fixtureSession(t, "ZOOM "+spec)
		s.experimentalTools = true
		if _, err := s.Next(context.Background(), allowBoundary); !invalidAnswer(err) || s.pending != nil {
			t.Fatal(spec, err)
		}
	}
}

func TestMultipleViewsOnePin(t *testing.T) {
	s, m := fixtureSession(t, "ZOOM 0,0 100,100 source; 800,800 999,999 destination", "red", "empty", "WAIT")
	s.experimentalTools = true
	tr, err := s.Next(context.Background(), allowBoundary)
	if err != nil || tr.Op != Wait || m.seq != 1 || !strings.Contains(m.prompts[3], "red") || !strings.Contains(m.prompts[3], "empty") || tr.Branches[1].Region.Min.X != 0 || tr.Branches[2].Region.Min.X != 800 {
		t.Fatal(tr, err)
	}
}
func TestBatchPreflightAndRevocation(t *testing.T) {
	for _, bad := range []string{"invalid"} {
		s, m := fixtureSession(t, "ZOOM 0,0 100,100 source;"+bad)
		s.experimentalTools = true
		if _, err := s.Next(context.Background(), allowBoundary); !invalidAnswer(err) || len(m.prompts) != 1 {
			t.Fatal(err)
		}
	}
	s, m := fixtureSession(t, "ZOOM 0,0 100,100 source; 800,800 999,999 destination", "red")
	s.experimentalTools = true
	_, err := s.Next(context.Background(), func(_ context.Context, stage Stage, _ *evidencereader.Sample, _ Proposal) error {
		if stage == Zoom && len(m.prompts) == 2 {
			return ErrSuperseded
		}
		return nil
	})
	if err != ErrSuperseded || s.pending != nil || len(m.prompts) != 2 {
		t.Fatal(err)
	}
}

func TestChainNativeQueries(t *testing.T) {
	if _, err := parseGrid("0,0 999,999 13x12 color", 1000, 500); err != nil {
		t.Fatal(err)
	}
	e, m, _ := episodeFixture(t, "GRID 0,0 999,999 1x1 icon", "star", "ZOOM "+strings.Repeat("0,0 1,1 x;", 8)+"0,0 1,1 x")
	e.session.experimentalTools = true
	e.session.gridEnabled = true
	for range 9 {
		m.answers = append(m.answers, "blue")
	}
	m.answers = append(m.answers, "CLICK CELL 1,1")
	tr, err := e.session.Next(context.Background(), allowBoundary)
	if err != nil || tr.Point != (Point{500, 250}) || !strings.Contains(tr.Reading, "star") || strings.Count(tr.Reading, "blue") != 9 {
		t.Fatal(err, tr.Reading)
	}
}

func TestLiveSessionUsesOnlyFullFrameCommands(t *testing.T) {
	for _, command := range []string{"ZOOM 0,0 999,999 title", "NEXT stage | done", "DETAIL DRAG AT 300,500 | AT 600,500", "REFINE item", "BASELINE source", "INSPECT destination"} {
		e, m, h := liveEpisodeFixture(t, "READY", "ready", command, "READY", "ready", "HANDOFF")
		e.config.Scope = DesktopScope()
		if err := e.run(context.Background()); err != nil || h.calls != 0 || len(m.prompts) != 6 || e.result.End != "handoff" || e.result.Progress != nil || len(e.result.ByStage) != 3 || e.result.ByStage[Decide].Requests != 2 {
			t.Fatal(command, err, e.result)
		}
		for _, token := range []string{"ZOOM", "NEXT", "DETAIL", "REFINE", "BASELINE", "INSPECT"} {
			if strings.Contains(m.prompts[2], token) {
				t.Fatal("disabled tool advertised", token)
			}
		}
	}
}
