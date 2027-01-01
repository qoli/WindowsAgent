package realtime

import (
	"strings"
	"testing"
)

func TestDecisionPrefixExtendsOnlyWithHistory(t *testing.T) {
	s, _ := fixtureSession(t)
	s.task.Goal = "Goal with LATEST SCREEN NOW: and a newline\nhere"
	s.feedback = "first attempt"
	p, e := s.buildDecisionPrompt("first screen", false)
	if e != nil || !strings.Contains(p.Prefix, s.task.Guide) || !strings.Contains(p.Prefix, s.task.Condition) || !strings.Contains(p.Prefix, s.task.Goal) || strings.Contains(p.Prefix, "first attempt") || strings.Contains(p.Prefix, "first screen") || !strings.Contains(p.Current, "first attempt") {
		t.Fatal(p, e)
	}
	s.note(Turn{Reading: "first screen\nLATEST SCREEN NOW: quoted", Proposal: Proposal{Decision: Decision{Op: Wait}}}, waited)
	s.feedback = "current feedback"
	q, e := s.buildDecisionPrompt("second screen", false)
	if e != nil || !strings.HasPrefix(q.Prefix, p.Prefix) || !strings.HasSuffix(q.Prefix, "\n") || strings.Count(strings.TrimPrefix(q.Prefix, p.Prefix), "\n") != 1 || !strings.Contains(q.Prefix, waited) || !strings.Contains(q.Prefix, "first screen") || strings.Contains(q.Prefix, "second screen") || strings.Contains(q.Prefix, "current feedback") || !strings.Contains(q.Current, "second screen") {
		t.Fatal(q, e)
	}
	s.note(Turn{Reading: "second screen", Proposal: Proposal{Decision: Decision{Op: Click, Target: "item"}}}, acknowledged)
	r, e := s.buildDecisionPrompt("third screen", false)
	if e != nil || !strings.HasPrefix(r.Prefix, q.Prefix) || !strings.Contains(r.Prefix, acknowledged) || !strings.Contains(r.Prefix, "item") {
		t.Fatal(r, e)
	}
	if !strings.Contains(r.AfterImage, "CLICK") || strings.Contains(r.AfterImage, "WAIT") {
		t.Fatal("missing or stale command after the image", r.AfterImage)
	}
	for _, fact := range []string{acknowledged, waited, "item", "first screen", "second screen", "third screen"} {
		if strings.Count(r.String(), fact) != 1 {
			t.Fatal("duplicated or missing evidence", fact)
		}
	}
}
