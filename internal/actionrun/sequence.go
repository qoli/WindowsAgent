package actionrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/qoli/WindowsAgent/internal/actionlaunch"
	"github.com/qoli/WindowsAgent/internal/actionsequence"
	"github.com/qoli/WindowsAgent/internal/eventstream"
	lifecycle "github.com/qoli/WindowsAgent/internal/invocation"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
)

// SequenceToolSchema returns the model-facing strict function schema for one Rule.
func (m *Manager) SequenceToolSchema(ctx context.Context, ruleID string) (actionsequence.ToolSchema, error) {
	view, err := m.rules.View()
	if err != nil {
		return actionsequence.ToolSchema{}, err
	}
	actions, resolution, err := view.ReadActions(ruleID)
	if err != nil {
		return actionsequence.ToolSchema{}, err
	}
	snap, err := view.Pin(ctx, ruleID)
	if err != nil {
		return actionsequence.ToolSchema{}, err
	}
	defer m.releaseSnapshot(snap)
	candidates := make([]actionsequence.Candidate, 0)
	for _, action := range actions {
		if !action.SequenceEligible {
			continue
		}
		contract, err := m.executor.ContractFor(scriptlaunch.Invocation{Capability: action.ID, Snapshot: snap, Sequence: true, PublicRuleID: ruleID})
		if err != nil {
			return actionsequence.ToolSchema{}, err
		}
		candidates = append(candidates, actionsequence.Candidate{
			ID: action.ID, Description: contract.Title, InputSchema: contract.InputSchema,
		})
	}
	return actionsequence.BuildBoundToolSchema(ruleID, resolution.Generation, candidates)
}

// InvokeSequence validates the complete immutable sequence before starting it.
func (m *Manager) InvokeSequence(ctx context.Context, request actionsequence.Request) (Invocation, error) {
	if m == nil {
		return Invocation{}, errors.New("Action invocation manager is required")
	}
	if ctx == nil {
		return Invocation{}, errors.New("context is required")
	}
	cloned, err := cloneSequenceRequest(request)
	if err != nil {
		return Invocation{}, err
	}
	if err := cloned.Validate(); err != nil {
		return Invocation{}, err
	}
	resolution, err := m.rules.Resolve(cloned.RuleID)
	if err != nil {
		return Invocation{}, fmt.Errorf("resolve Action Sequence Rule %q: %w", cloned.RuleID, err)
	}
	if resolution.Status != rules.StatusMatched {
		return Invocation{}, fmt.Errorf("Action Sequence Rule %q does not exist", cloned.RuleID)
	}
	if resolution.ID != cloned.RuleID {
		return Invocation{}, fmt.Errorf("Action Sequence ruleId must use canonical Rule ID %q", resolution.ID)
	}
	snap, err := m.rules.Pin(ctx, cloned.RuleID)
	if err != nil {
		return Invocation{}, err
	}
	defer m.releaseSnapshot(snap)
	if err = snap.CheckExpected(cloned.ExpectedRule); err != nil {
		return Invocation{}, err
	}
	for index := range cloned.Steps {
		step := &cloned.Steps[index]
		inv := scriptlaunch.Invocation{Capability: step.Action, Snapshot: snap, PublicRuleID: cloned.RuleID, Sequence: true}
		contract, err := m.executor.ContractFor(inv)
		if err != nil {
			return Invocation{}, fmt.Errorf("preflight Action Sequence step %d contract: %w", index+1, err)
		}
		canonicalInputs, err := actionsequence.CanonicalInputs(contract.InputSchema, step.Inputs)
		if err != nil {
			return Invocation{}, fmt.Errorf("preflight Action Sequence step %d inputs: %w", index+1, err)
		}
		step.Inputs = canonicalInputs
		inv.Inputs = step.Inputs
		action, err := m.executor.ValidateAction(inv)
		if err != nil {
			return Invocation{}, fmt.Errorf("preflight Action Sequence step %d: %w", index+1, err)
		}
		if action.RuleID != cloned.RuleID {
			return Invocation{}, fmt.Errorf("preflight Action Sequence step %d: Action %q belongs to Rule %q, expected %q", index+1, action.ID, action.RuleID, cloned.RuleID)
		}
		if !action.SequenceEligible {
			return Invocation{}, fmt.Errorf("preflight Action Sequence step %d: Action %q is not allowed in an ephemeral Action Sequence", index+1, action.ID)
		}
		if action.Execution.Completion == rules.CompletionStream &&
			(action.Execution.Lifecycle != rules.LifecycleLinear || !action.Execution.Interruptible) {
			return Invocation{}, fmt.Errorf("preflight Action Sequence step %d: streaming Action %q must be linear and interruptible", index+1, action.ID)
		}
	}

	return m.startSequence(cloned, snap)
}

func cloneSequenceRequest(request actionsequence.Request) (actionsequence.Request, error) {
	encoded, err := json.Marshal(request)
	if err != nil {
		return actionsequence.Request{}, fmt.Errorf("encode Action Sequence: %w", err)
	}
	var cloned actionsequence.Request
	if err := json.Unmarshal(encoded, &cloned); err != nil {
		return actionsequence.Request{}, fmt.Errorf("decode Action Sequence: %w", err)
	}
	return cloned, nil
}

func (m *Manager) startSequence(request actionsequence.Request, snap *rules.Snapshot) (Invocation, error) {
	observed, err := m.foreground()
	if err != nil {
		return Invocation{}, fmt.Errorf("resolve foreground before Action Sequence: %w", err)
	}
	if !strings.EqualFold(observed.ExecutableName, request.RuleID) {
		return Invocation{}, fmt.Errorf("foreground executable is %q, expected Action Sequence Rule %q", observed.ExecutableName, request.RuleID)
	}
	action := rules.Action{
		ID: actionsequence.ActionID, RuleID: request.RuleID, Runtime: actionsequence.RuntimeID, Version: snap.Version(),
		Execution: rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: rules.LifecycleLinear, Interruptible: true},
	}

	return m.startPinned(snap, lifecycle.Spec{Action: action, Foreground: observed, Exclusive: true}, func(ctx context.Context, reporter lifecycle.Reporter) (json.RawMessage, error) {
		seq := sequenceRun{manager: m, ctx: ctx, Reporter: reporter, sequence: &request, snapshot: snap}
		result, err := seq.executeSequence()
		err = inputFailure(err)
		if err != nil && !errors.Is(err, context.Canceled) {
			var failure *lifecycle.Failure
			if errors.As(err, &failure) {
				failure.OverridesCancellation = true
			} else {
				err = &lifecycle.Failure{Cause: err, OverridesCancellation: true}
			}
		}
		return result.Output, err
	})
}

type sequenceRun struct {
	manager *Manager
	ctx     context.Context
	lifecycle.Reporter
	sequence *actionsequence.Request
	snapshot *rules.Snapshot
}

func (r *sequenceRun) executeSequence() (actionlaunch.Result, error) {
	request := r.sequence
	if request == nil {
		return actionlaunch.Result{}, errors.New("Action Sequence request is required")
	}
	if err := r.emitSequenceEvent(r.ctx, actionsequence.EventStarted, actionsequence.StartedEvent{StepCount: len(request.Steps)}); err != nil {
		return actionlaunch.Result{}, err
	}
	for index, step := range request.Steps {
		if err := r.ctx.Err(); err != nil {
			return actionlaunch.Result{}, err
		}
		if err := r.executeSequenceStep(index, step); err != nil {
			return actionlaunch.Result{}, err
		}
	}
	output, err := json.Marshal(map[string]any{
		"schemaVersion": 1, "completedSteps": len(request.Steps), "totalSteps": len(request.Steps),
	})
	if err != nil {
		return actionlaunch.Result{}, fmt.Errorf("encode Action Sequence output: %w", err)
	}
	return actionlaunch.Result{
		ActionID: actionsequence.ActionID, RuleID: request.RuleID, Runtime: actionsequence.RuntimeID, Output: output,
	}, nil
}

func (r *sequenceRun) executeSequenceStep(index int, step actionsequence.Step) error {
	invocation := scriptlaunch.Invocation{Capability: step.Action, Inputs: step.Inputs, PublicRuleID: r.sequence.RuleID, Sequence: true, Snapshot: r.snapshot}
	action, err := invocation.ResolveAction(r.manager.rules)
	if err != nil {
		return fmt.Errorf("resolve preflighted Action Sequence step %d Action %q: %w", index+1, step.Action, err)
	}
	childExecutionID, err := lifecycle.NewID()
	if err != nil {
		return fmt.Errorf("create child execution ID for Action Sequence step %d: %w", index+1, err)
	}
	if err := r.emitSequenceEvent(r.ctx, actionsequence.EventStepStarted, actionsequence.StepStartedEvent{
		Step: index + 1, TotalSteps: len(r.sequence.Steps), ActionID: action.ID,
		ChildExecutionID: childExecutionID, Completion: action.Execution.Completion, RuleVersion: action.Version, Runtime: action.Runtime,
	}); err != nil {
		return err
	}
	if action.Execution.Completion == rules.CompletionReturn {
		result, err := r.manager.executor.RunAction(r.ctx, invocation)
		if err != nil {
			return fmt.Errorf("Action Sequence step %d child Action %s failed: %w", index+1, action.ID, err)
		}
		if len(result.Output) == 0 || !json.Valid(result.Output) {
			return fmt.Errorf("Action Sequence step %d child Action %s returned invalid output", index+1, action.ID)
		}
		if err := r.emitSequenceEvent(r.ctx, actionsequence.EventChildOutput, actionsequence.ChildOutputEvent{
			Step: index + 1, ActionID: action.ID, ChildExecutionID: childExecutionID,
			Output: json.RawMessage(result.Output),
		}); err != nil {
			return err
		}
	} else {
		if err := r.executeStreamingSequenceStep(index, action, invocation, childExecutionID); err != nil {
			return err
		}
	}
	if err := r.ctx.Err(); err != nil {
		return err
	}
	return r.emitSequenceEvent(r.ctx, actionsequence.EventStepCompleted, actionsequence.StepCompletedEvent{
		Step: index + 1, TotalSteps: len(r.sequence.Steps), ActionID: action.ID, ChildExecutionID: childExecutionID,
	})
}

func (r *sequenceRun) executeStreamingSequenceStep(index int, action rules.Action, invocation scriptlaunch.Invocation, childExecutionID string) error {
	reporter := sequenceChildReporter{
		parent: r, step: index + 1, actionID: action.ID, childExecutionID: childExecutionID,
	}
	result, err := r.manager.executor.RunStreaming(r.ctx, invocation, reporter)
	if err != nil {
		return fmt.Errorf("Action Sequence step %d child Action %s failed: %w", index+1, action.ID, err)
	}
	if len(result.Output) == 0 || !json.Valid(result.Output) {
		return fmt.Errorf("Action Sequence step %d child Action %s returned invalid output", index+1, action.ID)
	}
	return r.emitSequenceEvent(r.ctx, actionsequence.EventChildOutput, actionsequence.ChildOutputEvent{
		Step: index + 1, ActionID: action.ID, ChildExecutionID: childExecutionID,
		Output: json.RawMessage(result.Output),
	})
}

type sequenceChildReporter struct {
	parent           *sequenceRun
	step             int
	actionID         string
	childExecutionID string
}

func (r sequenceChildReporter) Emit(ctx context.Context, eventType string, payload json.RawMessage) (eventstream.Event, error) {
	if r.parent == nil || r.step <= 0 || r.actionID == "" || r.childExecutionID == "" {
		return eventstream.Event{}, errors.New("Action Sequence child reporter is incomplete")
	}
	if !strings.HasPrefix(eventType, "action.") || eventType == "action.started" || eventType == "action.completed" ||
		eventType == "action.failed" || eventType == "action.cancelled" {
		return eventstream.Event{}, errors.New("Action Sequence child event type must be a non-terminal action.* type")
	}
	if len(payload) == 0 || !json.Valid(payload) {
		return eventstream.Event{}, errors.New("Action Sequence child event payload must be valid JSON")
	}
	wrapped, err := json.Marshal(actionsequence.ChildEvent{
		Step: r.step, ActionID: r.actionID, ChildExecutionID: r.childExecutionID,
		Type: eventType, Payload: json.RawMessage(payload),
	})
	if err != nil {
		return eventstream.Event{}, fmt.Errorf("encode Action Sequence child event: %w", err)
	}
	event, err := r.parent.Emit(ctx, actionsequence.EventChildEvent, wrapped)
	if err != nil {
		return eventstream.Event{}, fmt.Errorf("commit Action Sequence child event: %w", err)
	}
	return event, nil
}

func (r *sequenceRun) emitSequenceEvent(ctx context.Context, eventType string, payload any) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode %s: %w", eventType, err)
	}
	if _, err := r.Emit(ctx, eventType, encoded); err != nil {
		return fmt.Errorf("commit %s: %w", eventType, err)
	}
	return nil
}
