//go:build !windows

package windowsinput

import (
	"context"
	"errors"
)

type WindowsDriver struct{}

func (WindowsDriver) Press(context.Context, PressRequest) (Evidence, error) {
	return Evidence{}, errors.New("Windows input injection is supported only on Windows")
}

func (WindowsDriver) KeyDown(context.Context, KeyRequest) (Evidence, error) {
	return Evidence{}, errors.New("Windows input injection is supported only on Windows")
}

func (WindowsDriver) KeyUp(context.Context, KeyRequest) (Evidence, error) {
	return Evidence{}, errors.New("Windows input injection is supported only on Windows")
}

func (WindowsDriver) ClickReference(context.Context, PointerClickRequest) (PointerEvidence, error) {
	return PointerEvidence{}, errors.New("Windows pointer injection is supported only on Windows")
}

func (WindowsDriver) ClickCurrent(context.Context, CurrentPointerClickRequest) (PointerEvidence, error) {
	return PointerEvidence{}, errors.New("Windows pointer injection is supported only on Windows")
}

func (WindowsDriver) ClickScreen(context.Context, ScreenPointerClickRequest) (PointerEvidence, error) {
	return PointerEvidence{}, errors.New("Windows pointer injection is supported only on Windows")
}

func (WindowsDriver) Gesture(context.Context, PointerGesture) (PointerEvidence, error) {
	return PointerEvidence{}, errors.New("Windows pointer gestures are supported only on Windows")
}

func (WindowsDriver) PrepareKey(string) (KeyRequest, error) {
	return KeyRequest{}, errors.New("Windows input injection is supported only on Windows")
}

func (WindowsDriver) UnicodeUnit(uint16, bool) error {
	return errors.New("Windows input injection is supported only on Windows")
}
