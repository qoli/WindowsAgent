package realtime

import (
	"context"
	"errors"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidencepull"
	"github.com/qoli/WindowsAgent/internal/evidencereader"
	"github.com/qoli/WindowsAgent/internal/qwen4"
)

var errNoInputs = errors.New("REALTIME_OBSERVE_ONLY")

type BudgetCounts struct {
	Requests         int `json:"requests"`
	Truncations      int `json:"truncations"`
	Increases        int `json:"increases"`
	ExpandedRequests int `json:"expandedRequests"`
	AtCap            int `json:"truncatedAtCap"`
}

func (c *BudgetCounts) add(b TokenBudget) {
	c.Requests++
	if b.Limit > b.Base {
		c.ExpandedRequests++
	}
	if b.Truncated {
		c.Truncations++
		if b.NextLimit > b.Limit {
			c.Increases++
		} else {
			c.AtCap++
		}
	}
}

type Assessment struct {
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
	installed(context.Context, evidencepull.Header) error
}

type episode struct {
	previousTarget string
	config         Config
	session        *Session
	stream         liveStream
	host           host
	log            *Journal
	result         *Assessment
	previous       Call
	attempts       int
}

func (e *episode) check(ctx context.Context) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	return e.log.checkStop()
}

func (e *episode) checkFrame(p *evidencereader.Sample) error {
	if p.Age() > time.Duration(e.config.Limits.MaxAgeMS)*time.Millisecond {
		return ErrStale
	}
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
	// Session.Next checks revocation at every boundary. Read and
	// pointer Decide continue using the pinned image until input is ready.
	switch stage {
	case Read:
		return nil
	case Decide:
		// Count parsed decisions, including proposals later vetoed.
		e.result.Decisions++
		if !a.Op.input() {
			return nil
		}
		// A final possible turn must remain to check the effect.
		if e.result.Inputs >= e.config.Limits.Actions || e.result.Decisions >= e.config.Limits.Decisions {
			if e.result.Decisions >= e.config.Limits.Decisions {
				return ErrBudget
			}
			return errNoInputs
		}
		if a.Op.Pointer() {
			return nil
		}
	case Locate:
		// A pointer decision now has its coordinates.
	default:
		return ErrOutput
	}
	return nil
}

func (e *episode) repeated(t Turn) int {
	prior := e.previous
	if prior.Op != t.Op || prior.Frame.Epoch != t.Frame.Epoch || prior.KeyInput != t.KeyInput || prior.ModifiedInput != t.ModifiedInput {
		return 1
	}
	// A different named control at a distinct point is not a repeat
	// merely because it is nearby. Exact coordinates still count.
	if prior.Point != t.Point && e.previousTarget != t.Target {
		return 1
	}
	dist := max(distance(prior.Point.X, t.Point.X), distance(prior.Point.Y, t.Point.Y))
	if dist > max(10, t.Sample.Width*9/1000) {
		return 1
	}
	return e.attempts + 1
}

// A rejected proposal never enters preflight. It spends its decision,
// keeps the last delivered input and requires a new observation.
func (e *episode) veto(t Turn, reason error) error {
	e.result.Vetoes++
	if err := e.log.Record("veto", t.Proposal.trace(reason.Error())); err != nil {
		return err
	}
	if reason == ErrRuleBusy {
		return e.session.block(t.ID, vetoed+": concurrent Rule action. Wait for availability.")
	}
	if reason == ErrRepeat {
		return e.session.block(t.ID, vetoed+": repeat limit reached. Do not retry this input.")
	}
	return e.session.Veto(t.ID)
}

func (e *episode) issue(ctx context.Context, t Turn) error {
	g := t.Sample
	if g == nil {
		return ErrFrame
	}
	scope := e.config.Scope
	if !scope.permitPointer(t.Decision, t.Point, g.Width, g.Height) && !scope.permitKeyboard(t.Decision) {
		return e.veto(t, ErrVeto)
	}
	attempts := e.repeated(t)
	if attempts > e.config.Limits.Repeat {
		return e.veto(t, ErrRepeat)
	}
	// The decision image supplies identity only. Refresh after preflight
	// supplies the mandatory new guard, including its actual age.
	select {
	case <-g.Invalid:
		return ErrSuperseded
	default:
	}
	if err := e.host.Preflight(ctx, g.Header, t.Op); err != nil {
		if err == ErrRuleBusy {
			return e.veto(t, err)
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
	if err = e.log.Record("guard", map[string]any{"proposal": t.ID, "frame": reference(fresh.Header), "ageMs": fresh.Age().Milliseconds(), "digestChanged": g.SHA256 != fresh.SHA256}); err != nil {
		return err
	}
	drift := sceneDiagnostics(t.Sample, fresh, scope.Motion)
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
	if err = e.log.Record("input.prepared", map[string]any{"call": prepared, "preflight": fresh.Header, "sceneDrift": drift}); err != nil {
		return err
	}

	// Keep reading throughout disk writes, preflight and dispatch. The
	// decision owner only awaits the receipt while this callback runs.
	moved := false
	before := func(c Call) error {
		latest, err := e.stream.Latest(ctx, fresh.Sequence-1)
		if err != nil {
			return err
		}
		if err = e.checkFrame(latest); err != nil {
			return err
		}
		if err = compareBinding(fresh, latest); err != nil {
			return err
		}
		if t.Op.Pointer() && targetChanged(t.Sample, latest, t.Point) {
			moved = true
			if err = e.log.Record("target.changed", map[string]any{"proposal": t.ID, "frame": reference(latest.Header)}); err != nil {
				return err
			}
			return ErrSuperseded
		}
		if err = e.log.Record("input.sending", map[string]any{"callId": c.ID, "frame": reference(latest.Header)}); err != nil {
			return err
		}
		if err = e.check(ctx); err != nil {
			return err
		}
		if err = e.checkFrame(latest); err != nil {
			return err
		}
		return nil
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
	if moved && err == ErrSuperseded {
		// Receive joined the pre-write check. The click never entered Dispatch.
		e.session.note(t, vetoed+": click area changed. Reassess on this new image.")
	}
	if receipt.Invocation != "" {
		e.result.Receipts++
		e.previous = receipt.Call
		e.previousTarget = t.Target
		e.attempts = attempts
		if failure := e.log.Record("receipt", receipt); failure != nil {
			return errors.Join(err, failure)
		}
	}
	return err
}

func (e *episode) verify(ctx context.Context, t Turn) error {
	v, err := e.session.Verify(ctx, t.ID)
	if v.ProofPrompt != "" {
		if logErr := e.log.appendEvent("verification.prompt", map[string]any{"id": t.ID, "prompt": v.ProofPrompt, "limit": 8}, false); logErr != nil {
			return logErr
		}
	}
	if err != nil {
		return err
	}
	h := *v.Frame.Evidence
	if err = e.host.installed(ctx, h); err != nil {
		return err
	}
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
	e.result.ByStage = make(map[Stage]BudgetCounts)
	for e.result.Decisions < e.config.Limits.Decisions {
		if err := e.check(ctx); err != nil {
			return err
		}

		e.session.observeOnly = e.result.Inputs >= e.config.Limits.Actions ||
			e.result.Decisions+1 >= e.config.Limits.Decisions
		beforeDecisions := e.result.Decisions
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
				err = e.verify(ctx, t)
				if err != ErrSuperseded {
					return err
				}
			case Wait:
				e.result.Waits++
				err = e.session.Wait(t.ID)
			case Click, Right, ModClick, Press, Chord, Hold, Text:
				err = e.issue(ctx, t)
			default:
				return ErrOutput
			}
		}
		if invalidAnswer(err) {
			// Charge malformed answers once, including failures before Decide.
			if e.result.Decisions == beforeDecisions {
				e.result.Decisions++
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
			e.result.Vetoes++
			if err = e.log.Record("veto", t.Proposal.trace(errNoInputs.Error())); err != nil {
				return err
			}
			if err = e.stream.Barrier(); err != nil {
				return err
			}
			continue
		}
		if err == ErrStale || err == ErrSuperseded || err == qwen4.ErrChanged {
			e.result.Discarded++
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
