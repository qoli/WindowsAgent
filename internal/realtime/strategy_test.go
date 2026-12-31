package realtime

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestRemovedDecisionIsRejected(t *testing.T) {
	for _, reply := range []string{"PIVOT", "pivot", "PIVOT target"} {
		if _, err := parseDecision(reply); err != ErrOutput {
			t.Fatal(reply, err)
		}
	}
	e, f, h := episodeFixture(t, "PIVOT", "HANDOFF")
	if err := e.run(context.Background()); err != nil || e.result.End != "handoff" || e.result.Discarded != 1 || e.result.Decisions != 1 || h.calls != 0 {
		t.Fatal(err, e.result)
	}
	for _, p := range f.prompts {
		if strings.Contains(p, "PIVOT") {
			t.Fatal(p)
		}
	}
}

func TestReceiptWindowAndEpoch(t *testing.T) {
	s, m := fixtureSession(t, "HANDOFF")
	s.previous.Epoch = 1
	s.stream = testCapacity{m}
	for i := range 18 {
		tr := Turn{Reading: fmt.Sprintf("%d %s", i, strings.Repeat("x", 600))}
		tr.Point = Point{400 + i%6, 140 + i%5}
		tr.Decision = Decision{Op: Click, Target: fmt.Sprintf("tab %d", i%2) + strings.Repeat("x", 600)}
		s.note(tr, acknowledged)
	}
	s.note(Turn{}, vetoed)
	s.note(Turn{}, waited)
	p, err := s.decisionPrompt("changed")
	if err != nil || !strings.Contains(p, "Last 16 acknowledged inputs: 8x CLICK") || !strings.Contains(p, "16 same gesture") || len(s.history) >= 18 {
		t.Fatal(err, p)
	}

	m.epoch = 2
	if _, err := s.Next(context.Background(), allowBoundary); err != nil || strings.Contains(m.prompts[0], "same gesture") || !strings.Contains(m.prompts[0], "tab 1") {
		t.Fatal(err, m.prompts)
	}
}

// Reproduce a long cluster with changing readings, two paraphrases and one
// outlying click. The next model decision still owns the outcome.
func TestRepeatedClicksRemainAdvisory(t *testing.T) {
	s, m := fixtureSession(t, "HANDOFF")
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
	if err != nil || tr.Op != Handoff || s.Handoff(tr.ID) != nil {
		t.Fatal(err, tr.Op)
	}
	p := m.prompts[0]
	if !strings.Contains(p, "12x CLICK") || !strings.Contains(p, "13 same gesture") || m.barriers != 0 {
		t.Fatal(p)
	}
}

func TestRepeatedTextRedaction(t *testing.T) {
	s, _ := fixtureSession(t)
	var tr Turn
	tr.Op, tr.Text, tr.Characters = Text, "sample", 6
	s.note(tr, acknowledged)
	s.note(tr, acknowledged)

	p, err := s.decisionPrompt("ready")
	if err != nil || strings.Contains(p, "sample") || !strings.Contains(p, "2x TEXT (6 characters)") {
		t.Fatal(err, p)
	}
}

func TestSingleReceiptDoesNotSuggestStalling(t *testing.T) {
	s, _ := fixtureSession(t)
	s.scope = Scope{Operations: []Operation{Click}, FullScreen: true}
	var tr Turn
	tr.Op, tr.Target, tr.Reading = Click, "numbered tab", "first panel"
	s.note(tr, acknowledged)
	p, err := s.decisionPrompt("different panel")
	if err != nil {
		t.Fatal(err)
	}
	_, tail, ok := strings.Cut(p, "Additional observations from this frame:")
	if !ok || strings.Contains(tail, "PIVOT") || strings.Contains(tail, "HANDOFF") ||
		strings.Contains(p, "same gesture") || strings.Contains(p, "1x CLICK") ||
		!strings.Contains(p, "numbered tab") {
		t.Fatal(p)
	}
}

func TestOnlyReportRepeatedDimensions(t *testing.T) {
	var m strategyMemory
	m.record(Decision{Op: Click, Target: "first"}, Point{100, 100})
	m.record(Decision{Op: Click, Target: "second"}, Point{300, 300})
	if p := m.prompt(); p != "" {
		t.Fatal(p)
	}
	m.record(Decision{Op: Click, Target: "other"}, Point{301, 299})
	if p := m.prompt(); !strings.Contains(p, "2 same gesture") || strings.Contains(p, "1x CLICK") {
		t.Fatal(p)
	}
	m.record(Decision{Op: Click, Target: "second"}, Point{600, 600})
	if p := m.prompt(); !strings.Contains(p, "2x CLICK") || strings.Contains(p, "same gesture") {
		t.Fatal(p)
	}
}
