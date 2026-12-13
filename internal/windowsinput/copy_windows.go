package windowsinput

import (
	"context"
	"errors"
)

// ControlModifier keeps physical left Windows out of the direct key vocabulary.
// The gesture guard verifies logical Ctrl before pressing C or clicking.
func (d WindowsDriver) ControlModifier(ctx context.Context, mapped, down bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if mapped {
		flags := uint32(keyEventScanCode | keyEventExtendedKey)
		if !down {
			flags |= keyEventKeyUp
		}
		return sendKeyboardScanCode(0x5b, flags)
	}
	request := KeyRequest{Key: "Key_LeftControl"}
	var err error
	if down {
		_, err = d.KeyDown(ctx, request)
	} else {
		_, err = d.KeyUp(ctx, request)
	}
	return err
}

func (d WindowsDriver) CheckControlState(ctx context.Context, x, y int, ctrl bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	restore, err := nativePointerCoordinates()
	if err != nil {
		return err
	}
	defer restore()
	p, err := (nativePointer{}).sample()
	if err != nil {
		return err
	}
	if p.X != x || p.Y != y {
		return errors.New("Ctrl gesture cursor moved")
	}
	if err := requireButtonsUp(p); err != nil {
		return err
	}
	down := func(key uintptr) bool { v, _, _ := getAsyncKeyStateProc.Call(key); return v&0x8000 != 0 }
	if down(0x11) != ctrl || down(0xA2) != ctrl || down(0xA3) || down(0x10) || down(0x12) || down(0x5b) || down(0x5c) || down(0x43) {
		return errors.New("unexpected logical Ctrl gesture keys")
	}
	return nil
}
