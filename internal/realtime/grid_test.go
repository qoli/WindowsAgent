package realtime

import (
	"context"
	"strings"
	"testing"
)

func TestGridNativeCells(t *testing.T) {
	e, m, _ := episodeFixture(t, "GRID 0,0 959,959 12x12 color", "blue", "empty", "DRAG CELL 1,1 | CELL 12,12")
	m.pixels[4*499*1000] = 0
	e.session.gridEnabled = true
	e.session.experimentalTools = true
	tr, err := e.session.Next(context.Background(), allowBoundary)
	if err != nil || tr.Point != (Point{40, 20}) || tr.To != (Point{920, 460}) || len(tr.Grid.Branches) != 144 || len(tr.Branches) != 4 || !strings.Contains(m.prompts[3], "blue") || strings.Count(tr.Reading, "empty") != 143 {
		t.Fatal(tr, err)
	}
}
func TestGridRejectsBadAddress(t *testing.T) {
	for _, spec := range []string{"0,0 999,999 501x13 color", "0,0 0,0 2x1 color", "0,0 9,9 0x2 color"} {
		if _, err := parseGrid(spec, 1000, 500); err == nil {
			t.Fatal(spec)
		}
	}
	g, _ := parseGrid("0,0 999,999 2x2 label", 1000, 500)
	for _, target := range []string{"CELL 0,1", "CELL 1,3", "CELL 2,2 extra"} {
		if _, _, err := g.resolve(target); err == nil {
			t.Fatal(target)
		}
	}
	s, _ := fixtureSession(t, "CLICK CELL 1,1")
	if _, err := s.Next(context.Background(), allowBoundary); err != ErrPoint {
		t.Fatal(err)
	}
}

func TestLiveGridDisabled(t *testing.T) {
	for _, command := range []string{"GRID 9,117 337,699 12x12 question", "grid 0,0 999,999 1x1 color", "DRAG CELL 1,2 | CELL 9,8"} {
		e, m, h := liveEpisodeFixture(t, "READY", "ready", command, "READY", "ready", "HANDOFF")
		e.config.Scope = DesktopScope()
		if err := e.run(context.Background()); err != nil || h.calls != 0 || e.result.ByStage[Zoom].Requests != 0 || len(m.prompts) != 6 || e.result.End != "handoff" {
			t.Fatal(command, err, e.result)
		}
		for _, p := range m.prompts {
			if strings.Contains(p, gridPolicy) || strings.Contains(p, cellPolicy) {
				t.Fatal("disabled tool advertised")
			}
		}
	}
}
