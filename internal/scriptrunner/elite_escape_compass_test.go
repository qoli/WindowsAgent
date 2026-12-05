package scriptrunner

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

func TestEliteCompassChargingModeHandlesWarmMarkerAndDiffuseFlash(t *testing.T) {
	pkg, err := scriptpackage.Load(compassPackageRoot(t), "elite-dangerous/compass")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		flash bool
	}{
		{name: "warm charge lighting retains the discrete escape marker"},
		{name: "cyan flash supplies annulus without a marker", flash: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pixels := referenceCompassFixture("SOLID", 40, 26, 0xB0B7AD)
			if tc.flash {
				for y := range 96 {
					for x := range 96 {
						if math.Hypot(float64(x-48), float64(y-48)) <= 18 {
							pixels[y*96+x] = uint32(0x428E89)
						}
					}
				}
			}
			broker := &compassBroker{referencePixels: pixels}
			runner, err := New(broker)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := runner.Run(context.Background(), pkg, map[string]any{"mode": "ESCAPE_VECTOR_CHARGE"})
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				Target struct {
					Detected         bool
					Presentation     string
					OffsetX, OffsetY *int
				}
				Attempts []struct{ Reason string }
			}
			if err := json.Unmarshal(raw, &result); err != nil {
				t.Fatal(err)
			}
			if len(broker.calls) != 1 || len(result.Attempts) != 1 {
				t.Fatalf("expected one charge-frame observation: %s", raw)
			}
			if tc.flash && (result.Target.Detected || result.Attempts[0].Reason != "CHARGING_COMPASS_DIFFUSE_FLASH") {
				t.Fatalf("a diffuse flash cannot provide a marker: %s", raw)
			}
			if !tc.flash && (!result.Target.Detected || result.Target.Presentation != "SOLID" ||
				result.Target.OffsetX == nil || result.Target.OffsetY == nil ||
				*result.Target.OffsetX != -8 || *result.Target.OffsetY != -22) {
				t.Fatalf("wrong warm marker: %s", raw)
			}
		})
	}
}
