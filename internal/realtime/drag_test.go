package realtime

import (
	"context"
	"image"
	"strings"
	"testing"
)

func TestDragDetail(t *testing.T) {
	ctx := context.Background()
	s, m := fixtureSession(t, "panel", "DRAG blue tile | empty slot", "0,0", "999,999", "500,500", "500,500", "blue at source", "slot empty", "source now empty", "tile in slot", "panel finished", "DONE")
	s.scope = DesktopScope()
	s.detail = true
	tr, err := s.Next(ctx, allowBoundary)
	if err != nil || tr.Op != Drag || tr.Coarse == nil || *tr.Coarse != (Point{}) || tr.CoarseTo == nil || *tr.CoarseTo != (Point{999, 499}) || tr.Point != (Point{320, 180}) || tr.To != (Point{680, 320}) {
		t.Fatal(tr, err)
	}
	for i, target := range []string{"blue tile", "empty slot", "blue tile", "empty slot"} {
		if m.prompts[2+i] != locatePrompt(target) {
			t.Fatal(m.prompts)
		}
	}
	if !strings.Contains(m.prompts[1], dragPolicy) {
		t.Fatal(m.prompts[1])
	}
	call, err := s.Send(ctx, tr.ID, m.sample(tr.Frame.Sequence), successful, recorded)
	if err != nil || call.Point != tr.Point || call.To != tr.To {
		t.Fatal(call, err)
	}
	if _, err = s.Receive(); err != nil {
		t.Fatal(err)
	}
	next, err := s.Next(ctx, allowBoundary)
	if err != nil || next.Inspects != tr.ID || next.Frame.Sequence <= call.Guard.Sequence || next.Op != Done || next.Branches[0].Region.Min != image.Pt(0, 0) || next.Branches[1].Region.Min != image.Pt(360, 140) || !strings.Contains(next.Reading, "source now empty") || !strings.Contains(m.prompts[8], "blue at source") || !strings.Contains(m.prompts[9], "slot empty") || !strings.Contains(next.Reading, "tile in slot") {
		t.Fatal(next, err)
	}
}

func TestDragEpisode(t *testing.T) {
	for _, tc := range []struct {
		name, from, to string
		op             Operation
		want           int
	}{
		{"one gesture", "300,500", "600,500", Drag, 1},
		{"source outside", "0,0", "600,500", Drag, 0},
		{"destination outside", "300,500", "999,999", Drag, 0},
		{"same pixel", "300,500", "300,500", Drag, 0},
		{"click only", "300,500", "600,500", Click, 0},
		{"missing destination", "300,500", "unknown", Drag, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answers := []string{"ready", "DRAG tile | slot", tc.from, tc.to}
			if tc.want == 1 {
				answers = append(answers, "tile", "empty", "empty", "tile")
			}
			e, _, h := episodeFixture(t, append(answers, "result", "DONE")...)
			e.config.Scope.Operations = []Operation{tc.op}
			if err := e.config.Validate(); err != nil {
				t.Fatal(err)
			}
			if err := e.run(context.Background()); err != nil || h.calls != tc.want || h.preflight != tc.want || e.result.Receipts != tc.want || e.result.Inputs != tc.want {
				t.Fatal(err, h, e.result)
			}
		})
	}
}
func TestMalformedDrag(t *testing.T) {
	for _, text := range []string{"DRAG tile", "DRAG | slot", "DRAG tile | ", "DRAG tile | slot | next", "DRAG tile | slot\nCLICK other", "CLICK tile | slot"} {
		if _, err := parseDecision(text); err == nil {
			t.Fatal(text)
		}
	}
}

func TestDragReceiptDoesNotProveMove(t *testing.T) {
	e, m, h := episodeFixture(t, "ready", "DRAG tile | slot", "300,500", "600,500", "tile", "empty", "tile still present", "slot still empty", "panel", "HANDOFF")
	e.config.Scope.Operations = []Operation{Drag}
	if err := e.run(context.Background()); err != nil || h.calls != 1 || e.result.Receipts != 1 || e.result.End != "handoff" || e.result.Proof != nil || e.result.ByStage[Baseline].Requests != 2 || e.result.ByStage[Inspect].Requests != 2 || !strings.Contains(m.prompts[9], "tile still present") || !strings.Contains(m.prompts[9], "slot still empty") {
		t.Fatal(err, e.result)
	}
}
