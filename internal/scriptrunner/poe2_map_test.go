package scriptrunner

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestMapObserve(t *testing.T) {
	for _, fault := range []string{"", "width", "exe", "box", "blank", "node", "tab"} {
		t.Run(fault, func(t *testing.T) {
			f := &snapshotFrame{bad: fault, pixel: func(x, y int) int {
				switch {
				case fault == "blank":
					return 0
				case y < 60:
					return 0xeecf8a
				case y < 110 && x < 1160:
					return 0x907050
				case y < 110:
					return 0x777777
				case fault == "node":
					return 0
				}
				d := (x-1724)*(x-1724) + (y-221)*(y-221)
				if d < 100 || d >= 400 && d < 625 {
					return 0xdadada
				}
				return 0x333333
			}}
			chapter := 1
			if fault == "tab" {
				chapter = 2
			}
			got, err := readSnapshotFrame(t, "map-observe", f, map[string]any{"slot": 1, "chapter": chapter, "popup": false})
			if (err == nil) != (fault == "") {
				t.Fatalf("result=%v err=%v", got, err)
			}
			if err == nil && (got["chapter"] != float64(1) || got["x"] != float64(1724)) {
				t.Fatal(got)
			}
		})
	}
}

func TestMapLocalFrames(t *testing.T) {
	root := os.Getenv("POE_MAP_TEST_DIR")
	if root == "" {
		t.Skip("optional local captures")
	}
	for i, name := range []string{"map1", "map2", "rest3", "rest4"} {
		file, err := os.Open(filepath.Join(root, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		im, err := png.Decode(file)
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
		for slot := 0; slot <= [4]int{21, 23, 16, 11}[i]; slot++ {
			t.Run(fmt.Sprintf("%d-%d", i+1, slot), func(t *testing.T) {
				f := &snapshotFrame{pixel: func(x, y int) int { r, g, b, _ := im.At(x, y).RGBA(); return int((r>>8)<<16 | (g>>8)<<8 | (b >> 8)) }}
				got, err := readSnapshotFrame(t, "map-observe", f, map[string]any{"slot": slot, "chapter": i + 1, "popup": false})
				if err == nil && slot > 0 {
					shield := slot > [4]int{16, 19, 14, 10}[i]
					if (got["icon"] == "shield") != shield {
						t.Fatal(got)
					}
					wantBlue := got["icon"] == "round" || shield && (i == 2 || i == 3 || i == 1 && slot == 20)
					if got["blueCore"] != wantBlue || (got["icon"] == "town" && got["blueRing"] != true) {
						t.Fatal(got)
					}
				}
				if err != nil || got["chapter"] != float64(i+1) {
					t.Fatal(got, err)
				}
			})
		}
	}
}

func TestMapPanelLocalFrames(t *testing.T) {
	root := os.Getenv("POE_MAP_TEST_DIR")
	if root == "" {
		t.Skip("optional local captures")
	}
	for _, example := range []struct {
		name          string
		chapter, slot int
		side          string
	}{
		{"slot10", 1, 10, "ABOVE"},
		{"low1", 1, 16, "ABOVE"},
		{"blank3", 3, 13, "ABOVE"},
		{"cave3", 3, 2, "BELOW"},
		{"blue4", 4, 4, "BELOW"},
		{"town4", 4, 3, "BELOW"},
	} {
		t.Run(example.name, func(t *testing.T) {
			file, err := os.Open(filepath.Join(root, example.name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			im, err := png.Decode(file)
			if err != nil {
				t.Fatal(err)
			}
			f := &snapshotFrame{pixel: func(x, y int) int { r, g, b, _ := im.At(x, y).RGBA(); return int((r>>8)<<16 | (g>>8)<<8 | (b >> 8)) }}
			got, err := readSnapshotFrame(t, "map-observe", f, map[string]any{"slot": example.slot, "chapter": example.chapter, "popup": true})
			if err != nil || got["side"] != example.side {
				t.Fatal(got, err)
			}
		})
	}
}
