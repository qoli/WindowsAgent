package scriptrunner

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

func TestEliteVisibleReticleKeepsDenseThreePlaneEvidenceWithinStepBudget(t *testing.T) {
	const (
		background = uint32(0x602E2D)
		orange     = uint32(0xD18418)
	)
	pixels := reticleFixturePixels(70, 70, false, 0xF99A00, func(_, _ int) uint32 { return background })
	orangeCount := 0
	for _, pixel := range pixels {
		if pixel != background {
			orangeCount++
		}
	}
	for i := 0; i < len(pixels) && orangeCount < 2400; i++ {
		// Distribute the dense foreground without drawing an extra ring.
		index := (i * 1543) % len(pixels)
		radius := math.Hypot(float64(index%140-70), float64(index/140-70))
		if pixels[index] == background && (radius < 35 || radius > 57) {
			pixels[index] = orange
			orangeCount++
		}
	}

	pkg, err := scriptpackage.Load(supercruiseVisibleReticlePackageRoot(t), "elite-dangerous/supercruise-visible-reticle-position")
	if err != nil {
		t.Fatal(err)
	}
	runner, err := New(&compassBroker{pixels: pixels})
	if err != nil {
		t.Fatal(err)
	}
	output, err := runner.Run(context.Background(), pkg, map[string]any{"hintX": 960, "hintY": 540})
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(output, &result); err != nil {
		t.Fatal(err)
	}
	target := result["target"].(map[string]any)
	if target["state"] != "DETECTED" || target["centerDistancePixels"].(float64) > 2 {
		t.Fatalf("reticle=%v", target)
	}
	planes := result["evidence"].(map[string]any)["planes"].([]any)
	for _, value := range planes {
		plane := value.(map[string]any)
		if plane["pixelCount"] != float64(2400) {
			t.Fatalf("plane did not exercise dense scoring: %v", plane)
		}
	}
}
