package pointeraction

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

type recordingPointerDriver struct {
	gesture       windowsinput.PointerGesture
	gestureCalls  int
	request       windowsinput.PointerClickRequest
	currentCalls  int
	screenRequest windowsinput.ScreenPointerClickRequest
	screenCalls   int
	buttonDowns   int
	err           error
}

func (d *recordingPointerDriver) ClickScreen(_ context.Context, request windowsinput.ScreenPointerClickRequest) (windowsinput.PointerEvidence, error) {
	d.screenRequest = request
	d.screenCalls++
	if request.BeforeButtonDown != nil {
		if err := request.BeforeButtonDown(); err != nil {
			return windowsinput.PointerEvidence{}, err
		}
	}
	d.buttonDowns++
	return windowsinput.PointerEvidence{Backend: windowsinput.BackendSendInputPointer, ScreenX: request.X, ScreenY: request.Y,
		ScreenWidth: 2560, ScreenHeight: 1440, HoldMS: request.Hold.Milliseconds()}, d.err
}

func (d *recordingPointerDriver) ClickCurrent(_ context.Context, request windowsinput.CurrentPointerClickRequest) (windowsinput.PointerEvidence, error) {
	d.currentCalls++
	return windowsinput.PointerEvidence{Backend: windowsinput.BackendSendInputPointer, ScreenX: 840, ScreenY: 459, ScreenWidth: 1536, ScreenHeight: 864, HoldMS: request.Hold.Milliseconds()}, nil
}

func (d *recordingPointerDriver) ClickReference(_ context.Context, request windowsinput.PointerClickRequest) (windowsinput.PointerEvidence, error) {
	d.request = request
	if request.BeforeButtonDown != nil {
		if err := request.BeforeButtonDown(); err != nil {
			return windowsinput.PointerEvidence{}, err
		}
	}
	d.buttonDowns++
	return windowsinput.PointerEvidence{Backend: windowsinput.BackendSendInputPointer, ReferenceX: request.ReferenceX, ReferenceY: request.ReferenceY,
		ScreenX: 1920, ScreenY: 1080, ScreenWidth: 3840, ScreenHeight: 2160,
		ViewportWidth: 3840, ViewportHeight: 2160}, nil
}

func TestControllerMapsValidatedReferenceClickAndReportsEvidence(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "pointer-click"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	driver := &recordingPointerDriver{}
	controller, err := NewController(driver, func() (foreground.Info, error) {
		return foreground.Info{ProcessID: 7, ExecutableName: "EliteDangerous64.exe"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := controller.Run(context.Background(), pkg, map[string]any{"x": float64(960), "y": float64(540)}, "EliteDangerous64.exe")
	if err != nil {
		t.Fatal(err)
	}
	if driver.request.ReferenceX != 960 || driver.request.ReferenceY != 540 {
		t.Fatalf("request=%+v", driver.request)
	}
	if driver.request.Hold.Milliseconds() != 40 {
		t.Fatalf("hold=%s", driver.request.Hold)
	}
	var result map[string]any
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if result["backend"] != windowsinput.BackendSendInputPointer || result["screenX"] != float64(1920) {
		t.Fatalf("result=%s", raw)
	}
}

func TestPackageRejectsOutOfRangeCoordinates(t *testing.T) {
	root, _ := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "pointer-click"))
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := pkg.ValidateInput(map[string]any{"x": 1920.0, "y": 0.0}); err == nil {
		t.Fatal("out-of-range x accepted")
	}
}

func TestControllerClicksCurrentPointerWithoutMovingIt(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "Cyberpunk2077.exe", "Actions", "click-current-pointer"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	driver := &recordingPointerDriver{}
	controller, err := NewController(driver, func() (foreground.Info, error) {
		return foreground.Info{ProcessID: 9, ExecutableName: "Cyberpunk2077.exe"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := controller.Run(context.Background(), pkg, map[string]any{}, "Cyberpunk2077.exe")
	if err != nil {
		t.Fatal(err)
	}
	if driver.currentCalls != 1 {
		t.Fatalf("current pointer clicks=%d", driver.currentCalls)
	}
	var result map[string]any
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if result["coordinateSpace"] != "current-primary-screen-position" || result["screenX"] != float64(840) {
		t.Fatalf("result=%s", raw)
	}
}

func TestCurrentPointerPackageRejectsUnexpectedInput(t *testing.T) {
	root, _ := filepath.Abs(filepath.Join("..", "..", "Rules", "Cyberpunk2077.exe", "Actions", "click-current-pointer"))
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := pkg.ValidateInput(map[string]any{"x": 1.0}); err == nil {
		t.Fatal("unexpected coordinate accepted")
	}
}

func TestReferencePointerRevalidatesForegroundAfterMovement(t *testing.T) {
	root, _ := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "pointer-click"))
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	driver := &recordingPointerDriver{}
	controller, _ := NewController(driver, func() (foreground.Info, error) {
		calls++
		pid := uint32(7)
		if calls == 3 {
			pid++
		}
		return foreground.Info{ProcessID: pid, ExecutableName: "EliteDangerous64.exe"}, nil
	})
	_, err = controller.Run(context.Background(), pkg, map[string]any{"x": 960, "y": 540}, "EliteDangerous64.exe")
	var typed *windowsinput.Error
	if !errors.As(err, &typed) || typed.Code != "INPUT_FOREGROUND_CHANGED" || calls != 3 || driver.buttonDowns != 0 {
		t.Fatalf("foreground calls=%d button downs=%d error=%v", calls, driver.buttonDowns, err)
	}
}

func (d *recordingPointerDriver) Gesture(_ context.Context, request windowsinput.PointerGesture) (windowsinput.PointerEvidence, error) {
	d.gesture = request
	d.gestureCalls++
	if err := request.CheckForeground(); err != nil {
		return windowsinput.PointerEvidence{}, err
	}
	return windowsinput.PointerEvidence{ScreenX: request.X, ScreenY: request.Y, Observed: &windowsinput.PointerState{X: 99, Y: 67}}, d.err
}

type ruleMoveDriver struct {
	recordingPointerDriver
	drift int
}

func (d *ruleMoveDriver) Gesture(ctx context.Context, g windowsinput.PointerGesture) (windowsinput.PointerEvidence, error) {
	if _, err := d.recordingPointerDriver.Gesture(ctx, g); err != nil {
		return windowsinput.PointerEvidence{}, err
	}
	return windowsinput.PointerEvidence{ScreenWidth: 2560, ScreenHeight: 1440, Backend: "setcursorpos",
		Observed: &windowsinput.PointerState{X: g.X + d.drift, Y: g.Y}}, nil
}

func TestRuleMoveScreenUsesProcessAndPositionReadback(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/inventory-move")
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	d := &ruleMoveDriver{}
	const ruleID = "PathOfExileSteam.exe"
	c, err := NewController(d, func() (foreground.Info, error) { return foreground.Info{ExecutableName: ruleID, ProcessID: 7}, nil })
	if err != nil {
		t.Fatal(err)
	}
	inputs := map[string]any{"x": 2170, "y": 1170, "expectedProcessId": 7}
	if _, err := c.Run(context.Background(), pkg, inputs, ruleID); err != nil {
		t.Fatal(err)
	}
	if d.gestureCalls != 1 || d.gesture.Operation != "move" || d.buttonDowns != 0 {
		t.Fatalf("driver=%+v", d)
	}
	d.drift = 1
	if _, err := c.Run(context.Background(), pkg, inputs, ruleID); err == nil {
		t.Fatal("accepted cursor drift")
	}
	inputs["expectedProcessId"] = 8
	if _, err := c.Run(context.Background(), pkg, inputs, ruleID); err == nil || d.gestureCalls != 2 {
		t.Fatal("accepted stale PID")
	}
	inputs["y"] = 1103
	if pkg.ValidateInput(inputs) == nil {
		t.Fatal("accepted off-grid coordinate pair")
	}
}
