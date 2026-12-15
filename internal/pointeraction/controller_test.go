package pointeraction

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	if d.gestureCalls != 1 || d.gesture.Operation != "move" || !d.gesture.RecheckUnchangedMove || d.buttonDowns != 0 {
		t.Fatalf("driver=%+v", d)
	}
	d.drift = 1
	var failure *windowsinput.Error
	if _, err := c.Run(context.Background(), pkg, inputs, ruleID); !errors.As(err, &failure) || failure.Code != "INPUT_POINTER_MOVED" || !strings.Contains(err.Error(), "observed=(2171,1170)") {
		t.Fatalf("lost cursor drift: %v", err)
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

func TestRuleMovePreservesBothReadbacksOnFailure(t *testing.T) {
	start := time.Unix(100, 0).UTC()
	e := windowsinput.PointerEvidence{
		BeforeMove:    &windowsinput.PointerState{X: 1, Y: 2, SampledAt: start},
		FirstReadback: &windowsinput.PointerState{X: 1, Y: 2, SampledAt: start.Add(2 * time.Millisecond)},
		Observed:      &windowsinput.PointerState{X: 5, Y: 6, SampledAt: start.Add(22 * time.Millisecond)},
	}
	if err := verifyScreenReadback(OperationMoveScreen, 5, 6, e); err != nil {
		t.Fatal(err)
	}
	e.Observed.X = 1
	for _, busy := range []bool{false, true} {
		e.Observed.LeftDown = busy
		err := verifyScreenReadback(OperationMoveScreen, 5, 6, e)
		var cause *windowsinput.Error
		code := "INPUT_POINTER_MOVED"
		if busy {
			code = "INPUT_POINTER_BUSY"
		}
		if !errors.As(err, &cause) || cause.Code != code || cause.Stage != "verifying-move-screen" ||
			!strings.Contains(err.Error(), "first=(1,2) firstAt=1970-01-01T00:01:40.002Z observed=(1,6)") {
			t.Fatal(err)
		}
	}
}

func TestMoveScreenReadbackDiagnostics(t *testing.T) {
	start := time.Date(2026, 2, 2, 8, 0, 0, 0, time.FixedZone("fixture", 8*3600))
	for _, tc := range []struct {
		reason, code string
		observed     *windowsinput.PointerState
		want         string
	}{
		{"missing", "INPUT_POINTER_STATE_UNAVAILABLE", nil, "observed=unavailable"},
		{"position", "INPUT_POINTER_MOVED", &windowsinput.PointerState{X: 1, Y: 0}, "observed=(1,0) leftDown=false rightDown=false middleDown=false"},
		{"position", "INPUT_POINTER_MOVED", &windowsinput.PointerState{X: 17, Y: 35}, "observed=(17,35) leftDown=false rightDown=false middleDown=false"},
		{"buttons", "INPUT_POINTER_BUSY", &windowsinput.PointerState{X: 17, Y: 34, LeftDown: true}, "observed=(17,34) leftDown=true rightDown=false middleDown=false"},
		{"buttons", "INPUT_POINTER_BUSY", &windowsinput.PointerState{X: 17, Y: 34, MiddleDown: true}, "observed=(17,34) leftDown=false rightDown=false middleDown=true"},
		{"position+buttons", "INPUT_POINTER_BUSY", &windowsinput.PointerState{X: 18, Y: 33, RightDown: true}, "observed=(18,33) leftDown=false rightDown=true middleDown=false"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			e := windowsinput.PointerEvidence{BeforeMove: &windowsinput.PointerState{X: 1, Y: 0, SampledAt: start}, Observed: tc.observed}
			if e.Observed != nil {
				e.Observed.SampledAt = start.Add(350 * time.Microsecond)
			}
			err := verifyScreenReadback(OperationMoveScreen, 17, 34, e)
			var cause *windowsinput.Error
			if !errors.As(err, &cause) || cause.Code != tc.code || cause.Stage != "verifying-move-screen" {
				t.Fatalf("failure=%+v", cause)
			}
			want := "move-screen cursor or button readback mismatch reason=" + tc.reason + " requested=(17,34) before=(1,0) beforeAt=2026-02-02T00:00:00Z " + tc.want
			if tc.observed != nil {
				want += " sampledAt=2026-02-02T00:00:00.00035Z"
			}
			if err.Error() != want {
				t.Fatalf("got %q want %q", err, want)
			}
		})
	}
	empty := verifyScreenReadback(OperationMoveScreen, 0, 0, windowsinput.PointerEvidence{})
	if empty == nil || strings.Contains(empty.Error(), "before=") || strings.Contains(empty.Error(), "sampledAt=") || strings.Contains(empty.Error(), "observed=(") {
		t.Fatalf("fabricated evidence %v", empty)
	}
}
