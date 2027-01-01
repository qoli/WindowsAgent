package pointeraction

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

const DirectSchemaVersion = 1
const OperationClickScreen = windowsinput.PointerLeftClickOperation

// DirectClickRequest is the direct pointer v1 request (including gestures). Coordinates
// are native primary-monitor pixels, never Rule reference coordinates.
type DirectClickRequest struct {
	SpringMove         bool                     `json:"springMove,omitempty"`
	SpringDrag         bool                     `json:"springDrag,omitempty"`
	DragTrace          *windowsinput.DragTrace  `json:"-"` // Host-owned, never supplied over HTTP.
	SchemaVersion      uint32                   `json:"schemaVersion"`
	ExpectedForeground foreground.Identity      `json:"expectedForeground"`
	Operation          string                   `json:"operation"`
	X                  *int                     `json:"x,omitempty"`
	Y                  *int                     `json:"y,omitempty"`
	HoldMS             uint32                   `json:"holdMs,omitempty"`
	ToX                *int                     `json:"toX,omitempty"`
	ToY                *int                     `json:"toY,omitempty"`
	DurationMS         uint32                   `json:"durationMs,omitempty"`
	Notches            int                      `json:"notches,omitempty"`
	Chord              *windowsinput.ClickChord `json:"chord,omitempty"`
}

func (request DirectClickRequest) Validate() error {
	if request.SchemaVersion != DirectSchemaVersion {
		return errors.New("direct pointer schemaVersion must equal 1")
	}
	if err := request.ExpectedForeground.Validate(); err != nil {
		return err
	}
	if (request.Operation == windowsinput.PointerModifiedClickOperation) != (request.Chord != nil) ||
		request.Chord != nil && !request.Chord.Valid() {
		return errors.New("modified-click requires a button and ordered physical modifier keys")
	}
	if request.SpringMove {
		switch request.Operation {
		case OperationClickScreen, windowsinput.PointerRightClickOperation, windowsinput.PointerModifiedClickOperation, windowsinput.PointerMoveOperation, windowsinput.PointerDragOperation:
		default:
			return errors.New("springMove requires move, coordinate click or drag")
		}
	}
	switch request.Operation {
	case OperationClickScreen, OperationClickCurrentPosition, windowsinput.PointerRightClickOperation, windowsinput.PointerModifiedClickOperation:
		if request.HoldMS < 1 || request.HoldMS > 2000 {
			return errors.New("direct pointer holdMs must be between 1 and 2000")
		}
	case windowsinput.PointerMoveOperation, windowsinput.PointerStateOperation, windowsinput.PointerDragOperation, windowsinput.PointerScrollOperation:
		if request.HoldMS != 0 {
			return errors.New("holdMs applies only to clicks")
		}
	default:
		return errors.New("unknown direct pointer operation")
	}
	if request.Operation == OperationClickCurrentPosition || request.Operation == windowsinput.PointerStateOperation {
		if request.X != nil || request.Y != nil {
			return errors.New("current-position operations forbid x and y")
		}
	} else if request.X == nil || request.Y == nil || *request.X < 0 || *request.Y < 0 {
		return errors.New("nonnegative native primary-screen x and y required")
	}
	if request.Operation == windowsinput.PointerDragOperation {
		if request.ToX == nil || request.ToY == nil || *request.ToX < 0 || *request.ToY < 0 ||
			!windowsinput.ValidDragDuration(time.Duration(request.DurationMS)*time.Millisecond) {
			return errors.New("drag requires a nonnegative toX and toY destination and durationMs between 32 and 2000")
		}
	} else if request.SpringDrag || request.ToX != nil || request.ToY != nil || request.DurationMS != 0 {
		return errors.New("toX, toY, springDrag and durationMs apply only to drag")
	}
	if request.Operation == windowsinput.PointerScrollOperation {
		if request.Notches == 0 || request.Notches < -12 || request.Notches > 12 {
			return errors.New("scroll requires nonzero notches between -12 and 12")
		}
	} else if request.Notches != 0 {
		return errors.New("notches applies only to scroll")
	}
	return nil
}

type DirectClickResult struct {
	SpringMove      bool                           `json:"springMove,omitempty"`
	SpringDrag      bool                           `json:"springDrag,omitempty"`
	SchemaVersion   uint32                         `json:"schemaVersion"`
	Operation       string                         `json:"operation"`
	Foreground      foreground.Identity            `json:"foreground"`
	Button          string                         `json:"button,omitempty"`
	CoordinateSpace string                         `json:"coordinateSpace"`
	Backend         string                         `json:"backend"`
	ScreenX         int                            `json:"screenX"`
	ScreenY         int                            `json:"screenY"`
	ScreenWidth     int                            `json:"screenWidth"`
	ScreenHeight    int                            `json:"screenHeight"`
	HoldMS          int64                          `json:"holdMs,omitempty"`
	DurationMS      uint32                         `json:"durationMs,omitempty"`
	Notches         int                            `json:"notches,omitempty"`
	Observed        *windowsinput.PointerState     `json:"observed,omitempty"`
	Modified        *windowsinput.ModifierEvidence `json:"modified,omitempty"`
}

func (c *Controller) ClickDirect(ctx context.Context, request DirectClickRequest) (DirectClickResult, error) {
	if c == nil || ctx == nil {
		return DirectClickResult{}, errors.New("pointer controller and context are required")
	}
	if err := request.Validate(); err != nil {
		return DirectClickResult{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return DirectClickResult{}, err
	}
	before, err := c.foreground()
	if err != nil {
		return DirectClickResult{}, &windowsinput.Error{Code: "INPUT_FOREGROUND_UNAVAILABLE", Stage: "resolving-foreground", Cause: err}
	}
	if !request.ExpectedForeground.Matches(before) {
		return DirectClickResult{}, &windowsinput.Error{Code: "INPUT_FOREGROUND_MISMATCH", Stage: "validating-foreground", Cause: errors.New("foreground process does not match expectedForeground")}
	}
	current, err := c.foreground()
	if err != nil {
		return DirectClickResult{}, &windowsinput.Error{Code: "INPUT_FOREGROUND_UNAVAILABLE", Stage: "revalidating-foreground", Cause: err}
	}
	if !request.ExpectedForeground.Matches(current) {
		return DirectClickResult{}, &windowsinput.Error{Code: "INPUT_FOREGROUND_CHANGED", Stage: "revalidating-foreground", Cause: errors.New("foreground process changed before pointer injection")}
	}
	var evidence windowsinput.PointerEvidence
	button := "LEFT"
	switch {
	case request.Operation == OperationClickScreen && !request.SpringMove:
		evidence, err = c.driver.ClickScreen(ctx, windowsinput.ScreenPointerClickRequest{X: *request.X, Y: *request.Y, Hold: time.Duration(request.HoldMS) * time.Millisecond,
			BeforeButtonDown: func() error { return c.validateBeforeButtonDown(request.ExpectedForeground) }})
	case request.Operation == OperationClickCurrentPosition:
		evidence, err = c.driver.ClickCurrent(ctx, windowsinput.CurrentPointerClickRequest{Hold: time.Duration(request.HoldMS) * time.Millisecond})
	default:
		gesture := windowsinput.PointerGesture{SpringMove: request.SpringMove, Operation: request.Operation, Notches: request.Notches, CheckForeground: func() error {
			info, err := c.foreground()
			if err != nil {
				return &windowsinput.Error{Code: "INPUT_FOREGROUND_UNAVAILABLE", Stage: "checking-pointer-foreground", Cause: err}
			}
			if !request.ExpectedForeground.Matches(info) {
				return &windowsinput.Error{Code: "INPUT_FOREGROUND_CHANGED", Stage: "checking-pointer-foreground", Cause: errors.New("foreground changed during pointer operation")}
			}
			return nil
		}}
		if request.X != nil {
			gesture.X, gesture.Y = *request.X, *request.Y
		}
		switch request.Operation {
		case windowsinput.PointerDragOperation:
			gesture.SpringDrag = request.SpringDrag
			gesture.DragTrace = request.DragTrace
			gesture.ToX, gesture.ToY = *request.ToX, *request.ToY
			gesture.Duration = time.Duration(request.DurationMS) * time.Millisecond
		case OperationClickScreen:
			gesture.Duration = time.Duration(request.HoldMS) * time.Millisecond
		case windowsinput.PointerRightClickOperation:
			button = "RIGHT"
			gesture.Duration = time.Duration(request.HoldMS) * time.Millisecond
		case windowsinput.PointerModifiedClickOperation:
			button = request.Chord.Button
			gesture.Chord = request.Chord
			gesture.Duration = time.Duration(request.HoldMS) * time.Millisecond
		default:
			button = ""
		}
		if gesture.Chord != nil {
			evidence, err = c.modifiedClick(ctx, gesture)
		} else {
			evidence, err = c.driver.Gesture(ctx, gesture)
		}
	}
	if err != nil {
		code, stage := "INPUT_INJECTION_FAILED", "injecting-input"
		var releaseError *windowsinput.ReleaseError
		if errors.As(err, &releaseError) {
			code, stage = "INPUT_RELEASE_FAILED", "releasing-input"
		} else {
			var inputError *windowsinput.Error
			if errors.As(err, &inputError) {
				return DirectClickResult{}, err
			}
		}
		return DirectClickResult{}, &windowsinput.Error{Code: code, Stage: stage, Cause: fmt.Errorf("direct pointer %s: %w", request.Operation, err)}
	}
	return DirectClickResult{SchemaVersion: DirectSchemaVersion, Operation: request.Operation, Foreground: foreground.IdentityOf(current),
		Button: button, CoordinateSpace: "native-primary-screen", Backend: evidence.Backend, ScreenX: evidence.ScreenX, ScreenY: evidence.ScreenY,
		ScreenWidth: evidence.ScreenWidth, ScreenHeight: evidence.ScreenHeight, HoldMS: int64(request.HoldMS), DurationMS: request.DurationMS, SpringDrag: request.SpringDrag, SpringMove: request.SpringMove, Notches: request.Notches, Observed: evidence.Observed, Modified: evidence.Modified}, nil
}

// The caller holds the pointer lock. This order matches the internal Rule
// gestures and prevents a concurrent key operation between move and release.
func (c *Controller) modifiedClick(ctx context.Context, g windowsinput.PointerGesture) (windowsinput.PointerEvidence, error) {
	var evidence windowsinput.PointerEvidence
	conflict := func(err error) error {
		return &windowsinput.Error{Code: "INPUT_KEY_CONFLICT", Stage: "preflighting-input", Cause: err}
	}
	if c.keyboard == nil {
		return evidence, conflict(errors.New("modified click needs an idle keyboard guard"))
	}
	entered := false
	err := c.keyboard.WithIdleKeyboard(func() error {
		entered = true
		if err := ctx.Err(); err != nil {
			return err
		}
		var cause error
		evidence, cause = c.driver.Gesture(ctx, g)
		return cause
	})
	if !entered {
		return evidence, conflict(errors.Join(errors.New("modified click could not acquire keyboard"), err))
	}
	if err != nil {
		return evidence, err
	}
	if evidence.Backend != windowsinput.BackendSendInputPointer || evidence.ScreenX != g.X || evidence.ScreenY != g.Y ||
		evidence.HoldMS != g.Duration.Milliseconds() || !evidence.Modified.Matches(*g.Chord) {
		return evidence, &windowsinput.Error{Code: "INPUT_MODIFIER_MISMATCH", Stage: "verifying-modified-click", Cause: errors.New("missing or mismatched modified click evidence")}
	}
	return evidence, verifyScreenReadback(g.Operation, g.X, g.Y, evidence)
}
