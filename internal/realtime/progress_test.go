package realtime

import (
	"context"
	"strings"
	"testing"
)

func TestProgressIndependentOfHistory(t *testing.T) {
	s, m := fixtureSession(t, "NEXT compare | opened panel", "NEXT review | opened and compared")
	s.experimentalTools = true
	ctx := context.Background()
	tr, err := s.Next(ctx, allowBoundary)
	if err != nil || s.Advance(tr.ID) != nil {
		t.Fatal(err)
	}
	m.epoch++
	s.history = nil
	tr, err = s.Next(ctx, allowBoundary)
	if err != nil || !strings.Contains(m.prompts[1], "opened panel") || strings.Contains(m.prompts[0], "opened panel") || s.Advance(tr.ID) != nil || s.progress.Current != "review" {
		t.Fatal(err, m.prompts)
	}
}

func TestProgressNotProof(t *testing.T) {
	e, _, h := episodeFixture(t, "NEXT verify | all complete", "HANDOFF")
	e.session.experimentalTools = true
	if err := e.run(context.Background()); err != nil || e.result.Decisions != 2 || e.result.End != "handoff" || e.result.Progress == nil || e.result.Accepted || h.calls != 0 || e.result.Waits != 0 {
		t.Fatal(err, e.result)
	}
	for _, bad := range []string{"NEXT", "NEXT | past", "NEXT task |", "NEXT one | two | three"} {
		if _, err := parseModelCommand(bad, true); err != ErrOutput {
			t.Fatal(bad)
		}
	}
}

func TestProgressAndHandoffReason(t *testing.T) {
	if _, err := parseModelCommand("NEXT "+strings.Repeat("a", 121)+" | "+strings.Repeat("b", 401), true); err != nil {
		t.Fatal(err)
	}
	if d, err := parseDecision("HANDOFF destination obscured"); err != nil || d.Reason != "destination obscured" {
		t.Fatal(err, d)
	}
}
