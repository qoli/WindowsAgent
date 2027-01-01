package invocation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"strings"

	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/rules"
)

// Operation receives only its cancellation context and a bounded way to
// report progress. The operation and its inputs are never kept in history.
type Operation func(context.Context, Reporter) (json.RawMessage, error)

type Reporter interface {
	Emit(context.Context, string, json.RawMessage) (eventstream.Event, error)
	ClaimHandoff(context.Context) error
	ID() string
}

// Failure carries capability-specific error evidence across the lifecycle
// boundary. A failed cleanup can take precedence over a stop request.
type Failure struct {
	Cause                 error
	Code, Stage           string
	Execution             map[string]any
	OverridesCancellation bool
}

func (f *Failure) Error() string { return f.Cause.Error() }
func (f *Failure) Unwrap() error { return f.Cause }

func (r *run) ID() string { return r.identity }

func (r *run) ClaimHandoff(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if r.handoff {
		return errors.New("handoff already claimed")
	}
	r.handoff = true
	return nil
}

func (r *run) execute(spec Spec, op Operation) {
	defer r.manager.wg.Done()
	defer r.cancel()
	output, err := r.call(spec, op)
	r.commitMu.Lock()
	defer r.commitMu.Unlock()
	defer r.manager.release(r.action.RuleID, r.identity)
	r.mu.Lock()
	cancelled := r.ctx.Err() != nil && !r.handoff && !(spec.KeepReceipt && err == nil)
	r.mu.Unlock()
	kind, payload := terminal(r.action.Execution.Lifecycle, output, err, cancelled)
	if len(spec.Diagnostics) > 0 {
		payload["diagnostics"] = spec.Diagnostics
	}
	r.finish(kind, payload, spec.OversizedCode)
	r.manager.retire(r)
}

func (r *run) call(spec Spec, op Operation) (output json.RawMessage, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			cause := fmt.Errorf("Action runtime panicked: %v", rec)
			r.manager.logger.Error("action_runtime_panicked", "invocation_id", r.identity, "action_id", r.action.ID, "error", cause, "stack", string(debug.Stack()))
			err = &Failure{Cause: cause, Code: spec.PanicCode, Stage: spec.PanicStage, OverridesCancellation: true}
		}
	}()
	return op(r.ctx, r)
}

func terminal(lifecycle string, output json.RawMessage, err error, cancelled bool) (string, map[string]any) {
	var failure *Failure
	errors.As(err, &failure)
	switch {
	case cancelled && (failure == nil || !failure.OverridesCancellation):
		return "action.cancelled", map[string]any{"state": StateCancelled}
	case err != nil:
	case lifecycle == rules.LifecycleLoop:
		err = errors.New("loop streaming Action returned without cancellation")
	case !json.Valid(output):
		err = errors.New("linear streaming Action returned invalid output")
	default:
		return "action.completed", map[string]any{"state": StateCompleted, "output": output}
	}
	payload := map[string]any{"state": StateFailed, "error": err.Error()}
	if failure != nil {
		if failure.Code != "" {
			payload["errorCode"], payload["errorStage"] = failure.Code, failure.Stage
		}
		if failure.Execution != nil {
			payload["execution"] = failure.Execution
		}
	}
	return "action.failed", payload
}

func (r *run) Emit(ctx context.Context, eventType string, payload json.RawMessage) (eventstream.Event, error) {
	if !strings.HasPrefix(eventType, "action.") || eventType == "action.started" || eventType == "action.completed" ||
		eventType == "action.failed" || eventType == "action.cancelled" {
		return eventstream.Event{}, errors.New("streaming Action event type must be a non-terminal action.* type")
	}
	if len(payload) == 0 || !json.Valid(payload) {
		return eventstream.Event{}, errors.New("streaming Action event payload must be valid JSON")
	}
	return r.appendEvent(ctx, eventType, payload)
}

func (r *run) appendEvent(ctx context.Context, eventType string, payload any) (eventstream.Event, error) {
	r.eventMu.Lock()
	defer r.eventMu.Unlock()
	if r.sealed {
		return eventstream.Event{}, errors.New("invocation already ended")
	}
	return r.appendLocked(ctx, eventType, payload)
}
