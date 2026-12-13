package pointeraction

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/qoli/WindowsAgent/internal/controlgesture"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

func waitControl(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return ctx.Err()
	}
}

// ctrlClick runs with the pointer lock held. Coordinates are assertions about
// the current cursor, never instructions to move it back to a stale target.
func (c *Controller) ctrlClick(ctx context.Context, pkg *Package, inputs map[string]any, expected foreground.Identity) (json.RawMessage, error) {
	driver, ok := c.driver.(controlgesture.Driver)
	if !ok || c.keyboard == nil {
		return nil, errors.New("guarded Ctrl click unavailable")
	}
	var req struct {
		PID      uint32 `json:"expectedProcessId"`
		X        *int   `json:"x"`
		Y        *int   `json:"y"`
		Modifier string `json:"modifier"`
	}
	raw, err := json.Marshal(inputs)
	if err != nil || len(inputs) != 4 || json.Unmarshal(raw, &req) != nil || req.PID == 0 || req.PID != expected.ProcessID || req.X == nil || req.Y == nil || (req.Modifier != "CTRL" && req.Modifier != "WIN_AS_CTRL") {
		return nil, errors.New("Ctrl click requires an observed PID, cursor coordinates and explicit modifier")
	}
	guard := controlgesture.Guard{Driver: driver, X: *req.X, Y: *req.Y, Mapped: req.Modifier == "WIN_AS_CTRL", CheckForeground: func() error { return c.validateBeforeButtonDown(expected) }}
	const hold = 40 * time.Millisecond
	var evidence windowsinput.PointerEvidence
	err = c.keyboard.WithIdleKeyboard(func() error {
		err := guard.Hold(ctx, waitControl, func() error {
			var clickErr error
			evidence, clickErr = c.driver.ClickCurrent(ctx, windowsinput.CurrentPointerClickRequest{Hold: hold, BeforeButtonDown: func() error { return guard.Check(ctx, true) }})
			return clickErr
		})
		if err != nil {
			return err
		}
		if err := waitControl(ctx, 15*time.Millisecond); err != nil {
			return err
		}
		return guard.Check(ctx, false)
	})
	if err != nil {
		return nil, err
	}
	if evidence.ScreenX != guard.X || evidence.ScreenY != guard.Y || evidence.HoldMS != hold.Milliseconds() {
		return nil, errors.New("Ctrl click evidence mismatch")
	}
	result := map[string]any{
		"schemaVersion": 1, "operation": OperationCtrlClickCurrent, "modifier": req.Modifier,
		"button": "LEFT", "backend": evidence.Backend, "holdMs": evidence.HoldMS,
		"screenX": evidence.ScreenX, "screenY": evidence.ScreenY, "screenWidth": evidence.ScreenWidth, "screenHeight": evidence.ScreenHeight,
		"ctrlVerified": true, "released": true,
	}
	if err := pkg.ValidateOutput(result); err != nil {
		return nil, err
	}
	return json.Marshal(result)
}
