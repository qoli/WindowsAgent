package pointeraction

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

type wheelDriver struct {
	guardedPointer
	sent []int
}

func (d *wheelDriver) Gesture(ctx context.Context, g windowsinput.PointerGesture) (windowsinput.PointerEvidence, error) {
	if !d.locked || g.Operation != windowsinput.PointerScrollOperation || g.BeforeScroll == nil || g.Duration != 0 {
		return windowsinput.PointerEvidence{}, errors.New("unguarded scroll")
	}
	d.gestureCalls++
	if err := g.CheckForeground(); err != nil {
		return windowsinput.PointerEvidence{}, err
	}
	if err := g.BeforeScroll(); err != nil {
		return windowsinput.PointerEvidence{}, err
	}
	d.sent = append(d.sent, g.Notches)
	state := &windowsinput.PointerState{X: g.X, Y: g.Y}
	switch d.fault {
	case "drift":
		state.Y++
	case "button":
		state.MiddleDown = true
	case "missing":
		state = nil
	case "send":
		return windowsinput.PointerEvidence{}, errors.New("wheel input failed")
	}
	return windowsinput.PointerEvidence{ScreenWidth: 1920, ScreenHeight: 1080, Backend: windowsinput.BackendSendInputPointer, Observed: state}, nil
}

func wheelFixture(t *testing.T) *Package {
	t.Helper()
	root := t.TempDir()
	for name, data := range map[string]string{
		"manifest.json":      `{"schemaVersion":2,"version":1,"title":"Wheel fixture","operation":"scroll-screen","inputSchema":"input.schema.json","outputSchema":"output.schema.json","taskDocument":"TASK.md"}`,
		"input.schema.json":  `{"type":"object"}`,
		"output.schema.json": `{"type":"object","required":["notches","observedX","observedY"]}`,
		"TASK.md":            "# Wheel fixture",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if p.ValidateExposure(false) == nil || p.ValidateExposure(true) != nil {
		t.Fatal("wheel exposure")
	}
	return p
}

func TestInternalScrollScreen(t *testing.T) {
	p := wheelFixture(t)
	inputs := map[string]any{"expectedProcessId": 7, "x": 1731, "y": 893, "notches": -2}
	fg := func() (foreground.Info, error) { return foreground.Info{ExecutableName: "Game.exe", ProcessID: 7}, nil }
	d := &wheelDriver{}
	c, err := NewControllerWithKeyboard(d, fg, d)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []map[string]any{
		{"expectedProcessId": 8}, {"expectedProcessId": nil}, {"x": -1}, {"x": nil}, {"y": 0.4}, {"notches": 0}, {"notches": -13}, {"notches": 13}, {"notches": 1.1}, {"holdMs": 40}, {"modifier": "CTRL"},
	} {
		bad := maps.Clone(inputs)
		maps.Copy(bad, change)
		if _, err := c.Run(context.Background(), p, bad, "Game.exe"); err == nil || d.gestureCalls != 0 {
			t.Fatalf("accepted %v", bad)
		}
	}
	for _, n := range []int{-12, 2, 12} {
		inputs["notches"] = n
		raw, err := c.Run(context.Background(), p, inputs, "Game.exe")
		var result struct {
			Operation                           string
			X, Y, ObservedX, ObservedY, Notches int
		}
		if err != nil || json.Unmarshal(raw, &result) != nil || result.Operation != OperationScrollScreen || result.Notches != n || result.X != 1731 || result.Y != 893 || result.ObservedX != result.X || result.ObservedY != result.Y {
			t.Fatalf("result=%s err=%v", raw, err)
		}
	}
	if d.locked || d.releases != 0 || d.buttonDowns != 0 || d.gestureCalls != 3 || d.checks != 3 || len(d.sent) != 3 || d.sent[0] != -12 || d.sent[1] != 2 || d.sent[2] != 12 {
		t.Fatalf("unexpected gestures %+v", d)
	}
}

func TestScrollScreenRejectsLossOfGuardsAndReadback(t *testing.T) {
	p := wheelFixture(t)
	for _, fault := range []string{"unguarded", "lease", "busy", "foreground", "cancel", "drift", "button", "missing", "send"} {
		t.Run(fault, func(t *testing.T) {
			d := &wheelDriver{}
			d.fault = fault
			calls := 0
			fg := func() (foreground.Info, error) {
				calls++
				result := foreground.Info{ExecutableName: "Game.exe", ProcessID: 7}
				if fault == "foreground" && calls == 4 {
					result.ProcessID++
				}
				return result, nil
			}
			var guard KeyboardGuard = d
			if fault == "unguarded" {
				guard = nil
			}
			c, err := NewControllerWithKeyboard(d, fg, guard)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if fault == "cancel" {
				cancel()
			}
			raw, err := c.Run(ctx, p, map[string]any{"expectedProcessId": 7, "x": 1731, "y": 893, "notches": -2}, "Game.exe")
			if err == nil || len(raw) != 0 || d.locked || d.gestureCalls > 1 {
				t.Fatalf("result=%s err=%v state=%+v", raw, err, d)
			}
			want := 0
			switch fault {
			case "drift", "button", "missing":
				var e *windowsinput.Error
				if !errors.As(err, &e) || e.Stage != "verifying-scroll-screen" {
					t.Fatalf("readback %v", err)
				}
				want = 1
			case "send":
				want = 1
			}
			if len(d.sent) != want {
				t.Fatalf("wheel inputs=%v", d.sent)
			}
		})
	}
}
