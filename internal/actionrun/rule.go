package actionrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/qoli/WindowsAgent/internal/foreground"
	lifecycle "github.com/qoli/WindowsAgent/internal/invocation"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
)

func (m *Manager) Invoke(ctx context.Context, invocation scriptlaunch.Invocation) (Invocation, error) {
	return m.invoke(ctx, invocation, nil, "")
}

func (m *Manager) invoke(ctx context.Context, invocation scriptlaunch.Invocation, expected *foreground.Identity, cause string) (Invocation, error) {
	if m == nil {
		return Invocation{}, errors.New("Action invocation manager is required")
	}
	if ctx == nil {
		return Invocation{}, errors.New("context is required")
	}
	if invocation.Capability == "" || strings.TrimSpace(invocation.Capability) != invocation.Capability || invocation.Inputs == nil {
		return Invocation{}, errors.New("canonical capability and inputs object are required")
	}
	action, err := m.rules.ResolvePublicAction(invocation.Capability)
	if err != nil {
		return Invocation{}, fmt.Errorf("resolve Action %q: %w", invocation.Capability, err)
	}
	invocation.PublicRuleID = action.RuleID
	if invocation.Snapshot == nil {
		invocation.Snapshot, err = m.rules.Pin(ctx, action.RuleID)
		if err != nil {
			return Invocation{}, err
		}
		defer m.releaseSnapshot(invocation.Snapshot)
	}
	if err = invocation.Snapshot.CheckExpected(invocation.ExpectedRule); err != nil {
		return Invocation{}, err
	}
	action, err = invocation.ResolveAction(m.rules)
	if err != nil {
		return Invocation{}, err
	}
	if expected != nil {
		if action.Execution.Completion != rules.CompletionStream || !strings.EqualFold(action.RuleID, expected.ExecutableName) {
			return Invocation{}, errors.New("reaction target must be a Streaming Action in the bound Rule")
		}
		if _, err := m.executor.ValidateAction(invocation); err != nil {
			return Invocation{}, fmt.Errorf("validate reaction target at handoff: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return Invocation{}, err
		}
	}

	if action.Execution.Completion == rules.CompletionReturn {
		return m.lifecycle.Finite(ctx, action, func(ctx context.Context) (json.RawMessage, error) {
			result, err := m.executor.RunAction(ctx, invocation)
			return result.Output, err
		})
	}
	inputs, err := cloneInputs(invocation.Inputs)
	if err != nil {
		return Invocation{}, fmt.Errorf("clone streaming Action inputs: %w", err)
	}
	invocation.Inputs = inputs
	observed, err := m.foreground()
	if err != nil {
		return Invocation{}, fmt.Errorf("resolve foreground before streaming Action: %w", err)
	}
	if !strings.EqualFold(observed.ExecutableName, action.RuleID) {
		return Invocation{}, fmt.Errorf("foreground executable is %q, expected owning Rule %q", observed.ExecutableName, action.RuleID)
	}
	if expected != nil && !expected.Matches(observed) {
		return Invocation{}, errors.New("foreground process changed before reaction target start")
	}

	return m.startPinned(invocation.Snapshot, lifecycle.Spec{Action: action, Foreground: observed, Cause: cause},
		func(ctx context.Context, reporter lifecycle.Reporter) (json.RawMessage, error) {
			result, err := m.executor.RunStreaming(ctx, invocation, reporter)
			return result.Output, inputFailure(err)
		})
}

func cloneInputs(inputs map[string]any) (map[string]any, error) {
	encoded, err := json.Marshal(inputs)
	if err != nil {
		return nil, err
	}
	var cloned map[string]any
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	if err := decoder.Decode(&cloned); err != nil {
		return nil, err
	}
	return cloned, nil
}
