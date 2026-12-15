package pointeraction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

type Driver interface {
	Gesture(context.Context, windowsinput.PointerGesture) (windowsinput.PointerEvidence, error)
	ClickReference(context.Context, windowsinput.PointerClickRequest) (windowsinput.PointerEvidence, error)
	ClickCurrent(context.Context, windowsinput.CurrentPointerClickRequest) (windowsinput.PointerEvidence, error)
	ClickScreen(context.Context, windowsinput.ScreenPointerClickRequest) (windowsinput.PointerEvidence, error)
}

type KeyboardGuard interface {
	WithIdleKeyboard(func() error) error
}

type Controller struct {
	keyboard   KeyboardGuard
	mu         sync.Mutex
	driver     Driver
	foreground func() (foreground.Info, error)
}

func NewController(driver Driver, snapshot func() (foreground.Info, error)) (*Controller, error) {
	return NewControllerWithKeyboard(driver, snapshot, nil)
}

func NewControllerWithKeyboard(driver Driver, snapshot func() (foreground.Info, error), keyboard KeyboardGuard) (*Controller, error) {
	if driver == nil || snapshot == nil {
		return nil, errors.New("pointer driver and foreground resolver are required")
	}
	return &Controller{driver: driver, foreground: snapshot, keyboard: keyboard}, nil
}

func (c *Controller) Run(ctx context.Context, pkg *Package, inputs map[string]any, ruleID string) (json.RawMessage, error) {
	if err := pkg.ValidateInput(inputs); err != nil {
		return nil, fmt.Errorf("validate pointer Action inputs: %w", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	holdMS := 40
	var err error
	if value, ok := inputs["holdMs"]; ok {
		holdMS, err = integer(value)
		if err != nil {
			return nil, err
		}
	}
	before, err := c.foreground()
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(before.ExecutableName, ruleID) {
		return nil, fmt.Errorf("foreground executable is %q, expected owning Rule %q", before.ExecutableName, ruleID)
	}
	if value, ok := inputs["expectedProcessId"]; ok {
		pid, parseErr := integer(value)
		if parseErr != nil || pid <= 0 || pid != int(before.ProcessID) {
			return nil, errors.New("foreground process changed since observation")
		}
	}
	current, err := c.foreground()
	if err != nil {
		return nil, err
	}
	if before.ProcessID != current.ProcessID || !strings.EqualFold(current.ExecutableName, ruleID) {
		return nil, errors.New("foreground process changed before pointer injection")
	}
	if pkg.Manifest.Operation == OperationMoveScreen {
		return c.moveScreen(ctx, pkg, inputs, foreground.IdentityOf(before))
	}
	if pkg.Manifest.Operation == OperationScrollScreen {
		return c.scrollScreen(ctx, pkg, inputs, foreground.IdentityOf(before))
	}
	var evidence windowsinput.PointerEvidence
	result := map[string]any{"schemaVersion": 1, "button": "LEFT"}
	switch pkg.Manifest.Operation {
	case OperationCtrlClickCurrent:
		return c.ctrlClick(ctx, pkg, inputs, foreground.IdentityOf(before))
	case OperationClickReference:
		x, coordinateErr := integer(inputs["x"])
		if coordinateErr != nil {
			return nil, coordinateErr
		}
		y, coordinateErr := integer(inputs["y"])
		if coordinateErr != nil {
			return nil, coordinateErr
		}
		evidence, err = c.driver.ClickReference(ctx, windowsinput.PointerClickRequest{ReferenceX: x, ReferenceY: y, Hold: time.Duration(holdMS) * time.Millisecond,
			BeforeButtonDown: func() error { return c.validateBeforeButtonDown(foreground.IdentityOf(before)) }})
		result["coordinateSpace"] = "reference-1920x1080-centered"
		result["x"] = evidence.ReferenceX
		result["y"] = evidence.ReferenceY
		result["viewportX"] = evidence.ViewportX
		result["viewportY"] = evidence.ViewportY
		result["viewportWidth"] = evidence.ViewportWidth
		result["viewportHeight"] = evidence.ViewportHeight
	case OperationClickCurrentPosition:
		evidence, err = c.driver.ClickCurrent(ctx, windowsinput.CurrentPointerClickRequest{Hold: time.Duration(holdMS) * time.Millisecond})
		result["coordinateSpace"] = "current-primary-screen-position"
	default:
		return nil, fmt.Errorf("unsupported pointer Action operation %q", pkg.Manifest.Operation)
	}
	if err != nil {
		return nil, err
	}
	result["backend"] = evidence.Backend
	result["screenX"] = evidence.ScreenX
	result["screenY"] = evidence.ScreenY
	result["screenWidth"] = evidence.ScreenWidth
	result["screenHeight"] = evidence.ScreenHeight
	result["holdMs"] = holdMS
	if err := pkg.ValidateOutput(result); err != nil {
		return nil, err
	}
	return json.Marshal(result)
}

func (c *Controller) validateBeforeButtonDown(expected foreground.Identity) error {
	current, err := c.foreground()
	if err != nil {
		return &windowsinput.Error{Code: "INPUT_FOREGROUND_UNAVAILABLE", Stage: "revalidating-foreground-before-button-down", Cause: err}
	}
	if !expected.Matches(current) {
		return &windowsinput.Error{Code: "INPUT_FOREGROUND_CHANGED", Stage: "revalidating-foreground-before-button-down", Cause: errors.New("foreground process changed after pointer movement")}
	}
	return nil
}

func integer(v any) (int, error) {
	switch n := v.(type) {
	case float64:
		return int(n), nil
	case int:
		return n, nil
	case int64:
		return int(n), nil
	case json.Number:
		i, e := n.Int64()
		return int(i), e
	default:
		return 0, errors.New("pointer coordinate must be an integer")
	}
}

// moveScreen keeps the same input lock and identity guard as Rule clicks.
// The driver independently samples the cursor after moving it.
func (c *Controller) moveScreen(ctx context.Context, pkg *Package, inputs map[string]any, expected foreground.Identity) (json.RawMessage, error) {
	x, err := integer(inputs["x"])
	if err != nil {
		return nil, err
	}
	y, err := integer(inputs["y"])
	if err != nil {
		return nil, err
	}
	if _, hasHold := inputs["holdMs"]; hasHold || x < 0 || y < 0 {
		return nil, errors.New("move-screen requires only nonnegative x and y")
	}
	evidence, err := c.driver.Gesture(ctx, windowsinput.PointerGesture{
		Operation: windowsinput.PointerMoveOperation, X: x, Y: y,
		RecheckUnchangedMove: true,
		CheckForeground:      func() error { return c.validateBeforeButtonDown(expected) },
	})
	if err != nil {
		return nil, err
	}
	return screenResult(pkg, x, y, 0, evidence)
}

func screenResult(pkg *Package, x, y, notches int, evidence windowsinput.PointerEvidence) (json.RawMessage, error) {
	if err := verifyScreenReadback(pkg.Manifest.Operation, x, y, evidence); err != nil {
		return nil, err
	}
	state := evidence.Observed
	result := map[string]any{
		"schemaVersion": 1, "operation": pkg.Manifest.Operation, "backend": evidence.Backend,
		"screenWidth": evidence.ScreenWidth, "screenHeight": evidence.ScreenHeight,
		"x": x, "y": y, "observedX": state.X, "observedY": state.Y,
	}
	if pkg.Manifest.Operation == OperationScrollScreen {
		result["notches"] = notches
	}
	if err := pkg.ValidateOutput(result); err != nil {
		return nil, err
	}
	return json.Marshal(result)
}

// Use only the samples from the original gesture. Compensation may already
// have moved the cursor by the time a caller inspects the terminal failure.
func verifyScreenReadback(operation string, x, y int, evidence windowsinput.PointerEvidence) error {
	state := evidence.Observed
	code, reason := "INPUT_POINTER_STATE_UNAVAILABLE", "missing"
	if state != nil {
		position := state.X != x || state.Y != y
		buttons := state.LeftDown || state.RightDown || state.MiddleDown
		switch {
		case buttons && position:
			code, reason = "INPUT_POINTER_BUSY", "position+buttons"
		case buttons:
			code, reason = "INPUT_POINTER_BUSY", "buttons"
		case position:
			code, reason = "INPUT_POINTER_MOVED", "position"
		default:
			return nil
		}
	}
	// Keep the established prefix for callers that only receive the
	// nested error string. Never substitute a requested point for a sample.
	message := fmt.Sprintf("%s cursor or button readback mismatch reason=%s requested=(%d,%d)", operation, reason, x, y)
	if before := evidence.BeforeMove; before != nil {
		message += fmt.Sprintf(" before=(%d,%d)", before.X, before.Y)
		if !before.SampledAt.IsZero() {
			message += " beforeAt=" + before.SampledAt.UTC().Format(time.RFC3339Nano)
		}
	}
	if first := evidence.FirstReadback; first != nil {
		message += fmt.Sprintf(" first=(%d,%d) firstAt=%s", first.X, first.Y, first.SampledAt.UTC().Format(time.RFC3339Nano))
	}
	if state == nil {
		message += " observed=unavailable"
	} else {
		message += fmt.Sprintf(" observed=(%d,%d) leftDown=%t rightDown=%t middleDown=%t",
			state.X, state.Y, state.LeftDown, state.RightDown, state.MiddleDown)
		if !state.SampledAt.IsZero() {
			message += " sampledAt=" + state.SampledAt.UTC().Format(time.RFC3339Nano)
		}
	}
	return &windowsinput.Error{Code: code, Stage: "verifying-" + operation, Cause: errors.New(message)}
}
