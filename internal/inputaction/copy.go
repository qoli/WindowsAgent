package inputaction

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/qoli/WindowsAgent/internal/clipboardcopy"
)

// Copy is only available as a private child of an installed Rule.
func (p *Package) ValidateExposure(internal bool) error {
	if p.Manifest.Gesture.Type == clipboardcopy.Gesture && !internal {
		return errors.New("copy-fields requires internal exposure")
	}
	return nil
}

func (c *Controller) runCopy(ctx context.Context, pkg *Package, inputs map[string]any, ruleID, selection string) (json.RawMessage, error) {
	var point struct {
		PID uint32 `json:"expectedProcessId"`
		X   *int   `json:"x"`
		Y   *int   `json:"y"`
	}
	raw, err := json.Marshal(inputs)
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(raw, &point) != nil || point.PID == 0 || point.X == nil || point.Y == nil {
		return nil, errors.New("copy requires a positive PID and cursor coordinates")
	}
	driver, ok := c.driver.(clipboardcopy.Driver)
	if !ok {
		return nil, errors.New("foreground copy driver unavailable")
	}
	re, err := clipboardcopy.Compile(pkg.Manifest.Gesture.FieldPattern)
	if err != nil {
		return nil, err
	}
	sections, err := clipboardcopy.CompileSections(pkg.Manifest.Gesture.LinePattern, pkg.Manifest.Gesture.SectionDelimiter)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeLease != nil {
		return nil, errors.New("copy conflicts with active key lease")
	}
	before, err := c.foreground()
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(before.ExecutableName, ruleID) || before.ProcessID != point.PID {
		return nil, errors.New("copy foreground mismatch")
	}
	check := func() error {
		now, err := c.foreground()
		if err != nil {
			return err
		}
		if !sameForeground(now, before) {
			return errors.New("foreground changed during copy")
		}
		return nil
	}
	result, err := clipboardcopy.Run(ctx, driver, clipboardcopy.Request{
		PID: point.PID, X: *point.X, Y: *point.Y, Mapped: selection == "WIN_AS_CTRL",
		Pattern: re, Sections: sections, CheckForeground: check,
	})
	if err != nil {
		return nil, err
	}
	if pkg.ValidateOutput(result) != nil {
		return nil, errors.New("invalid copy output")
	}
	return json.Marshal(result)
}
