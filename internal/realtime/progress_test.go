package realtime

import (
	"context"
	"strings"
	"testing"
)

func TestProgressIndependentOfHistory(t *testing.T) {
	s, m := fixtureSession(t, "panel", "NEXT compare | opened panel", "new window", "NEXT review | opened and compared")
	ctx := context.Background()
	tr, err := s.Next(ctx, allowBoundary)
	if err != nil || s.Advance(tr.ID) != nil {
		t.Fatal(err)
	}
	m.epoch++
	s.history = nil
	tr, err = s.Next(ctx, allowBoundary)
	if err != nil || !strings.Contains(m.prompts[3], "opened panel") || strings.Contains(m.prompts[2], "opened panel") || s.Advance(tr.ID) != nil || s.progress.Current != "review" {
		t.Fatal(err, m.prompts)
	}
}

func TestProgressNotProof(t *testing.T) {
	e, _, h := episodeFixture(t, "panel", "NEXT verify | all complete", "panel", "HANDOFF")
	if err := e.run(context.Background()); err != nil || e.result.Decisions != 2 || e.result.End != "handoff" || e.result.Progress == nil || e.result.Accepted || h.calls != 0 || e.result.Waits != 0 {
		t.Fatal(err, e.result)
	}
	for _, bad := range []string{"NEXT", "NEXT | past", "NEXT task |", "NEXT one | two | three", "NEXT stage | " + strings.Repeat("x", 401)} {
		if _, err := parseDecision(bad); err != ErrOutput {
			t.Fatal(bad)
		}
	}
}
