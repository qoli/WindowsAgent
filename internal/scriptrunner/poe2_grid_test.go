package scriptrunner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

type gridBroker struct {
	inventoryStrip
	pad   bool
	bad   string
	pixel func(x, y int) int
}

func (b *gridBroker) Call(_ context.Context, ns, op string, args map[string]any) (any, error) {
	i := b.calls
	b.calls++
	left, delta := 1692, 0
	if b.pad {
		left, delta = 1676, 88
	}
	if i >= 6 {
		return nil, errors.New("too many strips")
	}
	top := []int{1132, 816, 888, 956, 1028, 1096}[i] + delta
	height := 12
	if i == 0 {
		height = 16
	}
	if ns != "screen" || op != "readRegion" || args["sampling"] != "native" || args["x"] != int64(left*3/4) || args["y"] != int64(top*3/4) || args["w"] != int64(636) || args["h"] != int64(height*3/4) {
		return nil, fmt.Errorf("bad region %v", args)
	}
	pixels := make([]any, 848*height)
	for n := range pixels {
		x, y := n%848, n/848
		p := 0
		switch {
		case b.pixel != nil:
			p = b.pixel(left+x, top+y)
		case i == 0:
			if y == 6 && b.bad != "rail" {
				p = 0x674e33
			}
		case i == 1 && x < 70:
			p = 0x680505
		case i == 5 && x > 776:
			p = 0x090961
		case i == 3 && x < 70:
			p = 0x505050
		case y < 8:
			p = 0x141414
		case y < 10:
			p = 0x080808
		}
		pixels[n] = int64(p)
	}
	pid := 7
	if b.bad == "pid" && i == 2 {
		pid++
	}
	if b.bad == "region" {
		left++
	}
	if b.bad == "pixels" {
		pixels = pixels[:len(pixels)-1]
	}
	stamp := fmt.Sprintf("2026-01-01T00:00:0%dZ", i)
	if i == 3 {
		switch b.bad {
		case "duplicate-time":
			stamp = "2026-01-01T00:00:02Z"
		case "reversed-time":
			stamp = "2026-01-01T00:00:01.9Z"
		case "bad-time":
			stamp = "staleZ"
		case "fraction":
			stamp = "2026-01-01T00:00:02.01Z"
		}
	}
	return map[string]any{
		"frame":          map[string]any{"width": 2560, "height": 1440, "capturedAt": stamp, "foreground": map[string]any{"processId": pid, "executableName": "PathOfExileSteam.exe"}},
		"physicalRegion": map[string]any{"left": left, "top": top, "width": 848, "height": height}, "sampling": "native",
		"image": map[string]any{"width": 848, "height": height, "encoding": "rgb24-packed", "pixels": pixels}}, nil
}

func runGrid(t *testing.T, b *gridBroker) ([]string, error) {
	t.Helper()
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/inventory-grid")
	pkg, err := scriptpackage.Load(root, "poe2/inventory-grid")
	if err != nil {
		t.Fatal(err)
	}
	if p := pkg.Manifest.Permissions.Screen; p.MaxCalls != 6 || p.MaxPixels != 64448 || p.CaptureMode != "resident-wgc" {
		t.Fatal(p)
	}
	r, err := New(b)
	if err != nil {
		t.Fatal(err)
	}
	layout := "KEYBOARD"
	if b.pad {
		layout = "CONTROLLER"
	}
	out, err := r.Run(context.Background(), pkg, map[string]any{"layout": layout})
	if err != nil {
		return nil, err
	}
	var got struct{ Cells []string }
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	return got.Cells, nil
}
func TestPoE2Grid(t *testing.T) {
	for _, pad := range []bool{false, true} {
		b := &gridBroker{pad: pad}
		slots, err := runGrid(t, b)
		if err != nil || b.calls != 6 || len(slots) != 60 {
			t.Fatalf("calls %d err %v", b.calls, err)
		}
		for i, v := range slots {
			want := "EMPTY"
			if i == 0 || i == 59 {
				want = "OCCUPIED"
			}
			if i == 24 {
				want = "UNKNOWN"
			}
			if v != want {
				t.Fatalf("%d got %s", i, v)
			}
		}
	}
	for _, bad := range []string{"region", "rail", "pid", "pixels"} {
		if _, err := runGrid(t, &gridBroker{bad: bad}); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestPoE2GridMiddleFrame(t *testing.T) {
	for _, fault := range []string{"duplicate-time", "reversed-time", "bad-time", "fraction"} {
		t.Run(fault, func(t *testing.T) {
			b := &gridBroker{bad: fault}
			_, err := runGrid(t, b)
			if fault == "fraction" {
				if err != nil || b.calls != 6 {
					t.Fatal(b.calls, err)
				}
			} else if err == nil || b.calls != 4 {
				t.Fatal(b.calls, err)
			}
		})
	}
}

func TestPoE2GridBrightFlaskNeedsBothBlueMargins(t *testing.T) {
	for _, pad := range []bool{false, true} {
		for _, tc := range []struct {
			name, want string
		}{
			{"wide", "OCCUPIED"}, {"wide-broken", "UNKNOWN"}, {"wide-dim", "UNKNOWN"}, {"glass", "OCCUPIED"}, {"plain", "UNKNOWN"}, {"one-side", "UNKNOWN"},
			{"broken-edge", "UNKNOWN"}, {"dim-centre", "UNKNOWN"}, {"grey-edge", "UNKNOWN"},
		} {
			t.Run(fmt.Sprintf("%v/%s", pad, tc.name), func(t *testing.T) {
				b := &gridBroker{pad: pad}
				b.pixel = func(x, y int) int {
					if pad {
						x, y = x+16, y-88
					}
					if y == 1138 {
						return 0x674e33
					}
					if y < 888 || y >= 900 {
						return 0
					}
					for _, centre := range []int{1731, 1942, 2503} {
						dx := x - centre
						if dx >= -34 && dx <= 32 && (tc.name == "wide" || tc.name == "wide-broken" || tc.name == "wide-dim") {
							if tc.name == "wide-broken" && dx == -33 && y == 898 {
								return 0x656565
							}
							if tc.name == "wide-dim" && dx == 0 {
								return 0x191919
							}
							if dx <= -33 || dx >= 31 {
								return 0x0e0d42
							}
							return 0x656565
						}
						if dx < -32 || dx > 32 {
							continue
						}
						if (dx <= -30 || dx >= 28) && tc.name != "plain" {
							if tc.name == "one-side" && dx > 0 || tc.name == "broken-edge" && dx == 30 && y == 898 {
								return 0x656565
							}
							if tc.name == "grey-edge" {
								return 0x303044
							}
							return 0x0e0d42
						}
						if tc.name == "dim-centre" {
							return 0x191919
						}
						return 0x656565
					}
					return 0
				}
				slots, err := runGrid(t, b)
				if err != nil || b.calls != 6 || len(slots) != 60 {
					t.Fatal(b.calls, err)
				}
				for _, index := range []int{12, 15, 23} {
					if slots[index] != tc.want {
						t.Fatalf("cell %d: got %s, want %s", index, slots[index], tc.want)
					}
				}
			})
		}
	}
}

func TestPoE2InventoryRailProbe(t *testing.T) {
	for _, want := range []string{"NONE", "AMBIGUOUS", "KEYBOARD", "CONTROLLER", "pixels", "box"} {
		t.Run(want, func(t *testing.T) {
			b := &snapshotFrame{bad: want, pixel: func(x, y int) int {
				if y == 1138 && (want == "KEYBOARD" || want == "AMBIGUOUS") || y == 1226 && (want == "CONTROLLER" || want == "AMBIGUOUS") {
					return 0x674e33
				}
				return 0
			}}
			got, err := readSnapshotFrame(t, "inventory-grid", b, map[string]any{"layout": "PROBE"})
			if want == "pixels" || want == "box" {
				if err == nil {
					t.Fatal("accepted malformed rail")
				}
				return
			}
			if err != nil || got["rail"] != want || b.calls != 1 || b.total != 2*848*16 {
				t.Fatal(got, err, b.calls, b.total)
			}
		})
	}
}

func TestPoE2ShadedHelmet(t *testing.T) {
	for _, tc := range []struct{ fault, want string }{{"ok", "OCCUPIED"}, {"isolated", "UNKNOWN"}, {"broken-margin", "UNKNOWN"}, {"too-dark", "UNKNOWN"}} {
		t.Run(tc.fault, func(t *testing.T) {
			b := &gridBroker{pixel: func(x, y int) int {
				if y == 1138 {
					return 0x674e33
				}
				if y < 1028 || y >= 1040 {
					return 0
				}
				if x >= 1770 && x < 1832 && tc.fault != "isolated" {
					return 0x121263
				}
				dx := x - 1731
				if dx < -32 || dx >= 30 {
					return 0
				}
				if tc.fault == "broken-margin" && dx == -28 && y == 1030 {
					return 0x444444
				}
				if dx < -2 {
					return 0x090940
				}
				if dx < 12 {
					return 0x787878
				}
				if dx < 24 && tc.fault != "too-dark" {
					return 0x161616
				}
				return 0
			}}
			cells, err := runGrid(t, b)
			if err != nil || cells[36] != tc.want {
				t.Fatalf("got %v %v", cells, err)
			}
		})
	}
}

func TestPoE2InventorySweepPins(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/inventory-grid")
	pkg, err := scriptpackage.Load(root, "poe2/inventory-grid")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, after string
		pid, calls  int
	}{
		{"newer", "2025-12-31T23:59:59.999999999Z", 7, 6},
		{"equal", "2026-01-01T00:00:00.000000000Z", 7, 1},
		{"older", "2026-01-01T00:00:00.001Z", 7, 1},
		{"wrong-pid", "2025-12-31T23:59:59Z", 8, 1},
		{"no-pid", "2025-12-31T23:59:59Z", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &gridBroker{}
			r, err := New(b)
			if err != nil {
				t.Fatal(err)
			}
			in := map[string]any{"layout": "KEYBOARD", "after": tc.after}
			if tc.pid != 0 {
				in["expectedProcessId"] = tc.pid
			}
			_, err = r.Run(context.Background(), pkg, in)
			if (err == nil) != (tc.calls == 6) || b.calls != tc.calls {
				t.Fatalf("calls=%d err=%v", b.calls, err)
			}
		})
	}
}

type keyboardFrameBroker struct {
	gridBroker
	batches int
}

func (b *keyboardFrameBroker) Call(ctx context.Context, ns, op string, args map[string]any) (any, error) {
	b.batches++
	if ns != "screen" || op != "readRegions" || args["sampling"] != "native" || b.batches != 1 {
		return nil, errors.New("expected one native batch")
	}
	var parts []any
	var frame any
	for _, raw := range args["regions"].([]any) {
		region := raw.(map[string]any)
		region["sampling"] = "native"
		result, err := b.gridBroker.Call(ctx, ns, "readRegion", region)
		if err != nil {
			return nil, err
		}
		strip := result.(map[string]any)
		if frame == nil {
			frame = strip["frame"]
		}
		parts = append(parts, map[string]any{"physicalRegion": strip["physicalRegion"], "image": strip["image"]})
	}
	if b.bad == "missing" {
		parts = parts[:5]
	}
	if b.bad == "swapped" {
		parts[2], parts[3] = parts[3], parts[2]
	}
	return map[string]any{"frame": frame, "regions": parts, "sampling": "native"}, nil
}

func TestKeyboardFrame(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/inventory-grid")
	pkg, err := scriptpackage.Load(root, "poe2/inventory-grid")
	if err != nil {
		t.Fatal(err)
	}
	sweep := &gridBroker{}
	want, err := runGrid(t, sweep)
	if err != nil || sweep.calls != 6 {
		t.Fatal(err, sweep.calls)
	}
	for _, bad := range []string{"", "missing", "swapped", "region", "pixels", "rail", "stale", "wrong-pid"} {
		t.Run(bad, func(t *testing.T) {
			b := &keyboardFrameBroker{gridBroker: gridBroker{bad: bad}}
			r, err := New(b)
			if err != nil {
				t.Fatal(err)
			}
			in := map[string]any{"layout": "KEYBOARD_FRAME", "expectedProcessId": 7, "after": "2025-12-31T23:59:59Z"}
			if bad == "stale" {
				in["after"] = "2026-01-01T00:00:00Z"
			}
			if bad == "wrong-pid" {
				in["expectedProcessId"] = 8
			}
			out, err := r.Run(context.Background(), pkg, in)
			if (err != nil) != (bad != "") || b.batches != 1 || b.calls != 6 {
				t.Fatalf("batches=%d strips=%d err=%v", b.batches, b.calls, err)
			}
			if err != nil {
				return
			}
			var got struct{ Cells, Times []string }
			if json.Unmarshal(out, &got) != nil || len(got.Times) != 1 || len(got.Cells) != 60 {
				t.Fatal(string(out))
			}
			for i, v := range got.Cells {
				if v != want[i] {
					t.Fatalf("cell %d got %s want %s", i, v, want[i])
				}
			}
		})
	}
}

func TestKeyboardShadedRedPair(t *testing.T) {
	for _, tc := range []struct{ fault, want string }{
		{"left", "OCCUPIED"}, {"right", "OCCUPIED"}, {"isolated", "UNKNOWN"}, {"broken-left", "UNKNOWN"}, {"broken-right", "UNKNOWN"}, {"dark", "UNKNOWN"}, {"both-weak", "UNKNOWN"}, {"pad", "UNKNOWN"}, {"last-column", "OCCUPIED"},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			left, right, top, rail := 2012, 2082, 956, 1138
			if tc.fault == "last-column" {
				left, right = 2433, 2503
			}
			if tc.fault == "pad" {
				left -= 16
				right -= 16
				top += 88
				rail += 88
			}
			weak, other, index := left, right, 28
			if tc.fault == "right" || tc.fault == "last-column" {
				weak, other, index = right, left, 29
			}
			if tc.fault == "last-column" {
				index = 35
			}
			b := &gridBroker{pad: tc.fault == "pad", pixel: func(x, y int) int {
				if y == rail {
					return 0x674e33
				}
				if y < top || y >= top+12 {
					return 0
				}
				if (tc.fault == "broken-left" && x == left-28 || tc.fault == "broken-right" && x == right+30) && y == top+4 {
					return 0x333333
				}
				if x >= other-32 && x <= other+32 && tc.fault != "both-weak" && tc.fault != "isolated" {
					return 0x580808
				}
				if x >= weak-32 && x <= weak+32 || tc.fault == "both-weak" && x >= other-32 && x <= other+32 {
					if x <= left-16 || x >= right+16 {
						return 0x580808
					}
					if tc.fault == "dark" {
						return 0
					}
					return 0x161616
				}
				return 0
			}}
			cells, err := runGrid(t, b)
			if err != nil || cells[index] != tc.want {
				t.Fatal(tc, cells, err)
			}
			if tc.fault == "both-weak" && cells[index+1] != "UNKNOWN" {
				t.Fatal("cascaded", cells)
			}
		})
	}
}

// The even lattice sees 160 mid-tone pixels. Only the complete recessed
// texture qualifies, including the pixels between the original samples.
func TestKeyboardDenseEmptyTexture(t *testing.T) {
	for _, fault := range []string{"empty", "color", "bright", "center", "one-side", "dense", "controller", "all"} {
		t.Run(fault, func(t *testing.T) {
			pad := fault == "controller"
			b := &gridBroker{pad: pad, pixel: func(x, y int) int {
				if pad {
					x += 16
					y -= 88
				}
				if y == 1138 {
					return 0x674e33
				}
				line := -1
				for _, top := range []int{816, 888, 956, 1028, 1096} {
					if y >= top && y < top+12 {
						line = y - top
					}
				}
				if line < 0 {
					return 0
				}
				for i, c := range []int{1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503} {
					dx := x - c
					if dx < -30 || dx >= 30 {
						continue
					}
					if fault != "all" && y >= 1096 && (i < 3 || i >= 8) {
						return 0x680505
					}
					if line == 1 && dx == 1 {
						switch fault {
						case "color":
							return 0x190a19
						case "bright":
							return 0x404040
						case "center":
							return 0
						}
					}
					if dx == -22 || dx == 20 {
						if fault == "one-side" && dx == 20 {
							return 0x0a0a0a
						}
						if line < 8 {
							return 0
						}
						return 0x0a0a0a
					}
					if dx == -25 || dx == 21 || dx == -24 || dx == 23 || dx == -23 || dx == 22 && line < 4 {
						if fault == "dense" && dx%2 != 0 {
							return 0x191919
						}
						return 0x0a0a0a
					}
					return 0x191919
				}
				return 0
			}}
			cells, err := runGrid(t, b)
			if err != nil {
				t.Fatal(err)
			}
			for i, v := range cells {
				want := "UNKNOWN"
				if fault == "empty" || fault == "all" {
					want = "EMPTY"
				}
				if fault != "all" && i >= 48 && (i < 51 || i >= 56) {
					want = "OCCUPIED"
				}
				if v != want {
					t.Fatalf("cell %d got %s want %s", i, v, want)
				}
			}
		})
	}
}
