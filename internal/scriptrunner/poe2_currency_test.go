package scriptrunner

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

type currencyFrame struct {
	inventoryStrip
	fixture string
}

func (b *currencyFrame) Call(_ context.Context, ns, op string, args map[string]any) (any, error) {
	b.calls++
	if b.calls != 1 || ns != "screen" || op != "readRegion" || args["sampling"] != "native" ||
		args["x"] != int64(48) || args["y"] != int64(174) || args["w"] != int64(672) || args["h"] != int64(51) {
		return nil, fmt.Errorf("unexpected read %v", args)
	}
	pixels := make([]any, 896*68)
	for i := range pixels {
		pixels[i] = int64(0x101010)
	}
	for _, offset := range [][2]int{{22, 169}, {320, 224}} {
		if b.fixture == "empty" || b.fixture != "both" && (offset[0] == 22) != (b.fixture == "KEYBOARD") {
			continue
		}
		for y := 67; y < 71; y++ {
			for x := 50; x < 640; x++ {
				if b.fixture == "covered" && x < 100 {
					continue
				}
				v := currencyInterior(x)
				if b.fixture == "flat" && v == 0x225588 {
					v = 0x223388
				}
				if b.fixture == "missing" && x >= 500 && x < 524 {
					v = 0xbd7130
				}
				if b.fixture == "line" {
					v = 0xc09060
				}
				pixels[(offset[1]+y-232)*896+offset[0]+x-64] = int64(v)
			}
		}
	}
	if b.fixture == "truncated" {
		pixels = pixels[1:]
	}
	width, left := 2560, 64
	if b.fixture == "region" {
		left++
	}
	if b.fixture == "profile" {
		width = 1920
	}
	return map[string]any{
		"frame":    map[string]any{"width": width, "height": 1440, "capturedAt": "2026-01-01T00:00:00Z", "foreground": map[string]any{"processId": 7, "executableName": "PathOfExileSteam.exe"}},
		"sampling": "native", "physicalRegion": map[string]any{"left": left, "top": 232, "width": 896, "height": 68},
		"image": map[string]any{"width": 896, "height": 68, "encoding": "rgb24-packed", "pixels": pixels},
	}, nil
}

func TestPoE2CurrencyScan(t *testing.T) {
	path, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/currency-scan")
	pkg, err := scriptpackage.Load(path, "poe2/currency-scan")
	if err != nil {
		t.Fatal(err)
	}
	if s := pkg.Manifest.Permissions.Screen; s.MaxCalls != 1 || s.MaxPixels != 896*68 || s.CaptureMode != "resident-wgc" {
		t.Fatal(s)
	}
	for _, f := range []string{"KEYBOARD", "CONTROLLER", "both", "empty", "line", "flat", "missing", "covered", "truncated", "profile", "region", "input"} {
		t.Run(f, func(t *testing.T) {
			b := &currencyFrame{fixture: f}
			runner, err := New(b)
			if err != nil {
				t.Fatal(err)
			}
			input := map[string]any{}
			if f == "input" {
				input["freeSlots"] = true
			}
			raw, err := runner.Run(context.Background(), pkg, input)
			if f != "KEYBOARD" && f != "CONTROLLER" {
				if err == nil || (f == "input" && b.calls != 0) {
					t.Fatal("accepted invalid evidence or input")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				HUD   string
				Crop  struct{ Left, Top, Width, Height int }
				Slots []struct {
					Row, Column, X, Y int
					Name, NameZh      string
				}
			}
			if err = json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			x, y := 22, 169
			if f == "CONTROLLER" {
				x, y = 320, 224
			}
			if got.HUD != f || got.Crop.Left != x || got.Crop.Top != y || got.Crop.Width != 840 || got.Crop.Height != 648 || len(got.Slots) != 37 {
				t.Fatal(string(raw))
			}
			seen := map[string]bool{}
			n := 0
			for row, width := range []int{9, 7, 5, 3, 3, 2, 3, 1, 4} {
				for col := 0; col < width; col++ {
					s := got.Slots[n]
					if s.Row != row+1 || s.Column != col+1 || seen[s.Name] || seen[s.NameZh] || s.Y+36 > 648 {
						t.Fatal(s)
					}
					seen[s.Name], seen[s.NameZh] = true, true
					n++
				}
			}
			for index, want := range map[int]string{0: "蛻變石", 9: "增幅石", 15: "巧匠石", 16: "富豪石", 24: "崇高石", 32: "知識卷軸", 36: "工匠碎片"} {
				if got.Slots[index].NameZh != want {
					t.Fatal(got.Slots[index])
				}
			}
		})
	}
}

func currencyInterior(x int) int {
	for _, cx := range []int{62, 143, 224, 332, 422, 512, 620} {
		if x >= cx-12 && x < cx+12 {
			if cx < 300 || cx == 512 {
				if x < cx {
					return 0x225588
				}
				return 0x223388
			}
			return 0xbd7130
		}
	}
	return 0
}
