package realtime

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/qwen4"
)

func TestStabilityWaitEndsTurnAndStartsFresh(t *testing.T) {
	e, m, h := liveEpisodeFixture(t, "WAIT", "READY", "visible", "DONE")
	if err := e.run(context.Background()); err != nil {
		t.Fatal(err)
	}
	a := e.result
	if a.Waits != 1 || a.Decisions != 2 || a.Inputs != 0 || a.Receipts != 0 || a.Discarded != 0 ||
		a.End != "model_done" || h.calls != 0 || h.preflight != 0 || m.barriers != 1 || m.current.Sequence != 8 || len(m.windows) != 2 || m.windows[1][0].Sequence != 5 ||
		a.ByStage[Stability].Requests != 2 || a.ByStage[Observe].Requests != 1 || a.ByStage[Decide].Requests != 1 ||
		a.TokenBudget.Requests != 4 || len(m.prompts) != 4 {
		t.Fatalf("unexpected early wait lifecycle: %+v", a)
	}
	if m.prompts[0] != m.prompts[1] || strings.Contains(m.prompts[0], fixtureTask.Goal) ||
		m.prompts[2] != observePrompt(fixtureTask.Guide) || !strings.Contains(m.prompts[3], waited) ||
		strings.Contains(m.prompts[3], `"observed":`) {
		t.Fatal(m.prompts)
	}
}

func TestStabilityWaitHonorsDecisionBudget(t *testing.T) {
	e, m, h := liveEpisodeFixture(t, "WAIT")
	e.config.Limits.Decisions = 1
	if err := e.run(context.Background()); err != nil || e.result.End != "decision_budget" ||
		e.result.Decisions != 1 || e.result.Waits != 1 || len(m.prompts) != 1 || h.preflight != 0 ||
		len(e.result.ByStage) != 1 || m.barriers != 1 || e.session.pending != nil {
		t.Fatal(err, e.result)
	}
}

func TestStabilityOutputIsNotACommand(t *testing.T) {
	for _, bad := range []string{"CLICK button", "DONE", "WAIT\nREADY", "WAIT\nThe layout is changing.", "NOT READY"} {
		e, m, h := liveEpisodeFixture(t, bad, "READY", "new reading", "HANDOFF")
		if err := e.run(context.Background()); err != nil || e.result.Discarded != 1 || e.result.Decisions != 1 ||
			e.result.Waits != 0 || m.barriers != 1 || e.result.End != "handoff" || h.preflight != 0 ||
			len(m.prompts) != 4 || !strings.Contains(m.prompts[3], "stability returned") {
			t.Fatal(bad, err, e.result)
		}
	}
}

func TestStabilityIsModelOwnedDespiteMotion(t *testing.T) {
	e, m, _ := liveEpisodeFixture(t, "READY", "visible", "CLICK item", "500,500")
	// Latest supplies a dark baseline, Begin supplies the bright current frame.
	m.nextPixels = make([]byte, len(m.pixels))
	tr, err := e.session.Next(context.Background(), allowBoundary)
	if err != nil || tr.Op != Click || len(tr.StabilityFrames) != 4 || len(m.windows) != 1 ||
		tr.Frame.Sequence != 4 || len(tr.Branches) != 4 || m.windows[0][3] != tr.Sample ||
		m.windows[0][0].SHA256 == tr.Frame.Digest || m.prompts[0] != stabilityPrompt(fixtureTask.Guide) ||
		m.prompts[1] != observePrompt(fixtureTask.Guide) {
		t.Fatal(err, tr.StabilityFrames, m.prompts)
	}
	for i, p := range m.windows[0] {
		if p.Sequence != uint64(i+1) || tr.StabilityFrames[i] != reference(p.Header) {
			t.Fatal(i, tr.StabilityFrames)
		}
	}
}

func TestStabilityRejectsMixedBindingsBeforeInference(t *testing.T) {
	e, m, _ := liveEpisodeFixture(t, "READY")
	m.identity = func(p *evidencereader.Sample) {
		if p.Sequence == 3 {
			p.Invalid = make(chan struct{})
		}
	}
	_, err := e.session.Next(context.Background(), allowBoundary)
	if !errors.Is(err, ErrSuperseded) || len(m.prompts) != 0 || e.session.pending != nil {
		t.Fatal(err, m.prompts)
	}
}

func TestStabilityRevocationStopsBeforeObserve(t *testing.T) {
	e, m, _ := liveEpisodeFixture(t, "READY")
	turn, err := e.session.Next(context.Background(), func(_ context.Context, stage Stage, _ *evidencereader.Sample, _ Proposal) error {
		if stage != Stability {
			t.Fatal(stage)
		}
		close(m.invalid)
		return nil
	})
	if err == nil || !errors.Is(err, qwen4.ErrChanged) || len(turn.Branches) != 1 || turn.Reading != "" || e.session.pending != nil {
		t.Fatal(err, turn.Branches)
	}
}
