package scriptrunner

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

func syntheticSpeedGlyph(kind string, bloom bool, copies int) []any {
	pixels := make([]any, 65*50)
	for i := range pixels {
		pixels[i] = int64(0)
	}
	for copy := 0; copy < copies; copy++ {
		left := 37 - copy*22
		if bloom {
			for y := 9; y <= 30; y++ {
				for x := left - 5; x <= left+15; x++ {
					pixels[y*65+x] = int64(160<<16 | 75<<8)
				}
			}
		}
		for y := 12; y <= 27; y++ {
			for x := left; x <= left+10; x++ {
				ink := true
				if x >= left+2 && x <= left+8 && y >= 14 && y <= 25 {
					switch kind {
					case "offset holes":
						ink = !((x >= left+3 && x <= left+6 && y >= 14 && y <= 17) || (x >= left+4 && x <= left+7 && y >= 21 && y <= 24))
					case "eight":
						ink = y == 19 || y == 20
					case "plain":
						ink = false
					default:
						line := left + 8 - (y-14)*6/11
						ink = x >= line-1 && x <= line+1
					}
				}
				color := int64(0)
				if ink {
					color = int64(235<<16 | 130<<8 | 20)
					if kind == "dim" {
						color = int64(180<<16 | 90<<8)
					}
				}
				pixels[y*65+x] = color
			}
		}
	}
	return pixels
}

func runSpeedZeroGlyph(t *testing.T, pixels []any) map[string]any {
	t.Helper()
	pkg, err := scriptpackage.Load(shipSpeedZeroGlyphPackageRoot(t), "elite-dangerous/ship-speed-zero-glyph")
	if err != nil {
		t.Fatal(err)
	}
	broker := &compassBroker{pixels: pixels, imageWidth: 65, imageHeight: 50}
	runner, err := New(broker)
	if err != nil {
		t.Fatal(err)
	}
	output, err := runner.Run(context.Background(), pkg, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(output, &value); err != nil {
		t.Fatal(err)
	}
	if len(broker.calls) != 1 || broker.calls[0].namespace != "screen" || broker.calls[0].operation != "readRegion" {
		t.Fatalf("unexpected observation authority: %v", broker.calls)
	}
	return value["zeroGlyph"].(map[string]any)
}

func TestEliteSpeedZeroGlyphKeepsBrightSlashedCoreInsideBloom(t *testing.T) {
	for _, bloom := range []bool{false, true} {
		glyph := runSpeedZeroGlyph(t, syntheticSpeedGlyph("slashed", bloom, 1))
		if glyph["state"] != "ZERO" || glyph["reason"] != "SLASHED_ZERO_TOPOLOGY_CONFIRMED" {
			t.Fatalf("bloom=%v glyph=%v", bloom, glyph)
		}
		component := glyph["component"].(map[string]any)
		if component["width"] != float64(11) || component["height"] != float64(16) || component["diagonalHoleOffsetX"].(float64) < 0.5 {
			t.Fatalf("bloom changed the reviewed core: %v", component)
		}
	}
}

func TestEliteSpeedZeroGlyphKeepsSmallPositiveDiagonalHoleSeparation(t *testing.T) {
	glyph := runSpeedZeroGlyph(t, syntheticSpeedGlyph("offset holes", true, 1))
	if glyph["state"] != "ZERO" || glyph["component"].(map[string]any)["diagonalHoleOffsetX"] != float64(1) {
		t.Fatalf("glyph=%v", glyph)
	}
}

func TestEliteSpeedZeroGlyphDoesNotTurnEightPlainZeroOrMultipleDigitsIntoStop(t *testing.T) {
	for _, test := range []struct {
		kind   string
		copies int
	}{
		{"eight", 1}, {"plain", 1}, {"slashed", 2}, {"dim", 1},
	} {
		glyph := runSpeedZeroGlyph(t, syntheticSpeedGlyph(test.kind, true, test.copies))
		if glyph["state"] == "ZERO" {
			t.Fatalf("kind=%s copies=%d fabricated stop: %v", test.kind, test.copies, glyph)
		}
		if test.kind == "eight" {
			component := glyph["component"].(map[string]any)
			if component["holeCount"] != float64(2) || component["diagonalHoleOffsetX"] != float64(0) {
				t.Fatalf("fixture did not isolate the two-hole ambiguity: %v", component)
			}
		}
	}
}
