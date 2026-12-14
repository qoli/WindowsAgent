package observer

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/observationapi"
)

type screenFixtureCapturer struct {
	result  capture.RegionResult
	err     error
	calls   int
	request capture.RegionRequest
}

func (c *screenFixtureCapturer) CaptureRegion(_ context.Context, request capture.RegionRequest) (capture.RegionResult, error) {
	c.calls++
	c.request = request
	return c.result, c.err
}

func screenFixture(t *testing.T) (*ScreenBackend, *screenFixtureCapturer, ProcessIdentity) {
	t.Helper()
	imagePath := filepath.Join(t.TempDir(), "EliteDangerous64.exe")
	process := ProcessIdentity{
		PID: 7, CreationTimeWindows: 42, ImagePath: imagePath,
		ImageSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}
	capturer := &screenFixtureCapturer{result: capture.RegionResult{
		Pixels:     []uint32{0x0b1520, 0x0c1521, 0x0b1621, 0x0c1622},
		ImageWidth: 2, ImageHeight: 2, FrameWidth: 3840, FrameHeight: 2160,
		Viewport:       capture.PixelRegion{Width: 3840, Height: 2160},
		PhysicalRegion: capture.PixelRegion{Left: 20, Top: 40, Width: 4, Height: 4},
		Foreground: foreground.Info{
			ObservedAt: time.Date(2026, 8, 7, 1, 2, 3, 0, time.UTC),
			ProcessID:  7, ExecutableName: "EliteDangerous64.exe", ExecutablePath: imagePath,
		},
	}}
	backend, err := newScreenBackend(capturer, process, 4, func(uint32, string) (ProcessIdentity, error) {
		return process, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return backend, capturer, process
}

func TestScreenBackendReadsReferenceRegion(t *testing.T) {
	backend, capturer, _ := screenFixture(t)
	result, err := backend.Call(context.Background(), "screen", "readRegion", map[string]any{
		"x": 10, "y": 20, "w": 2, "h": 2, "sampling": "reference",
	})
	if err != nil {
		t.Fatal(err)
	}
	if capturer.calls != 1 {
		t.Fatalf("capture calls = %d", capturer.calls)
	}
	wantRequest := capture.RegionRequest{
		Region:   capture.ReferenceRegion{X: 10, Y: 20, Width: 2, Height: 2},
		Sampling: capture.SamplingReference, MaxPixels: 4,
	}
	if !reflect.DeepEqual(capturer.request, wantRequest) {
		t.Fatalf("request = %#v, want %#v", capturer.request, wantRequest)
	}
	if result.ScreenPixelsRead != 4 {
		t.Fatalf("screen pixels = %d", result.ScreenPixelsRead)
	}
	value := result.Value.(map[string]any)
	if value["sampling"] != "reference" {
		t.Fatalf("sampling = %#v", value["sampling"])
	}
	image := value["image"].(map[string]any)
	if image["width"] != 2 || image["height"] != 2 || len(image["pixels"].([]uint32)) != 4 {
		t.Fatalf("image = %#v", image)
	}
}

func TestScreenBackendRejectsInvalidRegionBeforeCapture(t *testing.T) {
	backend, capturer, _ := screenFixture(t)
	_, err := backend.Call(context.Background(), "screen", "readRegion", map[string]any{
		"x": 1919, "y": 20, "w": 2, "h": 2, "sampling": "reference",
	})
	var typed *observationapi.Error
	if !errors.As(err, &typed) || typed.Kind != "OBSERVER_PROTOCOL_INVALID" {
		t.Fatalf("error = %#v", err)
	}
	if capturer.calls != 0 {
		t.Fatalf("invalid region captured %d frames", capturer.calls)
	}
}

func TestScreenBackendRejectsUnknownSamplingBeforeCapture(t *testing.T) {
	backend, capturer, _ := screenFixture(t)
	_, err := backend.Call(context.Background(), "screen", "readRegion", map[string]any{
		"x": 10, "y": 20, "w": 2, "h": 2, "sampling": "automatic",
	})
	var typed *observationapi.Error
	if !errors.As(err, &typed) || typed.Kind != "OBSERVER_PROTOCOL_INVALID" {
		t.Fatalf("error = %#v", err)
	}
	if capturer.calls != 0 {
		t.Fatalf("unknown sampling captured %d frames", capturer.calls)
	}
}

func TestScreenBackendRejectsLegacyProfileArguments(t *testing.T) {
	backend, capturer, _ := screenFixture(t)
	_, err := backend.Call(context.Background(), "screen", "readRegion", map[string]any{
		"expectedWidth": 3840, "expectedHeight": 2160,
		"left": 20, "top": 40, "width": 4, "height": 4,
	})
	var typed *observationapi.Error
	if !errors.As(err, &typed) || typed.Kind != "OBSERVER_PROTOCOL_INVALID" {
		t.Fatalf("error = %#v", err)
	}
	if capturer.calls != 0 {
		t.Fatalf("legacy arguments captured %d frames", capturer.calls)
	}
}

func TestScreenBackendReadsNativeRegion(t *testing.T) {
	_, capturer, process := screenFixture(t)
	capturer.result.Pixels = make([]uint32, 16)
	capturer.result.ImageWidth = 4
	capturer.result.ImageHeight = 4
	backend, err := newScreenBackend(capturer, process, 16, func(uint32, string) (ProcessIdentity, error) {
		return process, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := backend.Call(context.Background(), "screen", "readRegion", map[string]any{
		"x": 10, "y": 20, "w": 2, "h": 2, "sampling": "native",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.ScreenPixelsRead != 16 || capturer.request.Sampling != capture.SamplingNative {
		t.Fatalf("result = %#v, request = %#v", result, capturer.request)
	}
}

func TestScreenBackendRejectsMappedNativePixelLimit(t *testing.T) {
	backend, capturer, _ := screenFixture(t)
	capturer.err = capture.Failure("screen_pixel_limit_exceeded", "native region is too large", nil)
	_, err := backend.Call(context.Background(), "screen", "readRegion", map[string]any{
		"x": 10, "y": 20, "w": 2, "h": 2, "sampling": "native",
	})
	var typed *observationapi.Error
	if !errors.As(err, &typed) || typed.Kind != "LIMIT_EXCEEDED" {
		t.Fatalf("error = %#v", err)
	}
}

func TestScreenBackendRejectsForegroundIdentityDrift(t *testing.T) {
	_, capturer, process := screenFixture(t)
	drifted := process
	drifted.CreationTimeWindows++
	backend, err := newScreenBackend(capturer, process, 4, func(uint32, string) (ProcessIdentity, error) {
		return drifted, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = backend.Call(context.Background(), "screen", "readRegion", map[string]any{
		"x": 10, "y": 20, "w": 2, "h": 2, "sampling": "reference",
	})
	var typed *observationapi.Error
	if !errors.As(err, &typed) || typed.Kind != "FOREGROUND_CHANGED" {
		t.Fatalf("error = %#v", err)
	}
}

func sampleRegionArgs() map[string]any {
	return map[string]any{"sampling": "native", "regions": []any{
		map[string]any{"x": 8, "y": 71, "w": 2, "h": 1},
		map[string]any{"x": 12, "y": 5, "w": 1, "h": 2},
	}}
}

func TestScreenBatchOneFrameAndOneIdentity(t *testing.T) {
	_, c, process := screenFixture(t)
	c.result.FrameWidth, c.result.FrameHeight = 1920, 1080
	c.result.ImageWidth, c.result.ImageHeight = 0, 0
	c.result.Viewport = capture.PixelRegion{Width: 1920, Height: 1080}
	c.result.PhysicalRegion = capture.PixelRegion{}
	c.result.PhysicalRegions = []capture.PixelRegion{{Left: 8, Top: 71, Width: 2, Height: 1}, {Left: 12, Top: 5, Width: 1, Height: 2}}
	verified := 0
	drift := false
	backend, err := newScreenBackend(c, process, 4, func(uint32, string) (ProcessIdentity, error) {
		verified++
		p := process
		if drift {
			p.CreationTimeWindows++
		}
		return p, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	read := func() (BackendResult, error) {
		return backend.Call(context.Background(), "screen", "readRegions", sampleRegionArgs())
	}
	r, err := read()
	if err != nil {
		t.Fatal(err)
	}
	if verified != 1 || c.calls != 1 || r.ScreenPixelsRead != 4 || len(c.request.Regions) != 2 || c.request.Regions[1].Y != 5 {
		t.Fatalf("identity=%d captured=%d result=%+v", verified, c.calls, r)
	}
	v := r.Value.(map[string]any)
	parts := v["regions"].([]map[string]any)
	if v["image"] != nil || v["frame"].(map[string]any)["capturedAt"] != c.result.Foreground.ObservedAt || len(parts) != 2 {
		t.Fatalf("bad frame: %+v", v)
	}
	for i, p := range parts {
		im := p["image"].(map[string]any)
		expected := c.result.PhysicalRegions[i]
		if im["width"] != expected.Width || im["height"] != expected.Height || p["physicalRegion"].(map[string]any)["top"] != expected.Top || !reflect.DeepEqual(im["pixels"], c.result.Pixels[i*2:i*2+2]) {
			t.Fatalf("region %d: %+v", i, p)
		}
	}
	assertErr := func(kind string) {
		t.Helper()
		r, err := read()
		var typed *observationapi.Error
		if !errors.As(err, &typed) || typed.Kind != kind || r.Value != nil {
			t.Fatalf("expected %s, got %+v, %v", kind, r, err)
		}
	}
	drift = true
	assertErr("FOREGROUND_CHANGED")
	drift = false
	c.result.PhysicalRegions[1].Top++
	assertErr("SCREEN_CAPTURE_INVALID")
	c.result.PhysicalRegions[1].Top--
	c.result.Pixels = c.result.Pixels[:3]
	assertErr("SCREEN_CAPTURE_INVALID")
	c.err = capture.Failure("screen_pixel_limit_exceeded", "too many native pixels", nil)
	assertErr("LIMIT_EXCEEDED")
}

func TestScreenBatchStrictInputsBeforeCapture(t *testing.T) {
	b, c, _ := screenFixture(t)
	for _, args := range []map[string]any{
		{"sampling": "native", "regions": []any{}},
		{"sampling": "native", "regions": make([]any, 17)},
		{"sampling": "native", "regions": []any{nil}},
		{"sampling": "reference", "regions": sampleRegionArgs()["regions"]},
		{"sampling": "native", "regions": sampleRegionArgs()["regions"], "step": 1},
		{"sampling": "native", "regions": []any{map[string]any{"x": 3, "y": 1, "w": 1, "h": 2, "ignored": 9}}},
		{"sampling": "native", "regions": []any{map[string]any{"x": 3, "y": 1, "w": 1, "bad": 2}}},
		{"sampling": "native", "regions": []any{map[string]any{"x": 3, "y": 1079, "w": 1, "h": 2}}},
		{"sampling": "native", "regions": []any{map[string]any{"x": 3, "y": 1, "w": 2.5, "h": 2}}},
		{"sampling": "native", "regions": []any{map[string]any{"x": 3, "y": 1, "w": int64(1 << 62), "h": 2}}},
	} {
		_, err := b.Call(context.Background(), "screen", "readRegions", args)
		var typed *observationapi.Error
		if !errors.As(err, &typed) || typed.Kind != "OBSERVER_PROTOCOL_INVALID" {
			t.Fatalf("arguments=%v failure=%v", args, err)
		}
	}
	if c.calls != 0 {
		t.Fatalf("invalid calls captured %d frames", c.calls)
	}
}
