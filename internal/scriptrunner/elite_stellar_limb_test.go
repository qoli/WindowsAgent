package scriptrunner

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

type stellarLimbBroker struct {
	star    bool
	strips  []int64
	failedY int64
}

func (b *stellarLimbBroker) BlobPath(context.Context, map[string]any) (string, error) {
	return "", errors.New("unexpected stellar limb blob request")
}

func (b *stellarLimbBroker) RecordNative(context.Context, NativeRecord) error {
	return errors.New("unexpected stellar limb native call")
}

func (b *stellarLimbBroker) Call(_ context.Context, namespace, operation string, args map[string]any) (any, error) {
	const width, height = 1920, 3
	if namespace != "screen" || operation != "readRegion" || args["x"] != int64(0) || args["w"] != int64(width) || args["h"] != int64(height) || args["sampling"] != "reference" {
		return nil, errors.New("expected a full-width stellar limb strip")
	}
	startY := args["y"].(int64)
	b.strips = append(b.strips, startY)
	if startY == b.failedY {
		return nil, errors.New("stellar strip capture failed")
	}
	pixels := make([]any, width*height)
	for y := range height {
		for x := range width {
			pixel := int64(0x140d15)
			yRef := int(startY) + y
			if yRef >= 810 || (yRef == 134 && x < 700) || (yRef >= 764 && yRef <= 766 && x >= 1440 && x < 1560) {
				pixel = 0xffaa00
			}
			if b.star && x >= 1680 && yRef >= 180 && yRef < 630 {
				pixel = 0xfc0f72
			}
			pixels[y*width+x] = pixel
		}
	}
	return map[string]any{
		"frame": map[string]any{"capturedAt": navigationFocusTime},
		"image": map[string]any{"width": int64(width), "height": int64(height), "encoding": "rgb24-packed", "pixels": pixels},
	}, nil
}

func TestEliteStellarLimbMeasuresMagentaDiscAndIgnoresSparseHUD(t *testing.T) {
	const action = "supercruise-sphere-direction"
	pkg, err := scriptpackage.Load(eliteActionPackageRoot(t, action), "elite-dangerous/"+action)
	if err != nil {
		t.Fatal(err)
	}
	screen := pkg.Manifest.Permissions.Screen
	if screen == nil || screen.CaptureMode != scriptpackage.ScreenCaptureResidentWGC ||
		screen.MaxCalls != 9 || screen.MaxPixels != 51840 {
		t.Fatalf("unexpected stellar limb capture permissions: %+v", screen)
	}
	for _, tc := range []struct {
		name       string
		star       bool
		want       string
		wantAtEdge bool
	}{
		{name: "magenta star extends beyond right edge", star: true, want: "VISIBLE", wantAtEdge: true},
		{name: "thin orange HUD and bottom cockpit only", want: "LOW_SIGNAL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			broker := &stellarLimbBroker{star: tc.star}
			runner, err := New(broker)
			if err != nil {
				t.Fatal(err)
			}
			output, err := runner.Run(context.Background(), pkg, map[string]any{"mode": "STELLAR_LIMB"})
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				StellarLimb struct {
					State            string
					CenterColumn     *float64
					CoveragePermille int
					LeftEdge         bool
					RightEdge        bool
					FirstCapturedAt  string
					CapturedAt       string
				}
			}
			if err := json.Unmarshal(output, &result); err != nil {
				t.Fatal(err)
			}
			limb := result.StellarLimb
			if limb.State != tc.want || limb.LeftEdge || limb.RightEdge != tc.wantAtEdge ||
				limb.FirstCapturedAt != navigationFocusTime || limb.CapturedAt != navigationFocusTime {
				t.Fatalf("unexpected stellar evidence: %s", output)
			}
			if tc.star && (limb.CenterColumn == nil || math.Abs(*limb.CenterColumn-240) > 0.1 || limb.CoveragePermille != 69) {
				t.Fatalf("unexpected limb measurements: %s", output)
			}
			if len(broker.strips) != 9 || broker.strips[0] != 44 || broker.strips[8] != 764 {
				t.Fatalf("stellar limb coverage: %+v", broker.strips)
			}
		})
	}
}

func TestEliteStellarLimbReportsFailedResidentCapture(t *testing.T) {
	const action = "supercruise-sphere-direction"
	pkg, err := scriptpackage.Load(eliteActionPackageRoot(t, action), "elite-dangerous/"+action)
	if err != nil {
		t.Fatal(err)
	}
	broker := &stellarLimbBroker{failedY: 224}
	runner, err := New(broker)
	if err != nil {
		t.Fatal(err)
	}
	output, err := runner.Run(context.Background(), pkg, map[string]any{"mode": "STELLAR_LIMB"})
	if err == nil || !strings.Contains(err.Error(), "stellar strip capture failed") ||
		len(output) != 0 || len(broker.strips) != 3 {
		t.Fatalf("failed strip produced output %s, error %v after captures %v", output, err, broker.strips)
	}
}
