package realtime

import (
	"context"
	"image"
	"strings"
	"testing"
)

func TestZoomBeforeChoice(t *testing.T) {
	e, m, h := episodeFixture(t, "panel", "ZOOM 100,0 299,999 read label", "READY", "DONE")
	if err := e.run(context.Background()); err != nil || h.calls != 0 || e.result.Decisions != 1 || e.result.ByStage[Zoom].Requests != 1 || !strings.Contains(m.prompts[3], "READY") || strings.Contains(m.prompts[3], zoomPolicy) {
		t.Fatal(err, e.result, m.prompts)
	}
	v, err := parseView("100,0 299,999 read label", 1000, 500)
	if err != nil || v.region != image.Rect(100, 0, 300, 500) {
		t.Fatal(v, err)
	}
}
func TestZoomInvalid(t *testing.T) {
	for _, spec := range []string{"100,0 0,100 reversed", "0,0 1000,1 outside", "0,0 999,999", "0,0 2,2 read\nCLICK x"} {
		s, _ := fixtureSession(t, "screen", "ZOOM "+spec)
		if _, err := s.Next(context.Background(), allowBoundary); !invalidAnswer(err) || s.pending != nil {
			t.Fatal(spec, err)
		}
	}
}
