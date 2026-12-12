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
	"github.com/qoli/WindowsAgent/internal/reactionaction"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
)

type reactionRun struct {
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
	detector := scriptlaunch.Invocation{Capability: request.Detector, Inputs: request.Region.Inputs()}
	target := scriptlaunch.Invocation{Capability: request.OnMatch.ActionID, Inputs: request.OnMatch.Inputs}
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
	identity, err := newInvocationID(m.random)
	if err != nil {
		return Invocation{}, fmt.Errorf("create Reaction Action invocation ID: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return Invocation{}, err
	}
	acceptedAt := m.now()
	expiresAt := acceptedAt.Add(time.Duration(request.DurationSeconds) * time.Second)
	action := rules.Action{
		ID: reactionaction.ActionID, RuleID: observed.ExecutableName, Runtime: reactionaction.RuntimeID,
		Execution: rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: rules.LifecycleLinear, Interruptible: true},
	}
	runContext, cancel := context.WithCancel(context.Background())
	instance := &run{
		manager: m, action: action, identity: identity, ctx: runContext, cancel: cancel,
		state: StateRunning, foreground: observed, expiresAt: expiresAt,
		reaction: &reactionRun{request: request, source: session, acceptedAt: acceptedAt},
	}
	response, err := m.startManagedRun(instance, map[string]any{
		"state": StateRunning, "actionId": action.ID, "lifecycle": action.Execution.Lifecycle, "interruptible": true,
		"expiresAt": expiresAt.UTC(), "region": request.Region, "detector": request.Detector,
		"targetActionId": request.OnMatch.ActionID, "source": session.Identity(),
	})
	started = err == nil
	return response, err
}

func (m *Manager) validateReactionAction(invocation scriptlaunch.Invocation, ruleID, completion string) error {
	action, err := m.rules.ResolvePublicAction(invocation.Capability)
	if err != nil {
		return err
	}
	if !strings.EqualFold(action.RuleID, ruleID) || action.Execution.Completion != completion {
		return fmt.Errorf("Action %q must belong to the foreground Rule and declare %q completion", action.ID, completion)
	}
	_, err = m.executor.ValidateAction(invocation)
	if err != nil || completion != rules.CompletionReturn {
		return err
	}
	contract, err := m.executor.Contract(action.ID)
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

func (r *run) executeReaction() (actionlaunch.Result, error) {
	watch := r.reaction
	defer func() {
		if err := watch.source.Close(); err != nil {
			r.manager.logger.Error("reaction_source_close_failed", "invocation_id", r.identity, "error", err)
		}
	}()
	ctx, cancel := context.WithDeadline(r.ctx, r.expiresAt)
	defer cancel()
	request := watch.request
	detector := scriptlaunch.Invocation{Capability: request.Detector, Inputs: request.Region.Inputs()}
	expected := foreground.IdentityOf(r.foreground)
	after := watch.acceptedAt
	for {
		if err := r.checkReactionForeground(expected); err != nil {
			return r.reactionFailure(ctx, "REACTION_FOREGROUND_CHANGED", "waiting-for-slot", err)
		}
		slot, err := watch.source.Next(ctx, after)
		if err != nil {
			return r.reactionFailure(ctx, "REACTION_SOURCE_FAILED", "reading-source", err)
		}
		if !slot.ScheduledAt.After(after) {
			return r.reactionFailure(ctx, "REACTION_SOURCE_FAILED", "reading-source", errors.New("frame tap slot did not advance"))
		}
		after = slot.ScheduledAt
		if !slot.ObservedAt.After(watch.acceptedAt) {
			continue
		}
		if !strings.EqualFold(slot.ForegroundExecutable, expected.ExecutableName) {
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
		match, err := r.appendEvent(ctx, "action.reaction.matched", map[string]any{
			"region": request.Region, "detector": request.Detector, "targetActionId": request.OnMatch.ActionID,
			"source": watch.source.Identity(), "slot": slot,
		})
		if err != nil {
			return r.reactionFailure(ctx, "REACTION_JOURNAL_FAILED", "committing-match", err)
		}
		if err := watch.source.Check(ctx); err != nil {
			return r.reactionFailure(ctx, "REACTION_SOURCE_FAILED", "validating-handoff-source", err)
		}
		if err := r.checkReactionForeground(expected); err != nil {
			return r.reactionFailure(ctx, "REACTION_FOREGROUND_CHANGED", "validating-handoff-foreground", err)
		}
		r.mu.Lock()
		err = ctx.Err()
		if err == nil && !r.manager.now().Before(r.expiresAt) {
			err = context.DeadlineExceeded
		}
		if err == nil {
			r.reactionHandoff = true
		}
		r.mu.Unlock()
		if err != nil {
			return r.reactionFailure(ctx, "REACTION_DISPATCH_FAILED", "claiming-handoff", err)
		}
		targetInvocation, err := r.manager.invoke(r.ctx, scriptlaunch.Invocation{
			Capability: request.OnMatch.ActionID, Inputs: request.OnMatch.Inputs,
		}, &expected, match.EventID)
		if err != nil {
			return actionlaunch.Result{}, &reactionaction.Error{Code: "REACTION_DISPATCH_FAILED", Stage: "starting-target", Cause: err}
		}
		return r.reactionResult("started", targetInvocation)
	}
}

func (m *Manager) evaluateReactionDetector(ctx context.Context, ruleID string, detector scriptlaunch.Invocation) (actionlaunch.Result, error) {
	if err := m.beginExternal(ruleID); err != nil {
		return actionlaunch.Result{}, err
	}
	defer m.endExternal(ruleID)
	detector.PublicRuleID = ruleID
	return m.executor.RunAction(ctx, detector)
}

func (r *run) checkReactionForeground(expected foreground.Identity) error {
	current, err := r.manager.foreground()
	if err != nil {
		return err
	}
	if !expected.Matches(current) {
		return errors.New("the bound foreground process changed")
	}
	return nil
}

func (r *run) reactionFailure(ctx context.Context, code, stage string, cause error) (actionlaunch.Result, error) {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(cause, context.DeadlineExceeded) && !r.manager.now().Before(r.expiresAt) {
		return r.reactionResult("expired", Invocation{})
	}
	if err := ctx.Err(); err != nil {
		return actionlaunch.Result{}, err
	}
	return actionlaunch.Result{}, &reactionaction.Error{Code: code, Stage: stage, Cause: cause}
}

func (r *run) reactionResult(outcome string, target Invocation) (actionlaunch.Result, error) {
	output, err := json.Marshal(struct {
		Outcome            string       `json:"outcome"`
		TargetInvocationID string       `json:"targetInvocationId,omitempty"`
		TargetWatch        *WatchTarget `json:"targetWatch,omitempty"`
		TargetStop         *StopTarget  `json:"targetStop,omitempty"`
	}{outcome, target.InvocationID, target.Watch, target.Stop})
	return actionlaunch.Result{ActionID: r.action.ID, RuleID: r.action.RuleID, Runtime: r.action.Runtime, Output: output}, err
}
