package windowsinput

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const PointerModifiedClickOperation = "modified-click"

// ClickChord binds a logical, ordered modifier sequence to explicit physical
// keys. It is a single click, never a key lease or a general input sequence.
type ClickChord struct {
	Button    string   `json:"button"`
	Modifiers string   `json:"modifiers"`
	Keys      []string `json:"keys"`
}

type modifierMask uint8

const (
	ctrlMask modifierMask = 1 << iota
	shiftMask
	altMask
	winMask
)

func logicalMask(name string) modifierMask {
	switch name {
	case "CTRL":
		return ctrlMask
	case "SHIFT":
		return shiftMask
	case "ALT":
		return altMask
	case "WIN":
		return winMask
	}
	return 0
}

func physicalMask(key string) modifierMask {
	switch key {
	case "Key_LeftControl", "Key_RightControl":
		return ctrlMask
	case "Key_LeftShift", "Key_RightShift":
		return shiftMask
	case "Key_LeftAlt", "Key_RightAlt":
		return altMask
	case "Key_LeftWin", "Key_RightWin":
		return winMask
	}
	return 0
}

// ValidClickModifiers also checks model replies, before resolving a grant.
func ValidClickModifiers(button, modifiers string) bool {
	if button != "LEFT" && button != "RIGHT" {
		return false
	}
	var seen modifierMask
	for _, name := range strings.Split(modifiers, "+") {
		m := logicalMask(name)
		if m == 0 || seen&m != 0 {
			return false
		}
		seen |= m
	}
	return seen != 0
}

func (c ClickChord) Valid() bool {
	if !ValidClickModifiers(c.Button, c.Modifiers) || len(c.Keys) != strings.Count(c.Modifiers, "+")+1 {
		return false
	}
	var seen modifierMask
	for _, key := range c.Keys {
		m := physicalMask(key)
		if m == 0 || seen&m != 0 {
			return false
		}
		seen |= m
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
	Modifiers string       `json:"modifiers"`
	Keys      []KeyReceipt `json:"keys"`
	Released  bool         `json:"released"`
}

func (e *ModifierEvidence) Matches(c ClickChord) bool {
	if e == nil || !c.Valid() || !e.Released || e.Modifiers != c.Modifiers || len(e.Keys) != len(c.Keys) {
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
	modifiers() modifierMask
}

// The caller owns both input locks and the native primary-screen DPI context.
// Pin every mapping before the first side effect. A remap is accepted only if
// its logical effect is observed, including after each prefix of the chord.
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
	if dev.modifiers() != 0 {
		return PointerEvidence{}, &Error{Code: "INPUT_KEY_CONFLICT", Stage: "preflighting-input", Cause: errors.New("modifier already down")}
	}
	// One internal move, with the normal in-bounds, button and focus checks.
	out, err := runGesture(ctx, dev, width, height, PointerGesture{Operation: PointerMoveOperation, X: g.X, Y: g.Y, CheckForeground: g.CheckForeground})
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
	names := strings.Split(chord.Modifiers, "+")
	evidence := &ModifierEvidence{Modifiers: chord.Modifiers}
	right := chord.Button == "RIGHT"
	var held modifierMask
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
		if dev.modifiers() != held {
			return &Error{Code: "INPUT_MODIFIER_MISMATCH", Stage: "checking-modifiers", Cause: errors.New("logical modifiers do not match the click chord")}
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
		// Give the OS and any keyboard remapper time to process the ups.
		_ = waitPointer(cleanup, 15*time.Millisecond)
		p, sampleErr := dev.sample()
		if sampleErr != nil || dev.modifiers() != 0 || buttonDown && (right && p.RightDown || !right && p.LeftDown) {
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
	for i, k := range prepared {
		e, down := dev.KeyDown(ctx, k)
		if down != nil {
			return down
		}
		evidence.Keys = append(evidence.Keys, KeyReceipt{Key: k.Key, Backend: e.Backend, ScanCode: e.ScanCode, Extended: e.Extended})
		held |= logicalMask(names[i])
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
	if err = waitPointer(ctx, g.Duration); err != nil {
		return err
	}
	if dev.modifiers() != held {
		return &Error{Code: "INPUT_MODIFIER_MISMATCH", Stage: "holding-button", Cause: errors.New("modifier changed before button release")}
	}
	return nil
}
