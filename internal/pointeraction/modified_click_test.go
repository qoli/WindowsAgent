package pointeraction

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

type modifiedPointer struct {
	recordingPointerDriver
	busy, locked, called bool
	mode                 string
}

func (d *modifiedPointer) WithIdleKeyboard(f func() error) error {
	if d.busy {
		return errors.New("lease active")
	}
	d.locked = true
	defer func() { d.locked = false }()
	return f()
}
func (d *modifiedPointer) Gesture(_ context.Context, g windowsinput.PointerGesture) (windowsinput.PointerEvidence, error) {
	if !d.locked || d.called || g.Operation != windowsinput.PointerModifiedClickOperation || g.Chord.Button != "RIGHT" || g.Duration != 40*time.Millisecond {
		panic("wrong dispatch or lock order")
	}
	d.called = true
	if err := g.CheckForeground(); err != nil {
		return windowsinput.PointerEvidence{}, err
	}
	e := windowsinput.PointerEvidence{Backend: windowsinput.BackendSendInputPointer, ScreenX: g.X, ScreenY: g.Y, ScreenWidth: 2560, ScreenHeight: 1440, HoldMS: 40, Observed: &windowsinput.PointerState{X: g.X, Y: g.Y, SampledAt: time.Now()},
		Modified: &windowsinput.ModifierEvidence{Modifiers: "CTRL", Keys: []windowsinput.KeyReceipt{{Key: "Key_LeftWin", Backend: windowsinput.BackendSendInputScanCode, Extended: true, ScanCode: 91}}, Released: true}}
	switch d.mode {
	case "missing":
		e.Modified = nil
	case "wrong":
		e.Modified.Keys[0].Key = "Key_LeftControl"
	case "no-release":
		e.Modified.Released = false
	case "moved":
		e.Observed.X++
	case "release-error":
		return e, errors.Join(context.Canceled, &windowsinput.ReleaseError{Cause: errors.New("Win key-up failed")})
	}
	return e, nil
}
func TestDirectModifiedClickGuard(t *testing.T) {
	for mode, want := range map[string]string{"ok": "", "no-keyboard": "INPUT_KEY_CONFLICT", "busy": "INPUT_KEY_CONFLICT", "missing": "INPUT_MODIFIER_MISMATCH", "wrong": "INPUT_MODIFIER_MISMATCH", "no-release": "INPUT_MODIFIER_MISMATCH", "moved": "INPUT_POINTER_MOVED", "drift": "INPUT_FOREGROUND_CHANGED", "release-error": "INPUT_RELEASE_FAILED"} {
		t.Run(mode, func(t *testing.T) {
			req := directRequest()
			req.Operation = windowsinput.PointerModifiedClickOperation
			req.Chord = &windowsinput.ClickChord{Button: "RIGHT", Modifiers: "CTRL", Keys: []string{"Key_LeftWin"}}
			d := &modifiedPointer{busy: mode == "busy", mode: mode}
			var guard KeyboardGuard = d
			if mode == "no-keyboard" {
				guard = nil
			}
			c, _ := NewControllerWithKeyboard(d, func() (foreground.Info, error) {
				id := req.ExpectedForeground
				if mode == "drift" && d.locked {
					id.ProcessID++
				}
				return foreground.Info{ProcessID: id.ProcessID, ExecutableName: id.ExecutableName, ExecutablePath: id.ExecutablePath}, nil
			}, guard)
			result, err := c.ClickDirect(context.Background(), req)
			if d.locked || d.called != (guard != nil && !d.busy) || d.screenCalls+d.currentCalls != 0 {
				t.Fatal("wrong controller ownership")
			}
			if want == "" {
				if err != nil || result.Button != "RIGHT" || !result.Modified.Matches(*req.Chord) || result.Operation != req.Operation {
					t.Fatalf("bad result %+v %v", result, err)
				}
			} else {
				var input *windowsinput.Error
				if !errors.As(err, &input) || input.Code != want || result.Modified != nil {
					t.Fatalf("want %s, got %v", want, err)
				}
				if mode == "release-error" && (windowsinput.FindReleaseFailure(err) == nil || !errors.Is(err, context.Canceled)) {
					t.Fatal(err)
				}
			}
		})
	}
}
