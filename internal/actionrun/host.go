package actionrun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/qoli/WindowsAgent/internal/inputaction"
	lifecycle "github.com/qoli/WindowsAgent/internal/invocation"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/windowsautomation"
	"github.com/qoli/WindowsAgent/internal/windowsexec"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

const DirectPointerInputActionID = "windows/direct-pointer-input"

func hostAction(id, runtime string, interruptible bool) rules.Action {
	return rules.Action{ID: id, Runtime: runtime, Execution: rules.ActionExecution{Completion: rules.CompletionStream, Lifecycle: rules.LifecycleLinear, Interruptible: interruptible}}
}

func inputFailure(err error) error {
	if release := windowsinput.FindReleaseFailure(err); release != nil {
		return &lifecycle.Failure{Cause: err, Code: release.Code, Stage: release.Stage, OverridesCancellation: true}
	}
	var failure *windowsinput.Error
	if !errors.As(err, &failure) || failure == nil {
		return err
	}
	return &lifecycle.Failure{Cause: err, Code: failure.Code, Stage: failure.Stage}
}

func inputResult(result any, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, inputFailure(err)
	}
	return json.Marshal(result)
}

func (m *Manager) inputSpec(id, runtime string, metadata map[string]any) lifecycle.Spec {
	observed, err := m.foreground()
	if err != nil {
		m.logger.Warn("direct_input_foreground_unavailable", "action_id", id, "error", err)
	}
	return lifecycle.Spec{Action: hostAction(id, runtime, true), Foreground: observed, ForegroundUnavailable: err != nil, Metadata: metadata,
		PanicCode: "INPUT_RUNTIME_PANICKED", PanicStage: "executing-input"}
}

// InvokeDirectKey starts one host-owned foreground-pinned keyboard operation. It uses
// the same controller as Rule-owned key Actions without requiring Rule
// resolution or a package-declared binding.
func (m *Manager) InvokeDirectKey(ctx context.Context, request inputaction.DirectPressRequest) (Invocation, error) {
	if m == nil {
		return Invocation{}, errors.New("Action invocation manager is required")
	}
	if ctx == nil {
		return Invocation{}, errors.New("context is required")
	}
	if err := request.Validate(); err != nil {
		return Invocation{}, fmt.Errorf("validate direct key input request: %w", err)
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		return Invocation{}, fmt.Errorf("encode direct key input request: %w", err)
	}
	var cloned inputaction.DirectPressRequest
	if err := json.Unmarshal(encoded, &cloned); err != nil {
		return Invocation{}, fmt.Errorf("clone direct key input request: %w", err)
	}

	metadata := map[string]any{"operation": request.Operation, "expectedForeground": request.ExpectedForeground}
	// Existing OSD and Event Web consumers strictly decode action.started.
	// Keep keys and character counts in the receipt, and never journal
	// literal text or its offline-guessable digest.
	if request.Operation != "text" {
		digest := sha256.Sum256(encoded)
		metadata["requestDigest"] = hex.EncodeToString(digest[:])
		metadata["holdMs"] = request.HoldMS
		if request.Keys == nil {
			metadata["key"] = request.Key
			metadata["operation"] = "press"
		}
	}
	return m.lifecycle.Start(m.inputSpec(DirectKeyInputActionID, rules.WindowsKeyActionRuntimeV1, metadata), func(ctx context.Context, _ lifecycle.Reporter) (json.RawMessage, error) {
		return inputResult(m.executor.RunDirectKey(ctx, cloned))
	})
}

// InvokeDirectPointer uses the same pointer controller as Rule Actions, but
// does not resolve a Rule, a binding, or an installed Action package.
func (m *Manager) InvokeDirectPointer(ctx context.Context, request pointeraction.DirectClickRequest) (Invocation, error) {
	if m == nil || ctx == nil {
		return Invocation{}, errors.New("Action invocation manager and context are required")
	}
	if err := request.Validate(); err != nil {
		return Invocation{}, fmt.Errorf("validate direct pointer request: %w", err)
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		return Invocation{}, err
	}
	var cloned pointeraction.DirectClickRequest
	if err := json.Unmarshal(encoded, &cloned); err != nil {
		return Invocation{}, err
	}

	digest := sha256.Sum256(encoded)
	spec := m.inputSpec(DirectPointerInputActionID, rules.WindowsPointerActionRuntimeV1, map[string]any{
		"operation": request.Operation, "x": request.X, "y": request.Y, "holdMs": request.HoldMS,
		"toX": request.ToX, "toY": request.ToY, "durationMs": request.DurationMS, "springDrag": request.SpringDrag, "springMove": request.SpringMove, "notches": request.Notches,
		"expectedForeground": request.ExpectedForeground, "requestDigest": hex.EncodeToString(digest[:]),
	})
	if cloned.Operation == windowsinput.PointerDragOperation {
		cloned.DragTrace = &windowsinput.DragTrace{}
		spec.Diagnostics = map[string]any{"drag": cloned.DragTrace}
	}
	return m.lifecycle.Start(spec, func(ctx context.Context, _ lifecycle.Reporter) (json.RawMessage, error) {
		return inputResult(m.executor.RunDirectPointer(ctx, cloned))
	})
}

// InvokeStarlark starts one host-owned ephemeral Starlark Action. The package
// runs in the WindowsAgent process context and is intentionally independent of
// foreground Rule resolution.
func (m *Manager) InvokeStarlark(ctx context.Context, pkg *windowsautomation.Package, inputs map[string]any) (Invocation, error) {
	if m == nil {
		return Invocation{}, errors.New("Action invocation manager is required")
	}
	if ctx == nil || pkg == nil || inputs == nil {
		return Invocation{}, errors.New("context, Starlark package, and inputs object are required")
	}
	if err := pkg.ValidateInputs(inputs); err != nil {
		return Invocation{}, fmt.Errorf("validate ephemeral Starlark inputs: %w", err)
	}
	clonedInputs, err := cloneInputs(inputs)
	if err != nil {
		return Invocation{}, fmt.Errorf("clone ephemeral Starlark inputs: %w", err)
	}
	observed, err := m.foreground()
	if err != nil {
		return Invocation{}, fmt.Errorf("resolve foreground before ephemeral Starlark Action: %w", err)
	}

	return m.lifecycle.Start(lifecycle.Spec{Action: hostAction(EphemeralStarlarkActionID, windowsautomation.RuntimeID, true),
		Foreground: observed, PanicCode: "AUTOMATION_RUNTIME_PANICKED", PanicStage: "executing-action",
		Metadata: map[string]any{"packageDigest": pkg.Digest, "packageVersion": pkg.Manifest.Version}},
		func(ctx context.Context, reporter lifecycle.Reporter) (json.RawMessage, error) {
			out, err := m.automation.Run(ctx, pkg, clonedInputs, reporter)
			var failure *windowsautomation.Error
			if errors.As(err, &failure) {
				err = &lifecycle.Failure{Cause: err, Code: failure.Code, Stage: failure.Stage}
			}
			return out, inputFailure(err)
		})
}

// InvokeExecution starts one host-owned ephemeral Windows execution. It runs
// in the WindowsAgent process context and is independent of Rule resolution.
func (m *Manager) InvokeExecution(ctx context.Context, request windowsexec.Request) (Invocation, error) {
	if m == nil {
		return Invocation{}, errors.New("Action invocation manager is required")
	}
	if ctx == nil {
		return Invocation{}, errors.New("context is required")
	}
	if err := request.Validate(); err != nil {
		return Invocation{}, fmt.Errorf("validate Windows execution request: %w", err)
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		return Invocation{}, fmt.Errorf("encode Windows execution request: %w", err)
	}
	var cloned windowsexec.Request
	if err := json.Unmarshal(encoded, &cloned); err != nil {
		return Invocation{}, fmt.Errorf("clone Windows execution request: %w", err)
	}

	observed, err := m.foreground()
	if err != nil {
		m.logger.Warn("windows_execution_foreground_unavailable", "error", err)
	}
	interruptible := request.Operation != windowsexec.OperationStart
	digest := sha256.Sum256(encoded)
	return m.lifecycle.Start(lifecycle.Spec{Action: hostAction(EphemeralExecutionActionID, windowsexec.RuntimeID, interruptible),
		Foreground: observed, ForegroundUnavailable: err != nil,
		PanicCode: "WINDOWS_EXECUTION_RUNTIME_PANICKED", PanicStage: "executing-execution", OversizedCode: "EXEC_RESULT_TOO_LARGE",
		KeepReceipt: !interruptible,
		Metadata:    map[string]any{"operation": request.Operation, "requestDigest": hex.EncodeToString(digest[:]), "foregroundAvailable": err == nil}},
		func(ctx context.Context, _ lifecycle.Reporter) (json.RawMessage, error) {
			result, err := m.execution.Execute(ctx, cloned)
			if err != nil {
				var failure *windowsexec.Error
				if !errors.As(err, &failure) {
					return nil, err
				}
				return nil, &lifecycle.Failure{Cause: err, Code: failure.Code, Stage: failure.Stage, OverridesCancellation: failure.Code == "EXEC_CANCEL_FAILED", Execution: executionDetails(failure)}
			}
			return json.Marshal(result)
		})
}

func executionDetails(failure *windowsexec.Error) map[string]any {
	if failure.PID == 0 {
		return nil
	}
	details := map[string]any{
		"pid": failure.PID, "durationMs": failure.DurationMS,
		"stdoutBytes": failure.StdoutBytes, "stderrBytes": failure.StderrBytes,
	}
	if failure.OutputLimitBytes != 0 {
		details["maxOutputBytes"] = failure.OutputLimitBytes
	}
	return details
}
