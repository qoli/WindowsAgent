package realtime

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestMoveExplicitGrant(t *testing.T) {
	for _, tc := range []struct {
		grant Operation
		point string
		calls int
	}{{Move, "300,500", 1}, {Click, "300,500", 0}, {Move, "0,0", 0}} {
		e, m, h := episodeFixture(t, "MOVE blank margin", tc.point, "DONE")
		e.config.Scope.Operations = []Operation{tc.grant}
		if err := e.config.Validate(); err != nil {
			t.Fatal(err)
		}
		if err := e.run(context.Background()); err != nil || h.calls != tc.calls || e.result.Receipts != tc.calls || strings.Contains(m.prompts[0], movePolicy) != (tc.grant == Move) {
			t.Fatal(err, e.result, m.prompts)
		}
	}
}

func TestGridDragClearHoverAndReview(t *testing.T) {
	e, m, h := episodeFixture(t,
		"GRID 0,0 959,959 12x12 color", "blue", "empty", "DETAIL DRAG CELL 1,1 | CELL 12,12", "blue", "empty",
		"empty", "tooltip obscures destination", "MOVE margin", "500,500",
		"ZOOM 0,0 79,79 source; 880,880 959,959 destination", "empty", "blue", "NEXT review | moved blue",
		"DONE")
	e.session.gridEnabled = true
	e.session.experimentalTools = true
	e.config.Scope = Scope{Operations: []Operation{Move, Drag}, FullScreen: true}
	m.pixels[4*499*1000] = 0
	m.digest = fmt.Sprintf("%x", sha256.Sum256(m.pixels))
	if err := e.run(context.Background()); err != nil || h.calls != 2 || e.result.Receipts != 2 || e.result.Decisions != 4 || e.result.Progress == nil || e.result.Proof == nil || e.result.ByStage[Zoom].Requests != 4 || e.result.ByStage[Inspect].Requests != 2 {
		t.Fatal(err, e.result, m.prompts)
	}
}
