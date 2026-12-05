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
		id           string
		region       capture.ReferenceRegion
		filter       PixelFilter
		cropDecision string
	}{
		{"elite-dangerous/ship-speed-text", capture.ReferenceRegion{X: 1100, Y: 795, Width: 59, Height: 53}, PixelFilter{Mode: "rgb-threshold", MinRed: 190, MinGreen: 50, MaxBlue: 150, MinRedMinusBlue: 65, MinGreenMinusBlue: 20}, "elite-dangerous/ship-speed-crop"},
		{"elite-dangerous/ship-heat-text", capture.ReferenceRegion{X: 797, Y: 797, Width: 59, Height: 34}, PixelFilter{Mode: "rgb-threshold", MinRed: 177, MinGreen: 50, MaxBlue: 150, MinRedMinusBlue: 65, MinGreenMinusBlue: 28}, ""},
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
			if config.ReferenceRegion != test.region || config.Sampling != capture.SamplingReference || config.MaxPixels != uint64(test.region.Width)*uint64(test.region.Height) || config.CharacterConstraint != "digits" || !reflect.DeepEqual(config.PixelFilter, &test.filter) || config.Cascade != nil || config.CropDecisionActionID != test.cropDecision {
				t.Fatalf("HUD configuration changed from reviewed single-route geometry: %+v", config)
			}
			// Retain the orange core and suppress overlays, dim bloom, and reflections.
			rgb := []byte{255, 160, 30, 255, 255, 255, 30, 220, 220, 110, 50, 20, 189, 116, 95}
			removed, err := config.PixelFilter.Apply(rgb)
			if err != nil {
				t.Fatal(err)
			}
			if removed != 4 || !reflect.DeepEqual(rgb, []byte{255, 160, 30, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}) {
				t.Fatalf("filter removed=%d pixels=%v", removed, rgb)
			}
		})
	}
}
