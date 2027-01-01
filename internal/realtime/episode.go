package realtime

import (
	"context"
	"errors"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/qwen4"
)

var errProofReply = errors.New("REALTIME_INVALID_PROOF_REPLY")
var errNoInputs = errors.New("REALTIME_OBSERVE_ONLY")

type BudgetCounts struct {
	Requests    int `json:"requests"`
	Truncations int `json:"truncations"`
}

func (c *BudgetCounts) add(b TokenBudget) {
	c.Requests++
	if b.Truncated {
		c.Truncations++
	}
}

type Assessment struct {
	Progress    *Progress                `json:"progress,omitempty"`
	TokenBudget BudgetCounts             `json:"tokenBudget"`
	ByStage     map[Stage]BudgetCounts   `json:"tokenBudgetByStage"`
	End         string                   `json:"end"`
	Accepted    bool                     `json:"accepted"`
	Error       string                   `json:"error,omitempty"`
	Decisions   int                      `json:"decisions"`
	Inputs      int                      `json:"inputs"`
	Receipts    int                      `json:"receipts"`
	Waits       int                      `json:"waits"`
	Vetoes      int                      `json:"vetoes"`
	Discarded   int                      `json:"discarded"`
	StartupMS   float64                  `json:"startupMs"`
	ElapsedMS   float64                  `json:"elapsedMs"`
	Proof       *qwen4.Result            `json:"proof,omitempty"`
	Feed        evidencereader.FeedStats `json:"feed"`
}

type liveStream interface {
	Stream
	Refresh(context.Context, uint64) (*evidencereader.Sample, error)
}

type host interface {
	Preflight(context.Context, evidencepull.Header, Operation) error
	Dispatch(context.Context, evidencepull.Header, Call, func(Submission) error) (Receipt, error)
}

type episode struct {
	config  Config
	session *Session
	stream  liveStream
	host    host
	log     *Journal
	result  *Assessment
}

func (e *episode) check(ctx context.Context) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	return e.log.checkStop()
}

func (e *episode) checkFrame(p *evidencereader.Sample) error {
	select {
	case <-p.Invalid:
		return ErrSuperseded
	default:
		return nil
	}
}

func (e *episode) boundary(ctx context.Context, stage Stage, p *evidencereader.Sample, a Proposal) error {
	if err := e.check(ctx); err != nil {
		return err
	}
	// Count Stability WAIT and parsed decisions, including proposals later vetoed.
	switch stage {
	case Stability:
		if a.Op == Wait {
			e.result.Decisions++
		}
		return nil
	case Observe, Inspect, Zoom, Baseline:
		return nil
	case Decide:
		e.result.Decisions++
		if !a.Op.input() {
			return nil
		}
		if e.result.Inputs >= e.config.Limits.Actions {
			return errNoInputs
		}
		if a.Op.Pointer() {
			return nil
		}
	case Locate, Refine:
		// Each endpoint belongs to the decision already counted at Decide.
	default:
		return ErrOutput
	}
	return nil
}

// A rejected proposal never enters preflight. It spends its decision,
// keeps the last delivered input and requires a new observation.
func (e *episode) veto(t Turn, reason error) error {
	e.result.Vetoes++
	if err := e.log.Record("veto", t.Proposal.trace(reason.Error())); err != nil {
		return err
	}
	return e.session.Veto(t.ID)
}

func (e *episode) issue(ctx context.Context, t Turn) error {
	g := t.Sample
	if g == nil {
		return ErrFrame
	}
	scope := e.config.Scope
	if !scope.permitProposal(t.Proposal, g.Width, g.Height) && !scope.permitKeyboard(t.Decision) {
		return e.veto(t, ErrVeto)
	}
	// Refresh after preflight supplies a new binding guard. The pinned
	// image remains the reference for both diagnostic comparisons.
	select {
	case <-g.Invalid:
		return ErrSuperseded
	default:
	}
	if err := e.host.Preflight(ctx, g.Header, t.Op); err != nil {
		if err == ErrCursor {
			e.result.Vetoes++
			if logErr := e.log.Record("veto", t.Proposal.trace(err.Error())); logErr != nil {
				return logErr
			}
			return e.session.block(t.ID, vetoed+": pointer busy.")
		}
		return err
	}
	fresh, err := e.stream.Refresh(ctx, g.Sequence)
	if err != nil {
		return err
	}
	if err = e.checkFrame(fresh); err != nil {
		return err
	}
	if fresh.After <= 0 || fresh.Sequence <= g.Sequence || fresh.Source.SystemRelativeTime <= fresh.After || fresh.CaptureStarted100ns <= fresh.After {
		return ErrFrame
	}
	if err = compareBinding(g, fresh); err != nil {
		return err
	}
	changes := measureChanges(g, fresh, t.Proposal)
	if err = e.log.Record("guard", map[string]any{"proposal": t.ID, "frame": reference(fresh.Header), "ageMs": fresh.Age().Milliseconds(), "changes": changes}); err != nil {
		return err
	}
	if err = e.log.picture(fresh.Header, false); err != nil {
		return err
	}
	if err = e.check(ctx); err != nil {
		return err
	}
	prepared, err := e.session.call(t.ID, fresh)
	if err != nil {
		return err
	}
	if err = e.log.Record("input.prepared", map[string]any{"call": prepared, "preflight": fresh.Header}); err != nil {
		return err
	}

	// Keep reading throughout disk writes, preflight and dispatch. The
	// decision owner only awaits the receipt while this callback runs.
	before := func(c Call) error {
		latest := fresh
		current, _, err := e.stream.Snapshot()
		if err != nil {
			return err
		}
		if current != nil && current.Sequence > fresh.Sequence {
			if err = compareBinding(fresh, current); err != nil {
				return err
			}
			latest = current
		}
		// A completed decision belongs to Qwen4. Pixel drift is diagnostic only.
		if latest.SHA256 != fresh.SHA256 {
			changes = measureChanges(g, latest, t.Proposal)
		}
		if err := e.log.Record("input.sending", map[string]any{"callId": c.ID, "frame": reference(latest.Header), "changes": changes}); err != nil {
			return err
		}
		if err := e.check(ctx); err != nil {
			return err
		}
		return e.checkFrame(latest)
	}
	invoke := func(ctx context.Context, c Call, accepted func(Submission) error) (Receipt, error) {
		e.result.Inputs++
		return e.host.Dispatch(ctx, fresh.Header, c, accepted)
	}
	_, err = e.session.send(ctx, t.ID, fresh, before, invoke, func(a Submission) error { return e.log.Record("submission", a) })
	if err != nil {
		return err
	}
	receipt, err := e.session.Receive()
	if receipt.Invocation != "" {
		e.result.Receipts++
		if failure := e.log.Record("receipt", receipt); failure != nil {
			return errors.Join(err, failure)
		}
	}
	return err
}

func (e *episode) verify(ctx context.Context, t Turn) error {

	var journalErr error
	ctx = qwen4.WithInputTrace(ctx, func(input qwen4.ModelInput) {
		journalErr = e.log.appendEvent("inference.input", map[string]any{"id": t.ID, "stage": "proof", "index": 0, "input": input}, false)
	})
	v, err := e.session.Verify(ctx, t.ID)
	if journalErr != nil {
		return journalErr
	}
	if v.ProofPrompt != "" {
		if logErr := e.log.appendEvent("verification.prompt", map[string]any{"id": t.ID, "prompt": v.ProofPrompt}, false); logErr != nil {
			return logErr
		}
	}
	if err != nil {
		return err
	}
	h := *v.Frame.Evidence
	h.Pixels = v.ProofPixels
	if err = e.log.picture(h, true); err != nil {
		return err
	}
	v.ProofPixels = nil
	e.result.Proof = &v
	e.result.End = "model_done"
	if v.Verdict == "UNKNOWN" {
		e.result.End = "proof_unknown"
	}
	if v.Verdict == "NO" {
		e.result.End = "proof_contradicted"
	}
	return e.log.Record("verification", v)
}

func (e *episode) run(ctx context.Context) error {
	e.session.journal = e.log
	e.session.scope = e.config.Scope
	e.session.dragDurationMS = e.config.EffectiveDragDurationMS()
	e.result.ByStage = make(map[Stage]BudgetCounts)
	for e.config.Limits.Decisions == 0 || e.result.Decisions < e.config.Limits.Decisions {
		if err := e.check(ctx); err != nil {
			return err
		}

		e.session.observeOnly = e.result.Inputs >= e.config.Limits.Actions
		t, err := e.session.Next(ctx, e.boundary)
		for _, b := range t.Budgets {
			e.result.TokenBudget.add(b)
			c := e.result.ByStage[b.Stage]
			c.add(b)
			e.result.ByStage[b.Stage] = c
		}
		if t.Sample != nil {
			if err2 := e.log.picture(t.Sample.Header, false); err2 != nil {
				return err2
			}
			if err2 := e.log.Record("turn", map[string]any{"turn": t, "source": t.Sample.Header, "pullStartedAt": t.Sample.PulledAt.UTC(), "pullMs": t.Sample.Transit().Milliseconds()}); err2 != nil {
				return err2
			}
		}
		if err == nil {
			if err = e.check(ctx); err != nil {
				return err
			}
			switch t.Op {
			case Handoff:
				e.result.End = "handoff"
				return e.session.Handoff(t.ID)
			case Done:
				if !e.session.legacyInference {
					e.result.End = "model_done"
					return e.session.Done(t.ID)
				}
				err = e.verify(ctx, t)
				if err == nil {
					if e.result.End == "model_done" || e.config.Limits.Decisions > 0 && e.result.Decisions >= e.config.Limits.Decisions {
						return nil
					}
					e.result.End = ""
					continue
				}
			case NextStage:
				err = e.session.Advance(t.ID)
				if err == nil {
					note := e.session.progress
					e.result.Progress = &note
				}
			case Wait:
				e.result.Waits++
				err = e.session.Wait(t.ID)
			case Click, Move, Right, Drag, Press, Chord, Hold, Text:
				err = e.issue(ctx, t)
			default:
				return ErrOutput
			}
		}
		if invalidAnswer(err) || err == errProofReply {
			if invalidAnswer(err) {
				stage := Decide
				if n := len(t.Budgets); n > 0 {
					stage = t.Budgets[n-1].Stage
				}
				e.session.feedback = string(stage) + " returned " + err.Error() + ". No input was sent."
			}
			e.result.Discarded++
			if logErr := e.log.Record("discard", map[string]any{"proposal": t.ID, "reason": err.Error()}); logErr != nil {
				return logErr
			}
			if err = e.stream.Barrier(); err != nil {
				return err
			}
			continue
		}
		if err == errNoInputs {
			e.session.note(t, vetoed+": no input available (observe only).")
			e.result.Vetoes++
			if err = e.log.Record("veto", t.Proposal.trace(errNoInputs.Error())); err != nil {
				return err
			}
			if err = e.stream.Barrier(); err != nil {
				return err
			}
			continue
		}
		if err == ErrSuperseded || err == qwen4.ErrChanged {
			e.result.Discarded++
			// A revoked binding can end a request before it produces a command.
			// Preserve the last real receipt or parser error across that retry.
			if t.Op.input() {
				e.session.feedback = "Screen binding changed. Previous proposal not sent."
			}
			if e.session.pending != nil {
				if err2 := e.session.Discard(t.ID); err2 != nil {
					return err2
				}
			}
			if err = e.log.Record("discard", map[string]any{"proposal": t.ID, "reason": err.Error()}); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
	}
	e.result.End = "decision_budget"
	return nil
}
