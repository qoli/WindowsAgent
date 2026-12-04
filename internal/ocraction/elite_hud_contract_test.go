package ocraction

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/qoli/WindowsAgent/internal/capture"
	"github.com/qoli/WindowsAgent/internal/rules"
)

func TestEliteHUDPackagesKeepReviewedDigitGeometryAndFiltering(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := rules.New(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		id     string
		region capture.ReferenceRegion
		filter PixelFilter
	}{
		{"elite-dangerous/ship-speed-text", capture.ReferenceRegion{X: 1100, Y: 809, Width: 59, Height: 39}, PixelFilter{Mode: "rgb-threshold", MinRed: 190, MinGreen: 50, MaxBlue: 150, MinRedMinusBlue: 65, MinGreenMinusBlue: 20}},
		{"elite-dangerous/ship-heat-text", capture.ReferenceRegion{X: 805, Y: 800, Width: 57, Height: 30}, PixelFilter{Mode: "rgb-threshold", MinRed: 120, MinGreen: 30, MaxBlue: 200, MinRedMinusBlue: 25, MinGreenMinusBlue: 10}},
	} {
		t.Run(test.id, func(t *testing.T) {
			action, err := store.ResolveAction(test.id)
			if err != nil {
				t.Fatal(err)
			}
			config, err := Load(action.Root)
			if err != nil {
				t.Fatal(err)
			}
			if config.ReferenceRegion != test.region || config.Sampling != capture.SamplingReference || config.MaxPixels != uint64(test.region.Width)*uint64(test.region.Height) || config.CharacterConstraint != "digits" || !reflect.DeepEqual(config.PixelFilter, &test.filter) || config.Cascade != nil {
				t.Fatalf("HUD configuration changed from reviewed single-route geometry: %+v", config)
			}
			// Orange cores survive; white/cyan overlays and dim bloom do not.
			rgb := []byte{255, 160, 30, 255, 255, 255, 30, 220, 220, 110, 50, 20}
			removed, err := config.PixelFilter.Apply(rgb)
			if err != nil {
				t.Fatal(err)
			}
			if removed != 3 || !reflect.DeepEqual(rgb, []byte{255, 160, 30, 0, 0, 0, 0, 0, 0, 0, 0, 0}) {
				t.Fatalf("filter removed=%d pixels=%v", removed, rgb)
			}
		})
	}
}
