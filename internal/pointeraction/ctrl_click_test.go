package pointeraction

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

type guardedPointer struct {
	recordingPointerDriver
	fault                string
	ctrl, locked, mapped bool
	releases, checks     int
	cancel               context.CancelFunc
}

func (d *guardedPointer) WithIdleKeyboard(run func() error) error {
	if d.fault == "lease" {
		return errors.New("busy keyboard")
	}
	d.locked = true
	defer func() { d.locked = false }()
	return run()
}

func (d *guardedPointer) ControlModifier(ctx context.Context, mapped, down bool) error {
	if !d.locked || ctx.Err() != nil || d.ctrl == down {
		return errors.New("unexpected modifier transition")
	}
	if down && d.fault == "down" {
		return errors.New("rejected down")
	}
	d.ctrl, d.mapped = down, mapped
	if !down {
		d.releases++
		if d.fault == "release" {
			return errors.New("up rejected")
		}
	} else if d.fault == "cancel-down" {
		d.cancel()
	}
	return nil
}
func (d *guardedPointer) CheckControlState(ctx context.Context, x, y int, ctrl bool) error {
	d.checks++
	if !d.locked || ctx.Err() != nil || d.ctrl != ctrl || x != 1731 || y != 893 || d.fault == "busy" || ctrl && d.fault == "remap" || d.fault == "moved" && d.checks == 5 || d.fault == "stuck" && d.releases == 1 {
		return errors.New("unexpected cursor or keys")
	}
	return nil
}
func (d *guardedPointer) ClickCurrent(ctx context.Context, r windowsinput.CurrentPointerClickRequest) (windowsinput.PointerEvidence, error) {
	d.currentCalls++
	if !d.locked || !d.ctrl || r.Hold != 40*time.Millisecond || r.BeforeButtonDown == nil {
		return windowsinput.PointerEvidence{}, errors.New("unguarded click")
	}
	if err := r.BeforeButtonDown(); err != nil {
		return windowsinput.PointerEvidence{}, err
	}
	d.buttonDowns++
	if d.fault == "cancel-click" {
		d.cancel()
	}
	if d.fault == "mouse-up" {
		return windowsinput.PointerEvidence{}, &windowsinput.ReleaseError{Cause: errors.New("mouse release")}
	}
	return windowsinput.PointerEvidence{ScreenX: 1731, ScreenY: 893, ScreenWidth: 2560, ScreenHeight: 1440, HoldMS: 40, Backend: windowsinput.BackendSendInputPointer}, ctx.Err()
}

func TestPrivateCtrlClick(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/gem-quick-click")
	p, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if p.ValidateExposure(false) == nil || p.ValidateExposure(true) != nil {
		t.Fatal("expected internal exposure only")
	}
	for _, tc := range []struct {
		fault       string
		clicks, ups int
	}{
		{"CTRL", 1, 1}, {"WIN_AS_CTRL", 1, 1}, {"pid", 0, 0}, {"lease", 0, 0}, {"missing-guard", 0, 0}, {"busy", 0, 0},
		{"modifier", 0, 0}, {"off-grid", 0, 0}, {"wrong-pair", 0, 0}, {"hold", 0, 0}, {"missing-pid", 0, 0}, {"down", 0, 0},
		{"cancel-down", 0, 1}, {"remap", 0, 1}, {"moved", 0, 1}, {"foreground", 0, 1}, {"cancel-click", 1, 1},
		{"mouse-up", 1, 1}, {"release", 1, 1}, {"stuck", 1, 1},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d := &guardedPointer{fault: tc.fault, cancel: cancel}
			var keyboard KeyboardGuard = d
			if d.fault == "missing-guard" {
				keyboard = nil
			}
			c, err := NewControllerWithKeyboard(d, func() (foreground.Info, error) {
				info := foreground.Info{ProcessID: 123, ExecutableName: "Example.exe", ExecutablePath: "C:/Apps/Example.exe"}
				if d.fault == "foreground" && d.currentCalls > 0 {
					info.ExecutablePath = "C:/Else/Example.exe"
				}
				return info, nil
			}, keyboard)
			if err != nil {
				t.Fatal(err)
			}
			in := map[string]any{"expectedProcessId": 123, "x": 1731, "y": 893, "modifier": "WIN_AS_CTRL"}
			switch d.fault {
			case "CTRL":
				in["modifier"] = "CTRL"
			case "modifier":
				in["modifier"] = "ALT"
			case "hold":
				in["holdMs"] = 50
			case "pid":
				in["expectedProcessId"] = 999
			case "missing-pid":
				delete(in, "expectedProcessId")
			case "off-grid":
				in["x"] = 1732
			case "wrong-pair":
				in["y"] = 322
			}
			raw, err := c.Run(ctx, p, in, "Example.exe")
			if d.ctrl || d.locked || d.releases != tc.ups || d.buttonDowns != tc.clicks || d.screenCalls != 0 || d.gestureCalls != 0 || d.currentCalls > 1 {
				t.Fatalf("invalid gesture %+v: %v", d, err)
			}
			if d.fault == "CTRL" || d.fault == "WIN_AS_CTRL" {
				var result map[string]any
				if err != nil || json.Unmarshal(raw, &result) != nil || d.checks != 6 || d.mapped != (tc.fault == "WIN_AS_CTRL") || result["modifier"] != d.fault || result["released"] != true || result["ctrlVerified"] != true {
					t.Fatalf("bad evidence %s %v", raw, err)
				}
			} else if err == nil || len(raw) > 0 {
				t.Fatal("invalid input or click accepted")
			}
			if (d.fault == "release" || d.fault == "mouse-up") && !errors.As(err, new(*windowsinput.ReleaseError)) {
				t.Fatal("lost release failure")
			}
		})
	}
}
