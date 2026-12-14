package pointeraction

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/qoli/WindowsAgent/internal/controlgesture"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

// scrollScreen runs under the pointer lock. A wheel gesture can have a
// different meaning with a modifier down, so also hold the keyboard guard.
func (c *Controller) scrollScreen(ctx context.Context, pkg *Package, inputs map[string]any, expected foreground.Identity) (json.RawMessage, error) {
	driver, ok := c.driver.(controlgesture.Driver)
	if !ok || c.keyboard == nil {
		return nil, errors.New("guarded wheel input unavailable")
	}
	// Enforce the host bounds even for a permissive package schema.
	var req struct {
		PID     uint32 `json:"expectedProcessId"`
		X       int    `json:"x"`
		Y       int    `json:"y"`
		Notches int    `json:"notches"`
	}
	raw, err := json.Marshal(inputs)
	if err != nil || len(inputs) != 4 || inputs["expectedProcessId"] == nil || inputs["x"] == nil || inputs["y"] == nil || inputs["notches"] == nil ||
		json.Unmarshal(raw, &req) != nil || req.PID == 0 || req.PID != expected.ProcessID ||
		req.X < 0 || req.Y < 0 || req.Notches == 0 || req.Notches < -12 || req.Notches > 12 {
		return nil, errors.New("scroll-screen requires a current PID, native coordinates and 1 to 12 signed notches")
	}
	guard := controlgesture.Guard{Driver: driver, X: req.X, Y: req.Y, CheckForeground: func() error {
		return c.validateBeforeButtonDown(expected)
	}}
	var evidence windowsinput.PointerEvidence
	err = c.keyboard.WithIdleKeyboard(func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var gestureErr error
		evidence, gestureErr = c.driver.Gesture(ctx, windowsinput.PointerGesture{
			Operation: windowsinput.PointerScrollOperation, X: req.X, Y: req.Y, Notches: req.Notches,
			CheckForeground: guard.CheckForeground, BeforeScroll: func() error { return guard.Check(ctx, false) },
		})
		return gestureErr
	})
	if err != nil {
		return nil, err
	}
	return screenResult(pkg, req.X, req.Y, req.Notches, evidence)
}
