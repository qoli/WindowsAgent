package realtime

import (
	"context"
	"strings"
	"testing"
)

func TestLiveRejectsRetiredTools(t *testing.T) {
	for _, command := range []string{
		"GRID 0,0 999,999 1x1 color",
		"grid 0,0 999,999 1x1 color",
		"DRAG CELL 1,2 | CELL 9,8",
		"CLICK CELL 1,2",
		"PROOF",
		"ZOOM 0,0 999,999 title",
		"NEXT stage | done",
		"DETAIL DRAG AT 300,500 | AT 600,500",
		"REFINE item",
		"BASELINE source",
		"INSPECT destination",
	} {
		if _, err := (DecisionPreview{}).Parse(command); err == nil {
			t.Fatal("preview accepted retired command", command)
		}
		e, m, h := liveEpisodeFixture(t, "READY", "ready", command, "READY", "ready", "HANDOFF")
		e.config.Scope = DesktopScope()
		if err := e.run(context.Background()); err != nil || h.calls != 0 || h.preflight != 0 ||
			e.result.End != "handoff" || e.result.Discarded != 1 || m.barriers != 1 ||
			len(m.prompts) != 6 || len(e.result.ByStage) != 3 || e.result.ByStage[Decide].Requests != 2 {
			t.Fatal(command, err, e.result)
		}
		for _, token := range []string{"GRID", "CELL", "PROOF", "ZOOM", "NEXT", "DETAIL", "REFINE", "BASELINE", "INSPECT"} {
			if strings.Contains(m.prompts[2], token) {
				t.Fatal("retired tool advertised", token)
			}
		}
	}
}

func TestRetiredNamesRemainLiteralContent(t *testing.T) {
	for _, command := range []string{`TEXT "NEXT GRID CELL PROOF"`, "CLICK Zoom button", "DRAG source | next cell"} {
		if _, err := parseDecision(command); err != nil {
			t.Fatal(command, err)
		}
	}
}
