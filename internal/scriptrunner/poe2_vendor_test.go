package scriptrunner

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	_ "image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

// Replay through the actual native batch interface. Empty synthetic pixels
// exercise abstention without requiring any private game images in CI.
type vendorFrame struct {
	inventoryStrip
	frame image.Image
	pid   int
}

func (v vendorFrame) Call(_ context.Context, ns, op string, args map[string]any) (any, error) {
	var parts []any
	for _, raw := range args["regions"].([]any) {
		r := raw.(map[string]any)
		dim := func(k string) int { return int(r[k].(int64)) * 4 / 3 }
		x, y, w, h := dim("x"), dim("y"), dim("w"), dim("h")
		pixels := make([]any, w*h)
		for i := range pixels {
			red, green, blue, _ := v.frame.At(x+i%w, y+i/w).RGBA()
			pixels[i] = int64((red>>8)<<16 | (green>>8)<<8 | blue>>8)
		}
		parts = append(parts, map[string]any{"physicalRegion": map[string]any{"left": x, "top": y, "width": w, "height": h}, "image": map[string]any{"width": w, "height": h, "encoding": "rgb24-packed", "pixels": pixels}})
	}
	return map[string]any{"sampling": "native", "regions": parts, "frame": map[string]any{"width": 2560, "height": 1440, "capturedAt": "2026-01-01T00:00:00Z", "foreground": map[string]any{"processId": v.pid, "executableName": "PathOfExileSteam.exe"}}}, nil
}
func TestVendorScreen(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/observe-vendor")
	pkg, err := scriptpackage.Load(root, "poe2/observe-vendor")
	if err != nil {
		t.Fatal(err)
	}
	check := func(frame image.Image, mode, want string, pid int) {
		t.Helper()
		r, err := New(&vendorFrame{frame: frame, pid: pid})
		if err != nil {
			t.Fatal(err)
		}
		args := map[string]any{"mode": mode, "expectedProcessId": 7}
		if mode == "ANCHOR" {
			args["anchorX"] = 1218
			args["anchorY"] = 526
			if os.Getenv("POE2_VENDOR_SHIFTED") != "" {
				args["anchorX"] = 1184
				args["anchorY"] = 582
				if os.Getenv("POE2_VENDOR_ROUNDED") != "" {
					args["anchorX"] = 1147
					args["anchorY"] = 564
				}
			}
		}
		if mode == "QUOTE" {
			args["textX"] = 1743
			args["textY"] = 753
		}
		data, err := r.Run(context.Background(), pkg, args)
		if pid != 7 {
			if err == nil {
				t.Fatal("accepted wrong PID")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		var out struct{ State string }
		if json.Unmarshal(data, &out) != nil || out.State != want {
			t.Fatalf("%s want %s got %s", mode, want, data)
		}
	}
	black := image.NewUniform(image.Black)
	check(black, "LABEL", "UNKNOWN", 7)
	if path := os.Getenv("POE2_VENDOR_AFTER_CLOSE"); path != "" {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		im, _, err := image.Decode(f)
		if err != nil {
			t.Fatal(err)
		}
		check(im, "LABEL", "LABEL", 7)
	}
	check(black, "PANEL", "UNKNOWN", 7)
	check(black, "QUOTE", "UNKNOWN", 7)
	check(black, "PANEL", "", 8)
	check(black, "ANCHOR", "UNKNOWN", 7)
	if path := os.Getenv("POE2_VENDOR_SHIFTED"); path != "" {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		im, _, err := image.Decode(f)
		if err != nil {
			t.Fatal(err)
		}
		check(im, "ANCHOR", "DIALOGUE", 7)
	}
	if path := os.Getenv("POE2_VENDOR_TWO_BUYBACK_TABS"); path != "" {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		im, _, err := image.Decode(f)
		if err != nil {
			t.Fatal(err)
		}
		check(im, "PANEL", "SHOP", 7)
	}
	if dir := os.Getenv("POE2_VENDOR_FIXTURES"); dir != "" {
		for _, tc := range []struct{ name, mode, want string }{
			{"hud", "LABEL", "LABEL"}, {"near", "LABEL", "LABEL"}, {"dialog", "PANEL", "DIALOGUE"}, {"stash", "PANEL", "UNKNOWN"}, {"stock", "PANEL", "SHOP"}, {"offer", "QUOTE", "QUOTE"}, {"stock", "QUOTE", "UNKNOWN"}, {"sold", "PANEL", "SHOP"}, {"buyback", "PANEL", "BUYBACK"}, {"covered", "PANEL", "UNKNOWN"},
		} {
			t.Run(tc.name+tc.mode, func(t *testing.T) {
				f, err := os.Open(filepath.Join(dir, tc.name+".png"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				im, _, err := image.Decode(f)
				if err != nil {
					t.Fatal(err)
				}
				check(im, tc.mode, tc.want, 7)
				if tc.name == "sold" {
					for _, edge := range []struct {
						x, w int
						want string
					}{{712, 67, "SHOP"}, {792, 79, "BUYBACK"}, {712, 49, "UNKNOWN"}, {724, 67, "UNKNOWN"}} {
						frame := image.NewRGBA(im.Bounds())
						draw.Draw(frame, frame.Bounds(), im, image.Point{}, draw.Src)
						draw.Draw(frame, image.Rect(384, 360, 1288, 364), image.Black, image.Point{}, draw.Src)
						draw.Draw(frame, image.Rect(edge.x, 360, edge.x+edge.w, 364), image.White, image.Point{}, draw.Src)
						check(frame, "PANEL", edge.want, 7)
						draw.Draw(frame, image.Rect(930, 360, 1008, 364), image.White, image.Point{}, draw.Src)
						check(frame, "PANEL", "UNKNOWN", 7)
					}
				}
				if tc.name == "stock" || tc.name == "sold" {
					cells, err := runGrid(t, &gridBroker{pixel: func(x, y int) int {
						r, g, b, _ := im.At(x, y).RGBA()
						return int((r>>8)<<16 | (g>>8)<<8 | b>>8)
					}})
					if err != nil {
						t.Fatal(err)
					}
					for i, state := range cells {
						want := "EMPTY"
						if i == 0 && tc.name == "stock" {
							want = "OCCUPIED"
						}
						if state != want {
							t.Errorf("cell %d got %s expected %s", i, state, want)
						}
					}
				}
			})
		}
	}
}

// Synthetic bright strokes on black exercise the actual native anchor path.
func TestVendorDialogueRounding(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/observe-vendor")
	pkg, err := scriptpackage.Load(root, "poe2/observe-vendor")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                 string
		tradeX, tradeY, byeX int
		want                 string
	}{
		{"aligned", 0, 0, 0, "DIALOGUE"}, {"left", -1, 0, 0, "DIALOGUE"}, {"rounded", 1, -1, -1, "DIALOGUE"},
		{"outside", -2, 0, 0, "UNKNOWN"}, {"missing-bye", 0, 0, 4, "UNKNOWN"}, {"ambiguous", 0, 0, 0, "UNKNOWN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			im := image.NewRGBA(image.Rect(1100, 450, 1650, 980))
			drawRun := func(x, y, w int, indices []int) {
				for _, i := range indices {
					im.Set(x+i%w, y+i/w, color.White)
				}
			}
			name := []int{416, 961, 2798, 403, 905, 653, 422, 1452, 912, 389, 277, 1199, 1246, 2137, 1048, 1042, 2281, 1789, 2554, 967, 1274, 2661, 1138, 288}
			trade := []int{3226, 1930, 1395, 2417, 1725, 949, 2888, 2502, 1578, 3354, 940, 1696, 429, 1787, 769, 2058, 2093, 2874, 1788, 3195, 1019, 1037, 3596, 2668}
			bye := []int{295, 773, 506, 1164, 711, 276, 606, 920, 685, 408, 437, 869, 500, 895, 900, 1125, 742, 659, 891, 635, 889, 405, 767, 894}
			drawRun(1165, 526, 108, name)
			drawRun(1417+tc.tradeX, 810+tc.tradeY, 164, trade)
			drawRun(1529+tc.byeX, 874, 52, bye)
			if tc.name == "ambiguous" {
				drawRun(1416, 810, 164, trade)
			}
			r, err := New(&vendorFrame{frame: im, pid: 7})
			if err != nil {
				t.Fatal(err)
			}
			data, err := r.Run(context.Background(), pkg, map[string]any{"mode": "ANCHOR", "expectedProcessId": 7, "anchorX": 1219, "anchorY": 540})
			var out struct {
				State string
				X, Y  int
			}
			if err != nil || json.Unmarshal(data, &out) != nil || out.State != tc.want {
				t.Fatal(err, string(data))
			}
			if out.State == "DIALOGUE" && (out.X != 1497+tc.tradeX || out.Y != 822+tc.tradeY) {
				t.Fatal(out)
			}
		})
	}
}

func TestVendorShopTranslation(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/observe-vendor")
	pkg, err := scriptpackage.Load(root, "poe2/observe-vendor")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		dx, dy int
		want   string
	}{
		{"original", 0, 0, "SHOP"}, {"right", 1, 0, "SHOP"}, {"up-left", -1, -1, "SHOP"}, {"down", 0, 1, "SHOP"},
		{"outside", 2, 0, "UNKNOWN"}, {"split", 1, 0, "UNKNOWN"}, {"covered", 1, 0, "UNKNOWN"},
		{"ambiguous", 0, 0, "UNKNOWN"}, {"double-tab", 1, 0, "UNKNOWN"}, {"bad-edge", 1, 0, "UNKNOWN"},
		{"buyback", 1, 0, "BUYBACK"}, {"quote", 1, 0, "QUOTE"}, {"no-coin", 1, 0, "UNKNOWN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			im := image.NewRGBA(image.Rect(0, 0, 2560, 1440))
			drawShop := func(dx, dy int) {
				stroke := func(x, y, width int, points []int) {
					for _, i := range points {
						im.Set(x+dx+i%width, y+dy+i/width, color.White)
					}
				}
				stroke(764, 264, 144, []int{3741, 2386, 2189, 979, 2641, 3498, 3109, 2014, 1266, 2700, 1486, 1210, 3128, 3318, 465, 1980, 3051, 452, 1103, 818, 587, 443, 3598, 2867})
				if tc.name != "covered" {
					stroke(1256, 256, 24, []int{139, 399, 2, 561, 285, 584, 386, 67, 410, 520, 213, 441, 425, 47, 166, 49, 343, 261, 474, 490, 306, 439, 416, 453})
				}
				if tc.name == "split" {
					dx = 0
				}
				stroke(2076, 76, 76, []int{1839, 1332, 316, 1551, 2238, 1596, 2291, 2121, 2405, 1430, 1014, 1219, 1421, 1618, 1193, 2311, 546, 953, 1627, 727, 2015, 930, 89, 647})

			}
			drawShop(tc.dx, tc.dy)
			if tc.name == "ambiguous" {
				drawShop(1, 0)
			}
			edge := func(x, w int) {
				draw.Draw(im, image.Rect(x, 362+tc.dy, x+w, 363+tc.dy), image.White, image.Point{}, draw.Src)
			}
			switch tc.name {
			case "double-tab":
				edge(804, 69)
				edge(930, 79)
			case "buyback":
				edge(838, 79)
			case "bad-edge":
				edge(804, 74)
			default:
				edge(804, 69)
			}
			args := map[string]any{"expectedProcessId": 7, "mode": "PANEL"}
			if tc.name == "quote" || tc.name == "no-coin" {
				args["mode"], args["textX"], args["textY"] = "QUOTE", 1743, 753
				if tc.name == "quote" {
					draw.Draw(im, image.Rect(1700, 740, 1720, 750), image.NewUniform(color.RGBA{220, 150, 20, 255}), image.Point{}, draw.Src)
				}
			}
			r, err := New(&vendorFrame{frame: im, pid: 7})
			if err != nil {
				t.Fatal(err)
			}
			data, err := r.Run(context.Background(), pkg, args)
			var out struct{ State string }
			if err != nil || json.Unmarshal(data, &out) != nil || out.State != tc.want {
				t.Fatal(tc.want, string(data), err)
			}
		})
	}
}
