package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/scriptlaunch"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
	"go.starlark.net/syntax"
)

type Caller interface {
	Call(context.Context, string, map[string]any) (json.RawMessage, error)
}

type Reporter interface {
	Emit(context.Context, string, json.RawMessage) (eventstream.Event, error)
}

type Runner struct {
	Sleep func(context.Context, time.Duration) error
	Now   func() time.Time
}

const (
	maxFailureActions       = 8
	defaultFailureTimeoutMS = 5000
	minimumFailureTimeoutMS = 100
	maximumFailureTimeoutMS = 30000
)

const (
	ActivityEventType = "action.activity"
	maxActivityRunes  = 160
)

type deferredAction struct {
	id       string
	inputs   map[string]any
	critical bool
	timeout  time.Duration
}

func (r Runner) Run(ctx context.Context, pkg *Package, inputs map[string]any, caller Caller, reporter Reporter) (output json.RawMessage, runErr error) {
	if ctx == nil || pkg == nil || caller == nil || reporter == nil {
		return nil, errors.New("context, streaming Action package, child caller, and reporter are required")
	}
	if inputs == nil {
		return nil, errors.New("streaming Action inputs object is required")
	}
	if err := pkg.ValidateInput(inputs); err != nil {
		return nil, fmt.Errorf("streaming Action input schema: %w", err)
	}
	sleep := r.Sleep
	if sleep == nil {
		sleep = sleepContext
	}
	now := r.Now
	if now == nil {
		now = time.Now
	}
	host := &host{ctx: ctx, pkg: pkg, caller: caller, reporter: reporter, sleepFn: sleep, nowFn: now, startedAt: now()}
	defer func() {
		if runErr == nil || len(host.failureActions) == 0 {
			return
		}
		if cleanupErr := host.runFailureActions(context.WithoutCancel(ctx)); cleanupErr != nil {
			runErr = errors.Join(runErr, fmt.Errorf("streaming Action failure compensation: %w", cleanupErr))
		}
	}()
	thread := &starlark.Thread{Name: pkg.Manifest.Title}
	thread.SetMaxExecutionSteps(pkg.Manifest.Limits.MaxSteps)
	thread.Print = func(*starlark.Thread, string) {}
	var cancelOnce sync.Once
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			cancelOnce.Do(func() { thread.Cancel(ctx.Err().Error()) })
		case <-done:
		}
	}()
	defer close(done)
	globals, err := starlark.ExecFileOptions(&syntax.FileOptions{While: true}, thread, pkg.Manifest.Entrypoint, pkg.Script, host.predeclared())
	if err != nil {
		return nil, runtimeError(ctx, err)
	}
	entrypoint, exists := globals["main"]
	if !exists {
		return nil, errors.New("streaming Action main(ctx) is required")
	}
	callable, ok := entrypoint.(starlark.Callable)
	if !ok {
		return nil, errors.New("streaming Action main must be callable")
	}
	inputValue, err := toStarlark(inputs)
	if err != nil {
		return nil, fmt.Errorf("convert streaming Action inputs: %w", err)
	}
	contextValue := starlarkstruct.FromStringDict(starlark.String("action_context"), starlark.StringDict{"inputs": inputValue})
	value, err := starlark.Call(thread, callable, starlark.Tuple{contextValue}, nil)
	if err != nil {
		return nil, runtimeError(ctx, err)
	}
	nativeOutput, err := fromStarlark(value)
	if err != nil {
		return nil, fmt.Errorf("convert streaming Action output: %w", err)
	}
	if err := pkg.ValidateOutput(nativeOutput); err != nil {
		return nil, fmt.Errorf("streaming Action output schema: %w", err)
	}
	encoded, err := json.Marshal(nativeOutput)
	if err != nil {
		return nil, err
	}
	if uint64(len(encoded)) > pkg.Manifest.Limits.MaxOutputBytes {
		return nil, fmt.Errorf("streaming Action output is %d bytes, limit is %d", len(encoded), pkg.Manifest.Limits.MaxOutputBytes)
	}
	return encoded, nil
}

type host struct {
	ctx            context.Context
	pkg            *Package
	caller         Caller
	reporter       Reporter
	sleepFn        func(context.Context, time.Duration) error
	nowFn          func() time.Time
	startedAt      time.Time
	failureActions []deferredAction
}

func (h *host) predeclared() starlark.StringDict {
	actionModule := starlarkstruct.FromStringDict(starlark.String("action"), starlark.StringDict{
		"call":             starlark.NewBuiltin("action.call", h.call),
		"try_call":         starlark.NewBuiltin("action.try_call", h.tryCall),
		"on_failure":       starlark.NewBuiltin("action.on_failure", h.onFailure),
		"clear_on_failure": starlark.NewBuiltin("action.clear_on_failure", h.clearOnFailure),
	})
	streamModule := starlarkstruct.FromStringDict(starlark.String("stream"), starlark.StringDict{
		"emit":     starlark.NewBuiltin("stream.emit", h.emit),
		"activity": starlark.NewBuiltin("stream.activity", h.activity),
	})
	taskModule := starlarkstruct.FromStringDict(starlark.String("task"), starlark.StringDict{
		"sleep":                starlark.NewBuiltin("task.sleep", h.sleep),
		"elapsed_milliseconds": starlark.NewBuiltin("task.elapsed_milliseconds", h.elapsedMilliseconds),
	})
	return starlark.StringDict{"action": actionModule, "stream": streamModule, "task": taskModule}
}

func (h *host) call(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	actionID, inputMap, err := unpackActionCall("action.call", args, kwargs)
	if err != nil {
		return nil, err
	}
	decoded, err := h.invokeChild(actionID, inputMap)
	if err != nil {
		return nil, err
	}
	return toStarlark(decoded)
}

func (h *host) tryCall(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	actionID, inputMap, err := unpackActionCall("action.try_call", args, kwargs)
	if err != nil {
		return nil, err
	}
	decoded, err := h.invokeChild(actionID, inputMap)
	if err != nil {
		if h.ctx.Err() != nil {
			// Let runtimeError retain any failed release across cancellation.
			return nil, err
		}
		return toStarlark(map[string]any{
			"ok":        false,
			"output":    nil,
			"error":     err.Error(),
			"errorCode": captureErrorCode(err),
		})
	}
	return toStarlark(map[string]any{
		"ok":        true,
		"output":    decoded,
		"error":     nil,
		"errorCode": nil,
	})
}

func (h *host) onFailure(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	actionID, inputMap, critical, timeout, err := unpackFailureAction(args, kwargs)
	if err != nil {
		return nil, err
	}
	if len(h.failureActions) >= maxFailureActions {
		return nil, fmt.Errorf("action.on_failure supports at most %d registrations", maxFailureActions)
	}
	h.failureActions = append(h.failureActions, deferredAction{id: actionID, inputs: inputMap, critical: critical, timeout: timeout})
	return starlark.MakeInt(len(h.failureActions)), nil
}

func (h *host) clearOnFailure(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 0 || len(kwargs) != 0 {
		return nil, errors.New("action.clear_on_failure accepts no arguments")
	}
	h.failureActions = nil
	return starlark.None, nil
}

func (h *host) runFailureActions(ctx context.Context) error {
	var result error
	for _, critical := range []bool{true, false} {
		for index := len(h.failureActions) - 1; index >= 0; index-- {
			action := h.failureActions[index]
			if action.critical != critical {
				continue
			}
			actionCtx, cancel := context.WithTimeout(ctx, action.timeout)
			_, err := h.caller.Call(actionCtx, action.id, action.inputs)
			cancel()
			if err != nil {
				result = errors.Join(result, fmt.Errorf("child Action %s failed (critical=%t timeout=%s): %w", action.id, action.critical, action.timeout, err))
			}
		}
	}
	return result
}

func unpackFailureAction(args starlark.Tuple, kwargs []starlark.Tuple) (string, map[string]any, bool, time.Duration, error) {
	var actionID string
	var inputs *starlark.Dict
	var critical bool
	timeoutMS := defaultFailureTimeoutMS
	if err := starlark.UnpackArgs("action.on_failure", args, kwargs,
		"id", &actionID, "inputs", &inputs, "critical?", &critical, "timeout_milliseconds?", &timeoutMS); err != nil {
		return "", nil, false, 0, err
	}
	if actionID == "" || strings.TrimSpace(actionID) != actionID || inputs == nil {
		return "", nil, false, 0, errors.New("action.on_failure requires canonical id and inputs object")
	}
	if timeoutMS < minimumFailureTimeoutMS || timeoutMS > maximumFailureTimeoutMS {
		return "", nil, false, 0, fmt.Errorf("action.on_failure timeout_milliseconds must be between %d and %d", minimumFailureTimeoutMS, maximumFailureTimeoutMS)
	}
	native, err := fromStarlark(inputs)
	if err != nil {
		return "", nil, false, 0, err
	}
	inputMap, ok := native.(map[string]any)
	if !ok {
		return "", nil, false, 0, errors.New("action.on_failure inputs must be an object")
	}
	return actionID, inputMap, critical, time.Duration(timeoutMS) * time.Millisecond, nil
}

func captureErrorCode(err error) any {
	var captureErr *capture.Error
	if errors.As(err, &captureErr) && captureErr.Code != "" {
		return captureErr.Code
	}
	var launchErr *scriptlaunch.Error
	if errors.As(err, &launchErr) && launchErr.Code != "" {
		return launchErr.Code
	}
	return nil
}

func unpackActionCall(name string, args starlark.Tuple, kwargs []starlark.Tuple) (string, map[string]any, error) {
	var actionID string
	var inputs *starlark.Dict
	if err := starlark.UnpackArgs(name, args, kwargs, "id", &actionID, "inputs", &inputs); err != nil {
		return "", nil, err
	}
	if actionID == "" || strings.TrimSpace(actionID) != actionID || inputs == nil {
		return "", nil, fmt.Errorf("%s requires canonical id and inputs object", name)
	}
	native, err := fromStarlark(inputs)
	if err != nil {
		return "", nil, err
	}
	inputMap, ok := native.(map[string]any)
	if !ok {
		return "", nil, fmt.Errorf("%s inputs must be an object", name)
	}
	return actionID, inputMap, nil
}

func (h *host) invokeChild(actionID string, inputMap map[string]any) (any, error) {
	output, err := h.caller.Call(h.ctx, actionID, inputMap)
	if err != nil {
		return nil, fmt.Errorf("child Action %s failed: %w", actionID, err)
	}
	var decoded any
	decoder := json.NewDecoder(strings.NewReader(string(output)))
	decoder.UseNumber()
	if err := decoder.Decode(&decoded); err != nil {
		return nil, fmt.Errorf("decode child Action %s output: %w", actionID, err)
	}
	return decoded, nil
}

func (h *host) emit(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var eventType string
	var payload starlark.Value
	if err := starlark.UnpackArgs("stream.emit", args, kwargs, "type", &eventType, "payload", &payload); err != nil {
		return nil, err
	}
	native, err := fromStarlark(payload)
	if err != nil {
		return nil, err
	}
	envelope := map[string]any{"type": eventType, "payload": native}
	if err := h.pkg.ValidateEvent(envelope); err != nil {
		return nil, fmt.Errorf("streaming Action event schema: %w", err)
	}
	encoded, err := json.Marshal(native)
	if err != nil {
		return nil, err
	}
	if uint64(len(encoded)) > h.pkg.Manifest.Limits.MaxEventBytes {
		return nil, fmt.Errorf("streaming Action event payload is %d bytes, limit is %d", len(encoded), h.pkg.Manifest.Limits.MaxEventBytes)
	}
	event, err := h.reporter.Emit(h.ctx, eventType, encoded)
	if err != nil {
		return nil, fmt.Errorf("commit streaming Action event: %w", err)
	}
	return starlark.MakeUint64(event.Sequence), nil
}

func (h *host) activity(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var message, level string
	if err := starlark.UnpackArgs("stream.activity", args, kwargs, "message", &message, "level", &level); err != nil {
		return nil, err
	}
	if message == "" || strings.TrimSpace(message) != message || strings.ContainsAny(message, "\r\n\t") || !utf8.ValidString(message) {
		return nil, errors.New("stream.activity message must be one canonical non-empty line")
	}
	if utf8.RuneCountInString(message) > maxActivityRunes {
		return nil, fmt.Errorf("stream.activity message exceeds %d characters", maxActivityRunes)
	}
	if level != "info" && level != "warning" && level != "error" {
		return nil, errors.New("stream.activity level must equal info, warning, or error")
	}
	encoded, err := json.Marshal(map[string]string{"message": message, "level": level})
	if err != nil {
		return nil, err
	}
	if uint64(len(encoded)) > h.pkg.Manifest.Limits.MaxEventBytes {
		return nil, fmt.Errorf("streaming Action activity payload is %d bytes, limit is %d", len(encoded), h.pkg.Manifest.Limits.MaxEventBytes)
	}
	event, err := h.reporter.Emit(h.ctx, ActivityEventType, encoded)
	if err != nil {
		return nil, fmt.Errorf("commit streaming Action activity: %w", err)
	}
	return starlark.MakeUint64(event.Sequence), nil
}

func (h *host) sleep(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var milliseconds int
	if err := starlark.UnpackArgs("task.sleep", args, kwargs, "milliseconds", &milliseconds); err != nil {
		return nil, err
	}
	if milliseconds < 1 || uint64(milliseconds) > h.pkg.Manifest.Limits.MaxSleepMs {
		return nil, fmt.Errorf("task.sleep milliseconds must be from 1 through %d", h.pkg.Manifest.Limits.MaxSleepMs)
	}
	if err := h.sleepFn(h.ctx, time.Duration(milliseconds)*time.Millisecond); err != nil {
		return nil, err
	}
	return starlark.None, nil
}

func (h *host) elapsedMilliseconds(_ *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if len(args) != 0 || len(kwargs) != 0 {
		return nil, errors.New("task.elapsed_milliseconds accepts no arguments")
	}
	elapsed := h.nowFn().Sub(h.startedAt).Milliseconds()
	if elapsed < 0 {
		elapsed = 0
	}
	return starlark.MakeInt64(elapsed), nil
}

func sleepContext(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func runtimeError(ctx context.Context, err error) error {
	if cancelled := ctx.Err(); cancelled != nil {
		if windowsinput.FindReleaseFailure(err) == nil {
			return cancelled
		}
		if errors.Is(err, cancelled) {
			return err
		}
		return errors.Join(cancelled, err)
	}
	if strings.Contains(err.Error(), "too many steps") {
		return fmt.Errorf("streaming Action step limit exceeded: %w", err)
	}
	return err
}

func toStarlark(value any) (starlark.Value, error) {
	switch value := value.(type) {
	case nil:
		return starlark.None, nil
	case bool:
		return starlark.Bool(value), nil
	case string:
		return starlark.String(value), nil
	case json.Number:
		if integer, err := value.Int64(); err == nil {
			return starlark.MakeInt64(integer), nil
		}
		number, err := value.Float64()
		if err != nil {
			return nil, err
		}
		return finiteFloat(number)
	case int:
		return starlark.MakeInt(value), nil
	case int64:
		return starlark.MakeInt64(value), nil
	case uint64:
		return starlark.MakeUint64(value), nil
	case float64:
		return finiteFloat(value)
	case []any:
		items := make([]starlark.Value, len(value))
		for index, item := range value {
			converted, err := toStarlark(item)
			if err != nil {
				return nil, err
			}
			items[index] = converted
		}
		return starlark.NewList(items), nil
	case map[string]any:
		dict := starlark.NewDict(len(value))
		for key, item := range value {
			converted, err := toStarlark(item)
			if err != nil {
				return nil, err
			}
			if err := dict.SetKey(starlark.String(key), converted); err != nil {
				return nil, err
			}
		}
		return dict, nil
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("unsupported JSON value %T", value)
		}
		var normalized any
		decoder := json.NewDecoder(strings.NewReader(string(encoded)))
		decoder.UseNumber()
		if err := decoder.Decode(&normalized); err != nil {
			return nil, err
		}
		return toStarlark(normalized)
	}
}

func finiteFloat(value float64) (starlark.Value, error) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return nil, errors.New("non-finite number is not JSON-compatible")
	}
	return starlark.Float(value), nil
}

func fromStarlark(value starlark.Value) (any, error) {
	switch value := value.(type) {
	case starlark.NoneType:
		return nil, nil
	case starlark.Bool:
		return bool(value), nil
	case starlark.String:
		return string(value), nil
	case starlark.Int:
		integer, ok := value.Int64()
		if !ok {
			return nil, errors.New("integer is outside signed 64-bit JSON range")
		}
		return integer, nil
	case starlark.Float:
		number := float64(value)
		if math.IsNaN(number) || math.IsInf(number, 0) {
			return nil, errors.New("non-finite number is not JSON-compatible")
		}
		return number, nil
	case *starlark.List:
		result := make([]any, 0, value.Len())
		iterator := value.Iterate()
		defer iterator.Done()
		var item starlark.Value
		for iterator.Next(&item) {
			converted, err := fromStarlark(item)
			if err != nil {
				return nil, err
			}
			result = append(result, converted)
		}
		return result, nil
	case starlark.Tuple:
		result := make([]any, len(value))
		for index, item := range value {
			converted, err := fromStarlark(item)
			if err != nil {
				return nil, err
			}
			result[index] = converted
		}
		return result, nil
	case *starlark.Dict:
		result := make(map[string]any, value.Len())
		for _, pair := range value.Items() {
			key, ok := starlark.AsString(pair[0])
			if !ok {
				return nil, errors.New("JSON object keys must be strings")
			}
			converted, err := fromStarlark(pair[1])
			if err != nil {
				return nil, err
			}
			result[key] = converted
		}
		return result, nil
	default:
		return nil, fmt.Errorf("Starlark %s is not JSON-compatible", value.Type())
	}
}
