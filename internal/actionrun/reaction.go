package actionrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/actionlaunch"
	"github.com/qoli/WindowsAgent/internal/foreground"
	lifecycle "github.com/qoli/WindowsAgent/internal/invocation"
	"github.com/qoli/WindowsAgent/internal/reactionaction"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
)

type reactionRun struct {
	snapshot   *rules.Snapshot
	manager    *Manager
	action     rules.Action
	foreground foreground.Info
	expiresAt  time.Time

	request    reactionaction.Request
	source     reactionaction.Session
	acceptedAt time.Time
}

func (m *Manager) RegisterReaction(ctx context.Context, request reactionaction.Request) (Invocation, error) {
	if m.reactions == nil {
		return Invocation{}, &reactionaction.Error{
			Code: "REACTION_SOURCE_UNAVAILABLE", Stage: "registering", Cause: errors.New("reaction source is unavailable"),
		}
	}
	if err := request.Validate(); err != nil {
		return Invocation{}, err
	}
	observed, err := m.foreground()
	if err != nil {
		return Invocation{}, fmt.Errorf("resolve foreground before reaction registration: %w", err)
	}
	targetInputs, err := cloneInputs(request.OnMatch.Inputs)
	if err != nil {
		return Invocation{}, err
	}
	request.OnMatch.Inputs = targetInputs
	snap, err := m.rules.Pin(ctx, observed.ExecutableName)
	if err != nil {
		return Invocation{}, err
	}
	defer m.releaseSnapshot(snap)
	if err = snap.CheckExpected(request.ExpectedRule); err != nil {
		return Invocation{}, err
	}
	detector := scriptlaunch.Invocation{Snapshot: snap, PublicRuleID: observed.ExecutableName, Capability: request.Detector, Inputs: request.Region.Inputs()}
	target := scriptlaunch.Invocation{Snapshot: snap, PublicRuleID: observed.ExecutableName, Capability: request.OnMatch.ActionID, Inputs: request.OnMatch.Inputs}
	if err := m.validateReactionAction(detector, observed.ExecutableName, rules.CompletionReturn); err != nil {
		return Invocation{}, fmt.Errorf("preflight reaction detector: %w", err)
	}
	if err := m.validateReactionAction(target, observed.ExecutableName, rules.CompletionStream); err != nil {
		return Invocation{}, fmt.Errorf("preflight reaction target: %w", err)
	}
	session, err := m.reactions.Open(ctx, observed.ExecutableName)
	if err != nil {
		return Invocation{}, &reactionaction.Error{Code: "REACTION_SOURCE_UNAVAILABLE", Stage: "opening-source", Cause: err}
	}
	started := false
	defer func() {
		if !started {
			if err := session.Close(); err != nil {
				m.logger.Error("reaction_source_close_failed", "error", err)
			}
		}
	}()
	current, err := m.foreground()
	if err != nil {
		return Invocation{}, fmt.Errorf("revalidate foreground before reaction registration: %w", err)
	}
	if !foreground.IdentityOf(observed).Matches(current) {
		return Invocation{}, errors.New("foreground process changed before reaction registration")
	}
	if err := ctx.Err(); err != nil {
		return Invocation{}, err
	}
	acceptedAt := m.now()
	expiresAt := acceptedAt.Add(time.Duration(request.DurationSeconds) * time.Second)
	action := rules.Action{
		Version: snap.Version(), ID: reactionaction.ActionID, RuleID: observed.ExecutableName, Runtime: reactionaction.RuntimeID,
		Execution: rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: rules.LifecycleLinear, Interruptible: true},
	}
	watch := &reactionRun{snapshot: snap, manager: m, action: action, foreground: observed, request: request, source: session, acceptedAt: acceptedAt, expiresAt: expiresAt}
	response, err := m.startPinned(snap, lifecycle.Spec{Action: action, Foreground: observed, ExpiresAt: expiresAt,
		Metadata: map[string]any{"region": request.Region, "detector": request.Detector, "targetActionId": request.OnMatch.ActionID, "source": session.Identity()}},
		func(ctx context.Context, reporter lifecycle.Reporter) (json.RawMessage, error) {
			result, err := watch.executeReaction(ctx, reporter)
			var failure *reactionaction.Error
			if errors.As(err, &failure) {
				err = &lifecycle.Failure{Cause: err, Code: failure.Code, Stage: failure.Stage}
			}
			return result.Output, err
		})
	started = err == nil
	return response, err
}

func (m *Manager) validateReactionAction(invocation scriptlaunch.Invocation, ruleID, completion string) error {
	action, err := invocation.ResolveAction(m.rules)
	if err != nil {
		return err
	}
	if strings.ToLower(action.RuleID) != strings.ToLower(ruleID) || action.Execution.Completion != completion {
		return fmt.Errorf("Action %q must belong to the foreground Rule and declare %q completion", action.ID, completion)
	}
	_, err = m.executor.ValidateAction(invocation)
	if err != nil || completion != rules.CompletionReturn {
		return err
	}
	contract, err := m.executor.ContractFor(invocation)
	if err != nil {
		return err
	}
	var output struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(contract.OutputSchema, &output); err != nil || output.Type != "boolean" {
		return fmt.Errorf("detector %q must declare a JSON boolean output schema", action.ID)
	}
	return nil
}

func (r *reactionRun) executeReaction(parent context.Context, reporter lifecycle.Reporter) (actionlaunch.Result, error) {

	defer func() {
		if err := r.source.Close(); err != nil {
			r.manager.logger.Error("reaction_source_close_failed", "invocation_id", reporter.ID(), "error", err)
		}
	}()
	ctx, cancel := context.WithDeadline(parent, r.expiresAt)
	defer cancel()
	request := r.request
	detector := scriptlaunch.Invocation{Snapshot: r.snapshot, Capability: request.Detector, Inputs: request.Region.Inputs()}
	expected := foreground.IdentityOf(r.foreground)
	after := r.acceptedAt
	for {
		if err := r.checkReactionForeground(expected); err != nil {
			return r.reactionFailure(ctx, "REACTION_FOREGROUND_CHANGED", "waiting-for-slot", err)
		}
		slot, err := r.source.Next(ctx, after)
		if err != nil {
			return r.reactionFailure(ctx, "REACTION_SOURCE_FAILED", "reading-source", err)
		}
		if !slot.ScheduledAt.After(after) {
			return r.reactionFailure(ctx, "REACTION_SOURCE_FAILED", "reading-source", errors.New("frame tap slot did not advance"))
		}
		after = slot.ScheduledAt
		if !slot.ObservedAt.After(r.acceptedAt) {
			continue
		}
		if strings.ToLower(slot.ForegroundExecutable) != strings.ToLower(expected.ExecutableName) {
			return r.reactionFailure(ctx, "REACTION_FOREGROUND_CHANGED", "validating-foreground", errors.New("frame tap foreground changed"))
		}
		if err := r.checkReactionForeground(expected); err != nil {
			return r.reactionFailure(ctx, "REACTION_FOREGROUND_CHANGED", "validating-foreground", err)
		}
		result, err := r.manager.evaluateReactionDetector(ctx, r.action.RuleID, detector)
		if err != nil {
			return r.reactionFailure(ctx, "REACTION_DETECTOR_FAILED", "evaluating-detector", err)
		}
		switch string(bytes.TrimSpace(result.Output)) {
		case "false":
			continue
		case "true":
		default:
			return r.reactionFailure(ctx, "REACTION_DETECTOR_FAILED", "evaluating-detector", errors.New("detector output must be a JSON boolean"))
		}
		payload, err := json.Marshal(map[string]any{
			"region": request.Region, "detector": request.Detector, "targetActionId": request.OnMatch.ActionID,
			"source": r.source.Identity(), "slot": slot,
		})
		if err != nil {
			return r.reactionFailure(ctx, "REACTION_JOURNAL_FAILED", "encoding-match", err)
		}
		match, err := reporter.Emit(ctx, "action.reaction.matched", payload)
		if err != nil {
			return r.reactionFailure(ctx, "REACTION_JOURNAL_FAILED", "committing-match", err)
		}
		if err := r.source.Check(ctx); err != nil {
			return r.reactionFailure(ctx, "REACTION_SOURCE_FAILED", "validating-handoff-source", err)
		}
		if err := r.checkReactionForeground(expected); err != nil {
			return r.reactionFailure(ctx, "REACTION_FOREGROUND_CHANGED", "validating-handoff-foreground", err)
		}
		if !r.manager.now().Before(r.expiresAt) {
			err = context.DeadlineExceeded
		} else {
			err = reporter.ClaimHandoff(ctx)
		}
		if err != nil {
			return r.reactionFailure(ctx, "REACTION_DISPATCH_FAILED", "claiming-handoff", err)
		}
		targetInvocation, err := r.manager.invoke(parent, scriptlaunch.Invocation{
			Snapshot: r.snapshot, Capability: request.OnMatch.ActionID, Inputs: request.OnMatch.Inputs,
		}, &expected, match.EventID)
		if err != nil {
			return actionlaunch.Result{}, &reactionaction.Error{Code: "REACTION_DISPATCH_FAILED", Stage: "starting-target", Cause: err}
		}
		return r.reactionResult("started", targetInvocation)
	}
}

func (m *Manager) evaluateReactionDetector(ctx context.Context, ruleID string, detector scriptlaunch.Invocation) (actionlaunch.Result, error) {
	detector.PublicRuleID = ruleID
	return m.executor.RunAction(ctx, detector)
}

func (r *reactionRun) checkReactionForeground(expected foreground.Identity) error {
	current, err := r.manager.foreground()
	if err != nil {
		return err
	}
	if !expected.Matches(current) {
		return errors.New("the bound foreground process changed")
	}
	return nil
}

func (r *reactionRun) reactionFailure(ctx context.Context, code, stage string, cause error) (actionlaunch.Result, error) {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(cause, context.DeadlineExceeded) && !r.manager.now().Before(r.expiresAt) {
		return r.reactionResult("expired", Invocation{})
	}
	if err := ctx.Err(); err != nil {
		return actionlaunch.Result{}, err
	}
	return actionlaunch.Result{}, &reactionaction.Error{Code: code, Stage: stage, Cause: cause}
}

func (r *reactionRun) reactionResult(outcome string, target Invocation) (actionlaunch.Result, error) {
	output, err := json.Marshal(struct {
		Outcome            string       `json:"outcome"`
		TargetInvocationID string       `json:"targetInvocationId,omitempty"`
		TargetWatch        *WatchTarget `json:"targetWatch,omitempty"`
		TargetStop         *StopTarget  `json:"targetStop,omitempty"`
	}{outcome, target.InvocationID, target.Watch, target.Stop})
	return actionlaunch.Result{ActionID: r.action.ID, RuleID: r.action.RuleID, Runtime: r.action.Runtime, Output: output}, err
}
