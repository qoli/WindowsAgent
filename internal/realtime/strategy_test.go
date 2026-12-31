package realtime

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestModelChoosesPivotAfterChangingReadings(t *testing.T) {
	e, f, h := episodeFixture(t, "first", "CLICK old tab", "500,500", "reworded", "CLICK old tab", "504,501", "different", "PIVOT", "other route", "CLICK menu", "600,600", "ready", "DONE")
	if err := e.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := e.result
	if a.Decisions != 5 || a.Pivots != 1 || a.Waits != 0 || a.Inputs != 3 || a.Receipts != 3 || h.calls != 3 || f.barriers != 4 || a.End != "model_done" || f.condition != e.config.Task.Condition {
		t.Fatal(a)
	}
	if len(f.prompts) != 13 || !strings.Contains(f.prompts[7], "2x CLICK") || !strings.Contains(f.prompts[7], "2 same gesture") || !strings.Contains(f.prompts[9], "Before pivot") || !strings.Contains(f.prompts[9], e.config.Task.Goal) || !strings.Contains(f.prompts[12], "Last 1 acknowledged") {
		t.Fatal(f.prompts)
	}
	if f.prompts[8] != f.prompts[0] || f.prompts[10] != locatePrompt("menu") {
		t.Fatal("history leaked into read or locate")
	}
}

func TestPivotConsumesDecisionWithoutInput(t *testing.T) {
	e, f, h := episodeFixture(t, "initial", "PIVOT", "again", "PIVOT")
	e.config.Limits.Actions = 0
	e.config.Limits.Decisions = 2
	if err := e.run(context.Background()); err != nil || e.result.End != "decision_budget" || e.result.Pivots != 2 || e.result.Inputs != 0 || h.calls != 0 || f.barriers != 2 || e.result.Proof != nil || !strings.Contains(f.prompts[1], "PIVOT") {
		t.Fatal(err, e.result)
	}
	for _, bad := range []string{"PIVOT target", "PIVOT\nCLICK x"} {
		if _, err := parseDecision(bad); err != ErrOutput {
			t.Fatal(bad, err)
		}
	}
	c := fixtureConfig()
	c.Scope.Operations = append(c.Scope.Operations, Pivot)
	if c.Validate() == nil {
		t.Fatal("pivot cannot be an input grant")
	}
}

func TestReceiptWindowAndEpoch(t *testing.T) {
	s, m := fixtureSession(t, "new", "HANDOFF")
	s.previous.Epoch = 1
	s.stream = testCapacity{m}
	for i := range 18 {
		tr := Turn{Reading: fmt.Sprintf("%d %s", i, strings.Repeat("x", 600))}
		tr.Point = Point{400 + i%6, 140 + i%5}
		tr.Decision = Decision{Op: Click, Target: fmt.Sprintf("tab %d", i%2)}
		s.note(tr, acknowledged)
	}
	s.note(Turn{}, vetoed)
	s.note(Turn{}, waited)
	p, err := s.decisionPrompt("changed")
	if err != nil || !strings.Contains(p, "Last 16 acknowledged inputs: 8x CLICK") || !strings.Contains(p, "16 same gesture") || len(s.history) >= 18 {
		t.Fatal(err, p)
	}
	s.strategy.pivot(1)
	m.epoch = 2
	if _, err := s.Next(context.Background(), allowBoundary); err != nil || strings.Contains(m.prompts[1], "same gesture") || !strings.Contains(m.prompts[1], "tab 1") {
		t.Fatal(err, m.prompts)
	}
}

// Reproduce a long cluster with changing readings, two paraphrases and one
// outlying click. The next model decision still owns the outcome.
func TestRepeatedClicksDoNotForcePivot(t *testing.T) {
	s, m := fixtureSession(t, "another reading", "HANDOFF")
	s.previous.Epoch = m.epoch
	for i := range 14 {
		var tr Turn
		tr.Reading = fmt.Sprintf("panel %d", i)
		tr.Op, tr.Target = Click, "third tab"
		if i == 1 || i == 9 {
			tr.Target = "tab three"
		}
		tr.Point = Point{500 + i%5, 200 + i%3}
		if i == 0 {
			tr.Point.X += 25
		}
		s.note(tr, acknowledged)
	}
	tr, err := s.Next(context.Background(), allowBoundary)
	if err != nil || tr.Op != Handoff || s.Pivot(tr.ID) != ErrPending || s.Handoff(tr.ID) != nil {
		t.Fatal(err, tr.Op)
	}
	p := m.prompts[1]
	if !strings.Contains(p, "12x CLICK") || !strings.Contains(p, "13 same gesture") || m.barriers != 0 {
		t.Fatal(p)
	}
}

func TestPivotPreservesTextRedaction(t *testing.T) {
	s, _ := fixtureSession(t)
	var tr Turn
	tr.Op, tr.Text, tr.Characters = Text, "sample", 6
	s.note(tr, acknowledged)
	s.turns = 2
	s.strategy.pivot(1)
	p, err := s.decisionPrompt("ready")
	if err != nil || strings.Contains(p, "sample") || !strings.Contains(p, "TEXT (6 characters)") {
		t.Fatal(err, p)
	}
}
