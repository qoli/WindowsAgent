package scriptrunner

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

type gemPlacementBroker struct {
	inventoryStrip
	bad       string
	left, row int
	pixel     func(x, y int) int
}

func (b *gemPlacementBroker) Call(_ context.Context, ns, op string, args map[string]any) (any, error) {
	b.calls++
	row := b.row
	if row == 0 {
		row = 5
	}
	top, height := (823+70*(row-1)-33)/4*4, 72
	wantCalls := 1
	if row != 5 {
		wantCalls = 2
		if b.calls == 1 {
			top, height = 1136, 4
		}
	}
	if b.calls > wantCalls || ns != "screen" || op != "readRegion" || args["sampling"] != "native" || args["x"] != int64(b.left*3/4) || args["y"] != int64(top*3/4) || args["w"] != int64(54) || args["h"] != int64(height*3/4) {
		return nil, fmt.Errorf("unexpected read %v", args)
	}
	image := make([]any, 72*height)
	for i := range image {
		image[i] = int64(b.pixel(b.left+i%72, top+i/72))
	}
	if b.bad == "size" {
		image = image[1:]
	}
	name := "PathOfExileSteam.exe"
	if b.bad == "pid" {
		name = "Example.exe"
	}
	if b.bad == "bounds" {
		b.left++
	}
	pid, stamp := 7, "2026-01-01T00:00:00Z"
	if b.calls == 2 && b.bad == "changed" {
		pid++
	}
	if b.calls == 2 && b.bad == "stale" {
		stamp = "2025-12-31T23:59:59Z"
	}
	return map[string]any{
		"frame":          map[string]any{"width": 2560, "height": 1440, "capturedAt": stamp, "foreground": map[string]any{"processId": pid, "executableName": name}},
		"physicalRegion": map[string]any{"left": b.left, "top": top, "width": 72, "height": height}, "sampling": "native",
		"image": map[string]any{"width": 72, "height": height, "encoding": "rgb24-packed", "pixels": image}}, nil
}

func gemPlacement(t *testing.T, b *gemPlacementBroker, col int) (bool, error) {
	t.Helper()
	dir, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/gem-placement")
	pkg, err := scriptpackage.Load(dir, "poe2/gem-placement")
	if err != nil {
		t.Fatal(err)
	}
	r, err := New(b)
	if err != nil {
		t.Fatal(err)
	}
	in := map[string]any{"column": col}
	row, wantCalls := 5, 1
	if b.row > 0 {
		in["row"] = b.row
		row = b.row
	}
	if row != 5 {
		wantCalls = 2
	}
	data, err := r.Run(context.Background(), pkg, in)
	if err != nil {
		return false, err
	}
	var obs struct {
		Row, Column, ProcessId, Green, Quadrants int
		Highlight                                bool
	}
	if json.Unmarshal(data, &obs) != nil || obs.Row != row || obs.Column != col || obs.ProcessId != 7 || b.calls != wantCalls {
		t.Fatalf("bad placement observation %s", data)
	}
	return obs.Highlight, nil
}

func TestPoE2GemPlacement(t *testing.T) {
	for _, variant := range []string{"green", "one-corner", "blue", "empty", "missing-rail", "bounds", "pid", "size"} {
		t.Run(variant, func(t *testing.T) {
			for row := 1; row <= 5; row++ {
				cy := 823 + (row-1)*70
				for i, x := range []int{1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503} {
					b := &gemPlacementBroker{row: row, left: (x - 33) / 4 * 4, bad: variant, pixel: func(xx, yy int) int {
						if yy == 1138 && variant != "missing-rail" {
							return 0x604b30
						}
						if variant == "empty" {
							return 0x111111
						}
						if xx > x-23 && xx < x+23 && yy > cy-23 && yy < cy+23 {
							return 0xeeeecc
						}
						if variant == "blue" || variant == "one-corner" && (xx >= x || yy >= cy) {
							return 0x0c0c48
						}
						return 0x084408
					}}
					got, err := gemPlacement(t, b, i+1)
					switch variant {
					case "missing-rail", "bounds", "pid", "size":
						if err == nil {
							t.Fatal("accepted invalid frame")
						}
					default:
						if err != nil || got != (variant == "green") {
							t.Fatalf("column %d highlight %v: %v", i+1, got, err)
						}
					}
				}
			}
		})
	}
}

func TestPoE2GemPlacementRejectsMixedFrames(t *testing.T) {
	for _, bad := range []string{"changed", "stale"} {
		b := &gemPlacementBroker{left: (1731 - 33) / 4 * 4, row: 2, bad: bad, pixel: func(x, y int) int { return 0x604b30 }}
		if _, err := gemPlacement(t, b, 1); err == nil || b.calls != 2 {
			t.Fatalf("accepted %s rail frame: %v", bad, err)
		}
	}
}
