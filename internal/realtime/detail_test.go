package realtime

import (
	"context"
	"github.com/qoli/WindowsAgent/internal/qwen4"
	"image"
	"strings"
	"testing"
)

func (m *synthetic) AskRegion(ctx context.Context, r image.Rectangle, prompt string, limit int) (qwen4.Result, error) {
	a, e := m.Ask(ctx, prompt, limit)
	if e == nil {
		a.Frame.Width, a.Frame.Height = r.Dx(), r.Dy()
		a.Frame.Handle += "-detail"
		a.Frame.Digest = "crop"
	}
	return a, e
}
func TestPointerDetailReceipt(t *testing.T) {
	ctx := context.Background()
	s, m := fixtureSession(t, "DETAIL CLICK item", "999,999", "[0,0]", "highlighted item", "WAIT")
	s.experimentalTools = true
	tr, e := s.Next(ctx, allowBoundary)
	if e != nil || tr.Coarse == nil || *tr.Coarse != (Point{999, 499}) || tr.Point != (Point{360, 140}) || len(tr.Branches) != 3 || tr.Branches[2].Stage != Refine {
		t.Fatalf("%+v %v", tr, e)
	}
	if !strings.Contains(m.prompts[2], m.prompts[1]) {
		t.Fatal("changed target")
	}
	call, e := s.Send(ctx, tr.ID, m.sample(tr.Frame.Sequence), successful, recorded)
	if e != nil || call.Point != tr.Point {
		t.Fatal(call, e)
	}
	if _, e = s.Receive(); e != nil {
		t.Fatal(e)
	}
	next, e := s.Next(ctx, allowBoundary)
	if e != nil || next.Inspects != tr.ID || next.Frame.Sequence <= call.Guard.Sequence || next.Branches[0].Stage != Inspect || *next.Branches[0].Region != image.Rect(40, 0, 680, 360) || !strings.Contains(m.prompts[4], "highlighted item") || strings.Contains(m.prompts[3], "highlighted item") {
		t.Fatal(next, e)
	}
}
func TestDetailNoFallback(t *testing.T) {
	s, _ := fixtureSession(t, "DETAIL CLICK item", "20,30", "bad")
	s.experimentalTools = true
	if _, err := s.Next(context.Background(), allowBoundary); err != ErrPoint || s.pending != nil {
		t.Fatal(err)
	}
}
func TestDetailEpochAndVeto(t *testing.T) {
	for _, veto := range []bool{true, false} {
		s, m := fixtureSession(t, "DETAIL CLICK item", "0,0", "999,999", "WAIT")
		s.experimentalTools = true
		ctx := context.Background()
		tr, e := s.Next(ctx, allowBoundary)
		if e != nil || tr.Point != (Point{639, 359}) {
			t.Fatal(tr, e)
		}
		if veto {
			e = s.Veto(tr.ID)
		} else {
			_, e = s.Send(ctx, tr.ID, m.sample(tr.Frame.Sequence), successful, recorded)
			if e == nil {
				_, e = s.Receive()
			}
			m.epoch++
		}
		if e != nil {
			t.Fatal(e)
		}
		n, e := s.Next(ctx, allowBoundary)
		if e != nil || n.Inspects != "" || n.Op != Wait {
			t.Fatal(n, e)
		}
	}
}

func TestDetailEpisodeChecksFinalPointAndProof(t *testing.T) {
	// Both coarse points fall inside the grant. The first refined point
	// falls outside it, so only the second click can receive an inspection.
	e, _, host := episodeFixture(t, "DETAIL CLICK label", "500,500", "0,0", "DETAIL RIGHT label", "500,500", "500,500", "selected label", "DONE")
	e.session.experimentalTools = true
	if err := e.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := e.result
	if host.calls != 1 || a.Vetoes != 1 || a.Receipts != 1 || a.ByStage[Inspect].Requests != 1 || a.ByStage[Refine].Requests != 2 || a.Proof == nil || a.Proof.Verdict != "YES" {
		t.Fatalf("%+v", a)
	}
}
