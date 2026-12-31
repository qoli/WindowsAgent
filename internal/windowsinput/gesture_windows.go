//go:build windows

package windowsinput

import (
	"context"
	"fmt"
	"time"
	"unsafe"
)

var getAsyncKeyStateProc = user32DLL.NewProc("GetAsyncKeyState")

type nativePointer struct{}

type nativeModifiedDevice struct {
	nativePointer
	WindowsDriver
}

func (nativeModifiedDevice) modifiers() modifierMask {
	down := func(vk uintptr) bool {
		state, _, _ := getAsyncKeyStateProc.Call(vk)
		return state&0x8000 != 0
	}
	var mask modifierMask
	if down(0x11) {
		mask |= ctrlMask
	}
	if down(0x10) {
		mask |= shiftMask
	}
	if down(0x12) {
		mask |= altMask
	}
	if down(0x5b) || down(0x5c) {
		mask |= winMask
	}
	return mask
}

func (nativePointer) sample() (PointerState, error) {
	var p screenPoint
	ok, _, err := getCursorPosProc.Call(uintptr(unsafe.Pointer(&p)))
	if ok == 0 {
		return PointerState{}, fmt.Errorf("GetCursorPos failed: %v", err)
	}
	down := func(vk uintptr) bool {
		state, _, _ := getAsyncKeyStateProc.Call(vk)
		return state&0x8000 != 0
	}
	return PointerState{X: int(p.X), Y: int(p.Y), LeftDown: down(0x01), RightDown: down(0x02), MiddleDown: down(0x04), SampledAt: time.Now().UTC()}, nil
}

func (nativePointer) move(x, y int) error {
	ok, _, err := setCursorPosProc.Call(uintptr(x), uintptr(y))
	if ok == 0 {
		return fmt.Errorf("SetCursorPos failed: %v", err)
	}
	return nil
}

func (nativePointer) button(right, down bool) error {
	const rightDown, rightUp = 0x0008, 0x0010
	switch {
	case right && down:
		return sendMouseButton(rightDown)
	case right:
		return sendMouseButton(rightUp)
	case down:
		return sendMouseButton(mouseEventLeftDown)
	default:
		return sendMouseButton(mouseEventLeftUp)
	}
}

func (nativePointer) scroll(notches int) error {
	const wheel, delta = 0x0800, 120
	return sendMouseInput(wheel, uint32(int32(notches*delta)))
}

func (WindowsDriver) Gesture(ctx context.Context, request PointerGesture) (PointerEvidence, error) {
	restore, err := nativePointerCoordinates()
	if err != nil {
		return PointerEvidence{}, err
	}
	defer restore()
	w, _, _ := getSystemMetricsProc.Call(smCXScreen)
	h, _, _ := getSystemMetricsProc.Call(smCYScreen)
	if request.Operation == PointerModifiedClickOperation {
		return runModifiedClick(ctx, nativeModifiedDevice{}, int(w), int(h), request)
	}
	return runGesture(ctx, nativePointer{}, int(w), int(h), request)
}
