package pointeraction

import (
	"context"
	"errors"
	"testing"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
)

func directRequest() DirectClickRequest {
	x, y := 2010, 1100
	return DirectClickRequest{SchemaVersion: 1, Operation: OperationClickScreen, X: &x, Y: &y, HoldMS: 40,
		ExpectedForeground: foreground.Identity{ProcessID: 7, ExecutableName: "Fixture.exe", ExecutablePath: `C:\Apps\Fixture.exe`}}
}

func TestDirectClickUsesNativePixelsWithoutRule(t *testing.T) {
	driver := &recordingPointerDriver{}
	request := directRequest()
	controller, _ := NewController(driver, func() (foreground.Info, error) {
		return foreground.Info{ProcessID: 7, ExecutableName: "Fixture.exe", ExecutablePath: `C:\Apps\Fixture.exe`}, nil
	})
	result, err := controller.ClickDirect(context.Background(), request)
	if err != nil || driver.screenCalls != 1 || driver.screenRequest.X != 2010 || driver.screenRequest.Y != 1100 ||
		result.Foreground != request.ExpectedForeground || result.ScreenWidth != 2560 || result.CoordinateSpace != "native-primary-screen" {
		t.Fatalf("result=%+v request=%+v err=%v", result, driver.screenRequest, err)
	}
	spring := request
	spring.SpringMove = true
	result, err = controller.ClickDirect(context.Background(), spring)
	if err != nil || !result.SpringMove || driver.screenCalls != 1 || driver.gestureCalls != 1 || !driver.gesture.SpringMove || driver.gesture.Operation != OperationClickScreen || driver.gesture.Duration.Milliseconds() != 40 || result.Button != "LEFT" {
		t.Fatal(result, err, driver)
	}
	request.Operation, request.X, request.Y = OperationClickCurrentPosition, nil, nil
	if _, err := controller.ClickDirect(context.Background(), request); err != nil || driver.currentCalls != 1 {
		t.Fatalf("current pointer calls=%d err=%v", driver.currentCalls, err)
	}
}

func TestDirectPointerRejectsInvalidRequestAndForegroundDrift(t *testing.T) {
	for _, scenario := range []string{"missing-coordinate", "unexpected-coordinate", "missing-identity", "foreground-mismatch", "foreground-drift"} {
		t.Run(scenario, func(t *testing.T) {
			request := directRequest()
			switch scenario {
			case "missing-coordinate":
				request.X = nil
			case "unexpected-coordinate":
				request.Operation = OperationClickCurrentPosition
			case "missing-identity":
				request.ExpectedForeground.ProcessID = 0
			}
			driver := &recordingPointerDriver{}
			calls := 0
			controller, _ := NewController(driver, func() (foreground.Info, error) {
				calls++
				pid := uint32(7)
				if scenario == "foreground-mismatch" || (scenario == "foreground-drift" && calls == 2) {
					pid++
				}
				return foreground.Info{ProcessID: pid, ExecutableName: "Fixture.exe", ExecutablePath: `C:\Apps\Fixture.exe`}, nil
			})
			_, err := controller.ClickDirect(context.Background(), request)
			if err == nil || driver.screenCalls != 0 || driver.currentCalls != 0 {
				t.Fatalf("err=%v driver=%+v", err, driver)
			}
			if scenario == "foreground-drift" {
				var typed *windowsinput.Error
				if !errors.As(err, &typed) || typed.Code != "INPUT_FOREGROUND_CHANGED" {
					t.Fatalf("error=%v", err)
				}
			}
		})
	}
}

func TestDirectPointerReleaseFailureSurvivesCancellation(t *testing.T) {
	driver := &recordingPointerDriver{err: errors.Join(context.Canceled,
		&windowsinput.Error{Code: "INPUT_FOREGROUND_CHANGED", Stage: "revalidating-foreground", Cause: errors.New("foreground changed")},
		&windowsinput.ReleaseError{Cause: errors.New("release failed")})}
	controller, _ := NewController(driver, func() (foreground.Info, error) {
		return foreground.Info{ProcessID: 7, ExecutableName: "Fixture.exe", ExecutablePath: `C:\Apps\Fixture.exe`}, nil
	})
	_, err := controller.ClickDirect(context.Background(), directRequest())
	var typed *windowsinput.Error
	if !errors.As(err, &typed) || typed.Code != "INPUT_RELEASE_FAILED" || !errors.Is(err, context.Canceled) {
		t.Fatalf("error=%v", err)
	}
}

func TestDirectPointerRevalidatesForegroundAfterMovement(t *testing.T) {
	for _, scenario := range []string{"changed", "unavailable"} {
		t.Run(scenario, func(t *testing.T) {
			calls := 0
			driver := &recordingPointerDriver{}
			controller, _ := NewController(driver, func() (foreground.Info, error) {
				calls++
				info := foreground.Info{ProcessID: 7, ExecutableName: "Fixture.exe", ExecutablePath: `C:\Apps\Fixture.exe`}
				if calls == 3 {
					if scenario == "unavailable" {
						return foreground.Info{}, errors.New("foreground lookup failed")
					}
					info.ProcessID++
				}
				return info, nil
			})
			_, err := controller.ClickDirect(context.Background(), directRequest())
			wantCode := "INPUT_FOREGROUND_CHANGED"
			if scenario == "unavailable" {
				wantCode = "INPUT_FOREGROUND_UNAVAILABLE"
			}
			var typed *windowsinput.Error
			if !errors.As(err, &typed) || typed.Code != wantCode || calls != 3 || driver.buttonDowns != 0 {
				t.Fatalf("foreground calls=%d button downs=%d error=%v", calls, driver.buttonDowns, err)
			}
		})
	}
}

func TestDirectGestureChecksForegroundAndReturnsReadback(t *testing.T) {
	request := directRequest()
	request.Operation, request.HoldMS = windowsinput.PointerDragOperation, 0
	x, y := 0, 1050
	request.ToX, request.ToY, request.DurationMS = &x, &y, 120
	request.SpringDrag = true
	request.DragTrace = &windowsinput.DragTrace{}
	for _, scenario := range []string{"ok", "changed", "release-error"} {
		t.Run(scenario, func(t *testing.T) {
			d := &recordingPointerDriver{}
			calls := 0
			controller, _ := NewController(d, func() (foreground.Info, error) {
				calls++
				info := foreground.Info{ProcessID: 7, ExecutableName: "Fixture.exe", ExecutablePath: `C:\Apps\Fixture.exe`}
				if scenario == "changed" && calls == 3 {
					info.ProcessID++
				}
				return info, nil
			})
			if scenario == "release-error" {
				d.err = errors.Join(context.Canceled, &windowsinput.ReleaseError{Cause: errors.New("button up failed")})
			}
			result, err := controller.ClickDirect(context.Background(), request)
			if d.gesture.DragTrace != request.DragTrace {
				t.Fatal("drag diagnostics detached from driver")
			}
			if scenario == "ok" {
				if err != nil || !result.SpringDrag || !d.gesture.SpringDrag || result.Button != "LEFT" || result.Observed == nil || result.Observed.X != 99 || d.gesture.ToY != y || d.gesture.Duration.Milliseconds() != 120 || d.gestureCalls != 1 {
					t.Fatalf("gesture=%+v result=%+v err=%v", d.gesture, result, err)
				}
				return
			}
			code := "INPUT_FOREGROUND_CHANGED"
			if scenario == "release-error" {
				code = "INPUT_RELEASE_FAILED"
			}
			var typed *windowsinput.Error
			if !errors.As(err, &typed) || typed.Code != code {
				t.Fatalf("want %s got %v", code, err)
			}
		})
	}
}

func TestStationaryDragRequest(t *testing.T) {
	req := directRequest()
	req.Operation, req.HoldMS = windowsinput.PointerDragOperation, 0
	req.ToX, req.ToY, req.DurationMS = req.X, req.Y, 275
	if err := req.Validate(); err != nil {
		t.Fatal(err)
	}
}
