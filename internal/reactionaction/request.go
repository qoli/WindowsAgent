// Package reactionaction defines finite, foreground-bound visual registrations.
package reactionaction

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/qoli/WindowsAgent/internal/frametap"
	"github.com/qoli/WindowsAgent/internal/rules"
)

const (
	ActionID  = "windows/reaction-action"
	RuntimeID = "windows-reaction-action-v1"
)

type Region struct {
	X1 int `json:"x1"`
	Y1 int `json:"y1"`
	X2 int `json:"x2"`
	Y2 int `json:"y2"`
}

func (r *Region) UnmarshalJSON(data []byte) error {
	var wire struct {
		X1 *int `json:"x1"`
		Y1 *int `json:"y1"`
		X2 *int `json:"x2"`
		Y2 *int `json:"y2"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return err
	}
	if wire.X1 == nil || wire.Y1 == nil || wire.X2 == nil || wire.Y2 == nil {
		return errors.New("reaction region requires x1, y1, x2, and y2")
	}
	*r = Region{X1: *wire.X1, Y1: *wire.Y1, X2: *wire.X2, Y2: *wire.Y2}
	return nil
}

func (r Region) Inputs() map[string]any {
	return map[string]any{"x1": r.X1, "y1": r.Y1, "x2": r.X2, "y2": r.Y2}
}

type Target struct {
	ActionID string         `json:"actionId"`
	Inputs   map[string]any `json:"inputs"`
}

type Request struct {
	ExpectedRule    *rules.Identity `json:"expectedRule,omitempty"`
	DurationSeconds uint64          `json:"durationSeconds"`
	Region          Region          `json:"region"`
	Detector        string          `json:"detector"`
	OnMatch         Target          `json:"onMatch"`
}

func (r Request) Validate() error {
	if r.DurationSeconds == 0 || r.DurationSeconds > uint64(math.MaxInt64/int64(time.Second)) {
		return errors.New("reaction durationSeconds must be a positive, representable duration")
	}
	if r.Region.X1 < 0 || r.Region.Y1 < 0 || r.Region.X2 <= r.Region.X1 || r.Region.Y2 <= r.Region.Y1 ||
		r.Region.X2 > frametap.Width || r.Region.Y2 > frametap.Height {
		return fmt.Errorf("reaction region must have positive area within %dx%d", frametap.Width, frametap.Height)
	}
	if r.Detector == "" || strings.TrimSpace(r.Detector) != r.Detector ||
		r.OnMatch.ActionID == "" || strings.TrimSpace(r.OnMatch.ActionID) != r.OnMatch.ActionID || r.OnMatch.Inputs == nil {
		return errors.New("reaction detector, onMatch actionId, and onMatch inputs object are required")
	}
	return nil
}

type Error struct {
	Code  string
	Stage string
	Cause error
}

func (e *Error) Error() string { return fmt.Sprintf("%s: %v", e.Stage, e.Cause) }
func (e *Error) Unwrap() error { return e.Cause }
