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
		if _, err := s.Next(context.Background(), allowBoundary); !invalidAnswer(err) || s.pending != nil {
			t.Fatal(spec, err)
		}
	}
}

func TestMultipleViewsOnePin(t *testing.T) {
	s, m := fixtureSession(t, "ZOOM 0,0 100,100 source; 800,800 999,999 destination", "red", "empty", "WAIT")
	tr, err := s.Next(context.Background(), allowBoundary)
	if err != nil || tr.Op != Wait || m.seq != 1 || !strings.Contains(m.prompts[3], "red") || !strings.Contains(m.prompts[3], "empty") || tr.Branches[1].Region.Min.X != 0 || tr.Branches[2].Region.Min.X != 800 {
		t.Fatal(tr, err)
	}
}
func TestBatchPreflightAndRevocation(t *testing.T) {
	for _, bad := range []string{"invalid"} {
		s, m := fixtureSession(t, "ZOOM 0,0 100,100 source;"+bad)
		if _, err := s.Next(context.Background(), allowBoundary); !invalidAnswer(err) || len(m.prompts) != 1 {
			t.Fatal(err)
		}
	}
	s, m := fixtureSession(t, "ZOOM 0,0 100,100 source; 800,800 999,999 destination", "red")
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
