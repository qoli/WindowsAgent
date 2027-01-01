package realtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInspectorIntermediateDecision(t *testing.T) {
	for _, request := range []string{"GRID 0,0 999,999 1x1 color", "ZOOM 0,0 999,999 color"} {
		e, _, _ := episodeFixture(t, request, "red", "WAIT")
		e.session.experimentalTools = true
		e.session.gridEnabled = true
		s := e.session
		turn, err := s.Next(context.Background(), allowBoundary)
		if err != nil || len(turn.Branches) != 3 || turn.Branches[0].Answer.Text != request || turn.Branches[2].Answer.Text != "WAIT" {
			t.Fatalf("missing view decision %q: %v", request, err)
		}
	}
	for _, request := range []string{"GRID invalid", "ZOOM 0,0 999,999 color;invalid", "TEXT"} {
		s, _ := fixtureSession(t, request)
		s.experimentalTools = true
		turn, err := s.Next(context.Background(), allowBoundary)
		if err == nil || len(turn.Branches) != 1 || turn.Branches[0].Answer.Text != "" {
			t.Fatalf("invalid request exposed: %q", request)
		}
	}
}

func TestInspectorProgressBeforeTurn(t *testing.T) {
	e, _, _ := episodeFixture(t, "ZOOM 0,0 999,999 color", "blue", "WAIT")
	e.session.experimentalTools = true
	e.session.journal = e.log
	turn, err := e.session.Next(context.Background(), allowBoundary)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.log.root, "pixels", turn.Frame.Digest+".png")); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(e.log.root, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 3 {
		t.Fatal(len(lines))
	}
	for i, want := range []string{"", "ZOOM 0,0 999,999 color", "blue"} {
		var r struct {
			Event string
			Data  struct {
				Previous Inference
				Source   struct{ Width int }
			}
		}
		if err := json.Unmarshal([]byte(lines[i]), &r); err != nil || r.Event != "inference.start" || r.Data.Previous.Answer.Text != want || i == 0 && r.Data.Source.Width == 0 {
			t.Fatal(i, err, r)
		}
	}
}

func TestInspectorRejectedDecision(t *testing.T) {
	for _, tc := range []struct {
		raw    string
		redact bool
	}{
		{"  DRAG source only\n", false},
		{"WAIT\ntExT \"private-value\"", true},
		{"TEXT \"private-value", true},
	} {
		e, _, _ := episodeFixture(t, tc.raw)
		e.session.journal = e.log
		turn, err := e.session.Next(context.Background(), allowBoundary)
		if err != ErrOutput || len(turn.Budgets) != 1 || len(turn.Branches) != 1 || turn.Branches[0].Answer.Text != "" {
			t.Fatalf("unexpected decision: %v", err)
		}
		b := turn.Budgets[0]
		data, err := json.Marshal(turn)
		if err != nil || strings.Contains(string(data), "private-value") || b.ResponseRedacted != tc.redact || (tc.redact && b.RejectedResponse != "") || (!tc.redact && b.RejectedResponse != tc.raw) {
			t.Fatal("incorrect rejected response retention")
		}
	}
}
