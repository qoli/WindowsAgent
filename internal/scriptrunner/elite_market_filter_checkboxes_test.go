package scriptrunner

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

func TestEliteMarketFilterCheckboxesRecognizeInvertedAndUnfocusedRows(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", "Rules", "EliteDangerous64.exe", "Actions", "commodity-market-filter-checkboxes"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := scriptpackage.Load(root, "elite-dangerous/commodity-market-filter-checkboxes")
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name    string
		closed  bool
		checked [4]bool
		focused int
	}{
		{name: "default", checked: [4]bool{true, true, true, true}, focused: -1},
		{name: "cleared", focused: -1},
		{name: "cargo only with inverted focus", checked: [4]bool{true, false, false, false}, focused: 0},
		{name: "closed", closed: true, focused: -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const width, height = 498, 68
			pixels := make([]any, width*height)
			for i := range pixels {
				pixels[i] = int64(0)
			}
			var want []any
			for i, p := range [4][2]int{{17, 10}, {475, 10}, {17, 59}, {475, 59}} {
				if tc.closed {
					want = append(want, nil)
					continue
				}
				want = append(want, tc.checked[i])
				bg, ink := int64(95), int64(245)
				if i == tc.focused {
					bg, ink = 255, 0
				}
				for y := p[1] - 8; y <= p[1]+8; y++ {
					for x := p[0] - 14; x <= p[0]+18; x++ {
						value := bg
						if x == p[0]-10 || x == p[0]+10 || (tc.checked[i] && x >= p[0]-5 && x <= p[0]+5) {
							value = ink
						}
						pixels[y*width+x] = value << 16
					}
				}
			}
			broker := &compassBroker{pixels: pixels, imageWidth: width, imageHeight: height}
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
			if value["layoutDetected"] != !tc.closed || !reflect.DeepEqual(value["options"], want) || len(broker.calls) != 1 {
				t.Fatalf("result=%v want=%v calls=%v", value, want, len(broker.calls))
			}
		})
	}
}
