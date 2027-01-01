package windowsinput

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// All points use native pixels on the primary monitor. No operation leaves
// ownership of a pressed button with the caller.
const (
	PointerStateOperation      = "state"
	PointerMoveOperation       = "move"
	PointerDragOperation       = "drag"
	PointerScrollOperation     = "scroll"
	PointerLeftClickOperation  = "click"
	PointerRightClickOperation = "right-click"
)

type PointerGesture struct {
	SpringMove      bool
	SpringDrag      bool
	DragTrace       *DragTrace
	Chord           *ClickChord
	Operation       string
	X, Y, ToX, ToY  int
	Duration        time.Duration
	Notches         int
	CheckForeground func() error
	// RecheckUnchangedMove allows a single extra sample for a button-free
	// move whose first readback still shows the released starting point.
	RecheckUnchangedMove bool
	// BeforeScroll optionally verifies gesture-specific preconditions after
	// the native move and immediately before injection.
	BeforeScroll func() error
}

const moveReadbackDelay = 20 * time.Millisecond

// ValidDragDuration is the playback range supported by the pointer driver.
func ValidDragDuration(d time.Duration) bool {
	return d >= 32*time.Millisecond && d <= 2*time.Second
}

// PointerState records native readback, independent of the requested destination.
// Button bits are physical GetAsyncKeyState high bits, not application state.
type PointerState struct {
	X          int       `json:"x"`
	Y          int       `json:"y"`
	LeftDown   bool      `json:"leftDown"`
	RightDown  bool      `json:"rightDown"`
	MiddleDown bool      `json:"middleDown"`
	SampledAt  time.Time `json:"sampledAt"`
}

type pointerDevice interface {
	sample() (PointerState, error)
	move(x, y int) error
	button(right, down bool) error
	scroll(notches int) error
}

func waitPointer(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}

func runGesture(ctx context.Context, dev pointerDevice, width, height int, g PointerGesture) (PointerEvidence, error) {
	var out PointerEvidence
	if ctx == nil || g.CheckForeground == nil || width <= 0 || height <= 0 {
		return out, errors.New("pointer gesture requires context, foreground check and primary display")
	}
	inBounds := func(x, y int) bool { return x >= 0 && x < width && y >= 0 && y < height }
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := g.CheckForeground(); err != nil {
			return err
		}
		return ctx.Err()
	}
	sample := func() (PointerState, error) {
		state, err := dev.sample()
		if err != nil {
			return state, &Error{Code: "INPUT_POINTER_STATE_UNAVAILABLE", Stage: "sampling-pointer", Cause: err}
		}
		if !inBounds(state.X, state.Y) {
			return state, &Error{Code: "INPUT_POINTER_OUT_OF_BOUNDS", Stage: "sampling-pointer", Cause: errors.New("cursor outside primary display")}
		}
		return state, nil
	}
	backend := "setcursorpos"
	switch g.Operation {
	case PointerStateOperation:
		backend = "getcursorpos-getasynckeystate"
	case PointerMoveOperation:
	case PointerDragOperation:
		if !inBounds(g.ToX, g.ToY) || !ValidDragDuration(g.Duration) {
			return out, errors.New("invalid drag destination or duration")
		}
		if g.DragTrace != nil {
			dev = tracePointer(dev, g.DragTrace, g.Duration)
		}
		backend = BackendSendInputPointer
	case PointerLeftClickOperation, PointerRightClickOperation:
		if g.Duration < time.Millisecond || g.Duration > 2*time.Second {
			return out, errors.New("invalid click hold")
		}
		backend = BackendSendInputPointer
	case PointerScrollOperation:
		if g.Notches == 0 || g.Notches < -12 || g.Notches > 12 {
			return out, errors.New("invalid scroll notches")
		}
		backend = BackendSendInputPointer
	default:
		return out, errors.New("unsupported pointer gesture")
	}
	if err := check(); err != nil {
		return out, err
	}
	state, err := sample()
	if err != nil {
		return out, err
	}
	x, y := state.X, state.Y
	var beforeMove, firstReadback *PointerState
	if g.Operation != PointerStateOperation {
		if !inBounds(g.X, g.Y) {
			return out, fmt.Errorf("pointer position (%d,%d) outside %dx%d", g.X, g.Y, width, height)
		}
		if err := requireButtonsUp(state); err != nil {
			return out, err
		}
		if g.Operation == PointerMoveOperation {
			initial := state
			beforeMove = &initial
		}
		if err := check(); err != nil {
			return out, err
		}
		if g.SpringMove {
			err = approachPointer(ctx, dev, state, g, width, height, check, sample)
		} else {
			err = dev.move(g.X, g.Y)
		}
		if err != nil {
			return out, err
		}
		x, y = g.X, g.Y
		if g.Operation != PointerMoveOperation {
			err = clickAfterPointerMove(ctx, check, func() error {
				start, err := sample()
				if err != nil {
					return err
				}
				if err := requireButtonsUp(start); err != nil {
					return err
				}
				if start.X != g.X || start.Y != g.Y {
					return &Error{Code: "INPUT_POINTER_MOVED", Stage: "checking-pointer-position", Cause: errors.New("cursor moved before input")}
				}
				if err := check(); err != nil {
					return err
				}
				if g.Operation == PointerScrollOperation {
					if g.BeforeScroll != nil {
						if err := g.BeforeScroll(); err != nil {
							return err
						}
						if err := ctx.Err(); err != nil {
							return err
						}
					}
					return dev.scroll(g.Notches)
				}
				return heldGesture(ctx, dev, g, check)
			})
			if err != nil {
				return out, err
			}
			// A left click may legitimately activate another window. Preserve
			// ClickScreen's pre-down focus boundary and commanded-only receipt.
			if g.Operation == PointerLeftClickOperation {
				return PointerEvidence{Backend: backend, ScreenX: x, ScreenY: y, ScreenWidth: width, ScreenHeight: height, HoldMS: g.Duration.Milliseconds()}, nil
			}
			if g.Operation == PointerDragOperation {
				x, y = g.ToX, g.ToY
			}
		}
		state, err = sample()
		if err != nil {
			return out, err
		}
		// Keep the same pointer lock and native coordinate context. Never
		// send another move or wait through drift or a pressed button.
		if g.RecheckUnchangedMove && beforeMove != nil &&
			(state.X != x || state.Y != y) && state.X == beforeMove.X && state.Y == beforeMove.Y &&
			!state.LeftDown && !state.RightDown && !state.MiddleDown {
			first := state
			firstReadback = &first
			if err := check(); err != nil {
				return out, err
			}
			if err := waitPointer(ctx, moveReadbackDelay); err != nil {
				return out, err
			}
			if err := check(); err != nil {
				return out, err
			}
			state, err = sample()
			if err != nil {
				return out, err
			}
			if !state.SampledAt.After(first.SampledAt) {
				return out, &Error{Code: "INPUT_POINTER_STATE_UNAVAILABLE", Stage: "sampling-pointer", Cause: errors.New("move readback did not advance")}
			}
		}
	}
	if err := check(); err != nil {
		return out, err
	}
	return PointerEvidence{Backend: backend, ScreenX: x, ScreenY: y, ScreenWidth: width, ScreenHeight: height,
		BeforeMove: beforeMove, FirstReadback: firstReadback, Observed: &state}, nil
}

func requireButtonsUp(s PointerState) error {
	if s.LeftDown || s.RightDown || s.MiddleDown {
		return &Error{Code: "INPUT_POINTER_BUSY", Stage: "checking-pointer-buttons", Cause: errors.New("a mouse button is already pressed")}
	}
	return nil
}

// Compensation bypasses both cancellation and the foreground guard. Release
// once, even if a path step fails or cancellation races the last step.
func heldGesture(ctx context.Context, dev pointerDevice, g PointerGesture, check func() error) (err error) {
	right := g.Operation == PointerRightClickOperation
	if err = dev.button(right, true); err != nil {
		return err
	}
	defer func() {
		if release := dev.button(right, false); release != nil {
			err = errors.Join(err, &ReleaseError{Cause: release})
		}
	}()
	if right || g.Operation == PointerLeftClickOperation {
		return waitPointer(ctx, g.Duration)
	}
	steps := int(g.Duration / (16 * time.Millisecond))
	start := time.Now()
	for i := 1; i <= steps; i++ {
		if err = waitPointer(ctx, time.Until(start.Add(g.Duration*time.Duration(i)/time.Duration(steps)))); err != nil {
			return err
		}
		if err = check(); err != nil {
			return err
		}
		x := g.X + (g.ToX-g.X)*i/steps
		y := g.Y + (g.ToY-g.Y)*i/steps
		if g.SpringDrag {
			x, y = springPoint(g.X, g.Y, g.ToX, g.ToY, float64(i)/float64(steps))
		}
		if err = dev.move(x, y); err != nil {
			return err
		}
	}
	return waitPointer(ctx, 16*time.Millisecond)
}
