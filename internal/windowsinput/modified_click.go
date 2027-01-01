package windowsinput

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

const PointerModifiedClickOperation = "modified-click"

// ClickChord is one button and the literal physical keys to hold over it.
// The caller supplies the final names in press order.
type ClickChord struct {
	Button string   `json:"button"`
	Keys   []string `json:"keys"`
}

func (c ClickChord) Valid() bool {
	if (c.Button != "LEFT" && c.Button != "RIGHT") || len(c.Keys) == 0 || len(c.Keys) > 8 {
		return false
	}
	for i, key := range c.Keys {
		switch key {
		case "Key_LeftControl", "Key_RightControl", "Key_LeftShift", "Key_RightShift",
			"Key_LeftAlt", "Key_RightAlt", "Key_LeftWin", "Key_RightWin":
		default:
			return false
		}
		if slices.Contains(c.Keys[:i], key) {
			return false
		}
	}
	return true
}

// KeyReceipt describes an accepted key-down using its pinned layout.
type KeyReceipt struct {
	Key      string `json:"key"`
	Backend  string `json:"backend"`
	ScanCode uint16 `json:"scanCode"`
	Extended bool   `json:"extended"`
}

type ModifierEvidence struct {
	Keys     []KeyReceipt `json:"keys"`
	Released bool         `json:"released"`
}

func (e *ModifierEvidence) Matches(c ClickChord) bool {
	if e == nil || !c.Valid() || !e.Released || len(e.Keys) != len(c.Keys) {
		return false
	}
	for i, k := range e.Keys {
		if k.Key != c.Keys[i] || k.Backend != BackendSendInputScanCode || k.ScanCode == 0 || k.ScanCode > 255 || RequiresExtendedScanCode(k.Key) && !k.Extended {
			return false
		}
	}
	return true
}

type modifiedDevice interface {
	pointerDevice
	PrepareKey(string) (KeyRequest, error)
	KeyDown(context.Context, KeyRequest) (Evidence, error)
	KeyUp(context.Context, KeyRequest) (Evidence, error)
	modifierDown() bool
}

// The caller owns both input locks and the native primary-screen DPI context.
// Pin every scan code before the first side effect. Only sample for
// conflicts and cleanup. The desktop owns any interpretation of the keys.
func runModifiedClick(ctx context.Context, dev modifiedDevice, width, height int, g PointerGesture) (PointerEvidence, error) {
	if ctx == nil || g.Operation != PointerModifiedClickOperation || g.Chord == nil || !g.Chord.Valid() || g.CheckForeground == nil ||
		g.Duration < time.Millisecond || g.Duration > 2*time.Second {
		return PointerEvidence{}, errors.New("invalid modified click")
	}
	chord := g.Chord
	prepared := make([]KeyRequest, len(chord.Keys))
	for i, key := range chord.Keys {
		k, err := dev.PrepareKey(key)
		if err != nil {
			return PointerEvidence{}, err
		}
		prepared[i] = k
	}
	if dev.modifierDown() {
		return PointerEvidence{}, &Error{Code: "INPUT_KEY_CONFLICT", Stage: "preflighting-input", Cause: errors.New("modifier already down")}
	}
	// One internal move, with the normal in-bounds, button and focus checks.
	out, err := runGesture(ctx, dev, width, height, PointerGesture{Operation: PointerMoveOperation, SpringMove: g.SpringMove, X: g.X, Y: g.Y, CheckForeground: g.CheckForeground})
	if err != nil {
		return PointerEvidence{}, err
	}
	err = clickAfterPointerMove(ctx, g.CheckForeground, func() error {
		return clickWithModifiers(ctx, dev, g, prepared, &out)
	})
	if err != nil {
		return PointerEvidence{}, err
	}
	out.Backend = BackendSendInputPointer
	out.HoldMS = g.Duration.Milliseconds()
	return out, nil
}

func clickWithModifiers(ctx context.Context, dev modifiedDevice, g PointerGesture, prepared []KeyRequest, out *PointerEvidence) (err error) {
	chord := g.Chord
	evidence := &ModifierEvidence{}
	right := chord.Button == "RIGHT"
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := g.CheckForeground(); err != nil {
			return err
		}
		p, err := dev.sample()
		if err != nil {
			return &Error{Code: "INPUT_POINTER_STATE_UNAVAILABLE", Stage: "sampling-pointer", Cause: err}
		}
		if err := requireButtonsUp(p); err != nil {
			return err
		}
		if p.X != g.X || p.Y != g.Y {
			return &Error{Code: "INPUT_POINTER_MOVED", Stage: "checking-pointer-position", Cause: errors.New("cursor moved during modified click")}
		}
		if len(evidence.Keys) == 0 && dev.modifierDown() {
			return &Error{Code: "INPUT_KEY_CONFLICT", Stage: "checking-modifiers", Cause: errors.New("modifier already down")}
		}
		return ctx.Err()
	}
	if err = check(); err != nil {
		return err
	}
	// Every accepted down is owned until its matching up. Release in reverse,
	// including on partial injection, loss of focus or cancellation. A failed
	// release wins over cancellation even if another release also fails.
	buttonDown := false
	defer func() {
		cleanup := context.WithoutCancel(ctx)
		if buttonDown {
			if up := dev.button(right, false); up != nil {
				err = errors.Join(err, &ReleaseError{Cause: fmt.Errorf("release %s button: %w", chord.Button, up)})
			}
		}
		for i := len(evidence.Keys) - 1; i >= 0; i-- {
			if _, up := dev.KeyUp(cleanup, prepared[i]); up != nil {
				err = errors.Join(err, &ReleaseError{Cause: fmt.Errorf("release %s: %w", prepared[i].Key, up)})
			}
		}
		if len(evidence.Keys) == 0 {
			return
		}
		// Give the OS time to process the releases.
		_ = waitPointer(cleanup, 15*time.Millisecond)
		p, sampleErr := dev.sample()
		if sampleErr != nil || dev.modifierDown() || buttonDown && (right && p.RightDown || !right && p.LeftDown) {
			err = errors.Join(err, &ReleaseError{Cause: errors.Join(errors.New("modified click release not confirmed"), sampleErr)})
			return
		}
		if err != nil {
			return
		}
		if err = requireButtonsUp(p); err != nil {
			return
		}
		if p.X != g.X || p.Y != g.Y {
			err = &Error{Code: "INPUT_POINTER_MOVED", Stage: "verifying-modified-click", Cause: errors.New("cursor moved during modified click")}
			return
		}
		evidence.Released = true
		out.Modified = evidence
		out.Observed = &p
		err = ctx.Err()
	}()
	for _, k := range prepared {
		e, down := dev.KeyDown(ctx, k)
		if down != nil {
			return down
		}
		evidence.Keys = append(evidence.Keys, KeyReceipt{Key: k.Key, Backend: e.Backend, ScanCode: e.ScanCode, Extended: e.Extended})
		if err = waitPointer(ctx, 12*time.Millisecond); err != nil {
			return err
		}
		if err = check(); err != nil {
			return err
		}
	}
	if err = dev.button(right, true); err != nil {
		return err
	}
	buttonDown = true
	return waitPointer(ctx, g.Duration)
}
