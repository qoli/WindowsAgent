package scriptrunner

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/observer"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/regionbatch"
	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

// Synthetic native frames keep the actual player, data and pixels off disk.
type snapshotFrame struct {
	inventoryStrip
	pixel func(int, int) int
	bad   string
	total int
}

// Match the native viewport rounding of the real Observer, including
// two-pixel strips projected from a single reference row.
func nativeBatch(args map[string]any, bad string, pixel func(x, y, top int) int) (any, int, error) {
	req, err := observer.ParseScreenRequest("readRegions", args, 65536)
	if err != nil {
		return nil, 0, err
	}
	plan, err := regionbatch.Map(req, 2560, 1440)
	if err != nil {
		return nil, 0, err
	}
	parts := make([]any, len(plan.Regions))
	for n, box := range plan.Regions {
		pix := make([]any, box.Width*box.Height)
		for i := range pix {
			pix[i] = int64(pixel(box.Left+i%box.Width, box.Top+i/box.Width, box.Top))
		}
		if bad == "pixels" && n == len(parts)-1 {
			pix = pix[1:]
		}
		if bad == "box" && n == len(parts)-1 {
			box.Top++
		}
		parts[n] = map[string]any{
			"physicalRegion": map[string]any{"left": box.Left, "top": box.Top, "width": box.Width, "height": box.Height},
			"image":          map[string]any{"width": box.Width, "height": box.Height, "encoding": "rgb24-packed", "pixels": pix},
		}
	}
	pid, width, exe := 7, 2560, "PathOfExileSteam.exe"
	switch bad {
	case "exe":
		exe = "outside.exe"
	case "pid":
		pid = 0
	case "width":
		width = 1920
	case "short":
		parts = parts[:len(parts)-1]
	case "reordered":
		parts[0], parts[1] = parts[1], parts[0]
	}
	return map[string]any{
		"sampling": "native", "regions": parts,
		"frame": map[string]any{"width": width, "height": 1440, "capturedAt": "2026-01-01T00:00:01Z", "foreground": map[string]any{"processId": pid, "executableName": exe}},
	}, plan.Pixels, nil
}

func (b *snapshotFrame) Call(_ context.Context, ns, op string, args map[string]any) (any, error) {
	if ns == "screen" && op == "readRegions" {
		b.calls++
		fault := b.bad
		if b.calls > 1 {
			fault = strings.TrimPrefix(fault, "profile-")
		}
		result, total, err := nativeBatch(args, fault, func(x, y, top int) int { return b.pixel(x, y) })
		b.total += total
		if err == nil && b.calls > 1 {
			frame := result.(map[string]any)["frame"].(map[string]any)
			if fault != "stale" {
				frame["capturedAt"] = fmt.Sprintf("2026-01-01T00:00:%02dZ", b.calls)
			}
			if fault == "changed" {
				frame["foreground"].(map[string]any)["processId"] = 8
			}
		}
		return result, err
	}
	if ns != "screen" || op != "readRegion" || args["sampling"] != "native" {
		return nil, fmt.Errorf("unexpected operation %s.%s %v", ns, op, args)
	}
	native := func(name string) int { return int(args[name].(int64)) * 4 / 3 }
	x, y, w, h := native("x"), native("y"), native("w"), native("h")
	b.calls++
	b.total += w * h
	pix := make([]any, w*h)
	for i := range pix {
		pix[i] = int64(b.pixel(x+i%w, y+i/w))
	}
	pid, width := 7, 2560
	exe := "PathOfExileSteam.exe"
	switch b.bad {
	case "exe":
		exe = "outside.exe"
	case "pid":
		if b.calls > 1 {
			pid++
		}
	case "width":
		width = 1920
	case "pixels":
		pix = pix[:len(pix)-1]
	case "box":
		x++
	}
	return map[string]any{
		"frame":    map[string]any{"width": width, "height": 1440, "capturedAt": fmt.Sprintf("2026-01-01T00:00:%02dZ", b.calls), "foreground": map[string]any{"processId": pid, "executableName": exe}},
		"sampling": "native", "physicalRegion": map[string]any{"left": x, "top": y, "width": w, "height": h},
		"image": map[string]any{"width": w, "height": h, "encoding": "rgb24-packed", "pixels": pix},
	}, nil
}

func readSnapshotFrame(t *testing.T, name string, f *snapshotFrame, input map[string]any) (map[string]any, error) {
	t.Helper()
	path, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/" + name)
	pkg, err := scriptpackage.Load(path, "poe2/"+name)
	if err != nil {
		t.Fatal(err)
	}
	r, err := New(f)
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Run(context.Background(), pkg, input)
	limits := pkg.Manifest.Permissions.Screen
	if uint32(f.calls) > limits.MaxCalls || uint64(f.total) > limits.MaxPixels || limits.CaptureMode != "resident-wgc" {
		t.Fatal("screen budget", f.calls, f.total)
	}
	if err != nil {
		return nil, err
	}
	var obj map[string]any
	err = json.Unmarshal(out, &obj)
	return obj, err
}

func TestPoE2StashProfiles(t *testing.T) {
	for _, layout := range []string{"NORMAL", "QUAD_TOP", "QUAD_BOTTOM"} {
		for _, bad := range []string{"", "empty", "unknown", "profile-changed", "profile-stale", "profile-box", "profile-reordered", "profile-width", "profile-pixels", "profile-short"} {
			t.Run(layout+"/"+bad, func(t *testing.T) {
				f := &snapshotFrame{bad: bad, pixel: func(x, y int) int {
					switch {
					case y < 100:
						return 0xffdf80
					case x == 862:
						return 0x806050
					case x == 863 || bad == "unknown" || bad == "empty" && x%5 == 0:
						return 0
					case bad == "empty":
						return 0x141414
					default:
						return 0xffbaff
					}
				}}
				out, err := readSnapshotFrame(t, "stash-grid", f, map[string]any{"layout": layout, "profiles": true})
				want, wantCalls, wantPixels := float64(1<<50-1), 3, 64256
				if layout == "NORMAL" {
					wantCalls = 2
				}
				switch bad {
				case "empty", "unknown":
					want, wantCalls, wantPixels = -1, 1, 44096
					if bad == "unknown" {
						want = -2
					}
				case "":
				default:
					if err == nil || f.calls < 2 {
						t.Fatalf("accepted invalid column evidence or failed too early, calls=%d err=%v", f.calls, err)
					}
					return
				}
				if err != nil || f.calls != wantCalls || f.total != wantPixels || out["details"] != nil {
					t.Fatalf("calls=%d pixels=%d err=%v", f.calls, f.total, err)
				}
				profiles := out["profiles"].([]any)
				if len(out["profileTimes"].([]any)) != f.calls-1 || len(profiles) != len(out["cells"].([]any)) {
					t.Fatal("incomplete feature evidence")
				}
				for _, code := range profiles {
					if code != want {
						t.Fatalf("profile %v, want %v", code, want)
					}
				}
			})
		}
	}
	for _, layout := range []string{"CURRENCY", "GEMS_VISIBLE", "GEMS_FIRST_ROW"} {
		f := &snapshotFrame{}
		if _, err := readSnapshotFrame(t, "stash-grid", f, map[string]any{"layout": layout, "profiles": true}); err == nil || f.calls > 0 {
			t.Fatal("profile request accepted on", layout)
		}
	}
}

func TestPoE2StashColumnProfiles(t *testing.T) {
	for _, tc := range []struct {
		cols, first, end, batches int
		details                   bool
	}{
		{1, 1, 2, 1, true}, {3, 0, 12, 1, true},
		{5, 3, 10, 2, true}, {8, 7, 11, 2, true},
		{9, 1, 2, 1, false}, {4, 2, 12, 1, false},
	} {
		t.Run(fmt.Sprintf("%d-%d-%d", tc.cols, tc.first, tc.end), func(t *testing.T) {
			// Occupy the top and bottom only. Internal holes still count
			// towards the crop budget. Include the rightmost column.
			occupied := func(row, col int) bool {
				return col >= 12-tc.cols && col < 12 && (row == tc.first || row == tc.end-1)
			}
			f := &snapshotFrame{pixel: func(x, y int) int {
				switch {
				case y < 100:
					return 0xffdf80
				case x == 862:
					return 0x806050
				case x == 863:
					return 0
				case occupied((y-168)/70, (x-22)/70):
					return 0xffbaff
				case x%5 == 0:
					return 0
				default:
					return 0x141414
				}
			}}
			out, err := readSnapshotFrame(t, "stash-grid", f, map[string]any{"layout": "NORMAL", "profiles": true})
			if err != nil {
				t.Fatal(err)
			}
			details, ok := out["details"].([]any)
			if ok != tc.details || f.calls != tc.batches+1 || len(out["profileTimes"].([]any)) != tc.batches || f.total > 64256 {
				t.Fatalf("details=%v calls=%d pixels=%d", ok, f.calls, f.total)
			}
			if !ok {
				return
			}
			if len(details) != 144 {
				t.Fatal("short detail vector")
			}
			for i, d := range details {
				pair := d.([]any)
				if !occupied(i/12, i%12) {
					if len(pair) != 0 {
						t.Fatal("sampled empty", i)
					}
				} else if len(pair) != 2 || pair[0] != float64(1<<48-1) || pair[1] != pair[0] || out["profiles"].([]any)[i] != float64(1<<50-1) {
					t.Fatal("misaligned feature vector", i, pair)
				}
			}
		})
	}
}

func TestPoE2SnapshotFootprint(t *testing.T) {
	for _, layout := range []string{"NORMAL", "QUAD", "BACKPACK"} {
		for _, bad := range []string{"", "exe", "box", "width", "pixels", "hole", "dim"} {
			t.Run(layout+"/"+bad, func(t *testing.T) {
				pitch := 70
				if layout == "QUAD" {
					pitch = 35
				}
				b := &snapshotFrame{bad: bad, pixel: func(x, y int) int {
					if layout == "BACKPACK" {
						x -= 1696
						y -= 788
					} else {
						x -= 22
						y -= 168
					}
					if x < 0 || y < 0 || x >= pitch*2 || y >= pitch*3 || bad == "dim" || bad == "hole" && x >= pitch && y < pitch {
						return 0x101020
					}
					return 0x094209
				}}
				got, err := readSnapshotFrame(t, "stash-footprint", b, map[string]any{"row": 1, "column": 1, "layout": layout})
				if bad != "" && bad != "hole" && bad != "dim" {
					if err == nil {
						t.Fatal("accepted bad evidence")
					}
					return
				}
				w, h := 2., 3.
				if bad != "" {
					w, h = 0, 0
				}
				if err != nil || got["width"] != w || got["height"] != h {
					t.Fatal(got, err)
				}
			})
		}
	}
}

func TestPoE2SnapshotShortFootprint(t *testing.T) {
	for layout, pitch := range map[string]int{"NORMAL": 70, "QUAD": 35} {
		t.Run(layout, func(t *testing.T) {
			b := &snapshotFrame{pixel: func(x, y int) int {
				if x >= 22 && x < 22+pitch && y >= 168 && y < 168+pitch {
					return 0x094209
				}
				return 0x101020
			}}
			input := map[string]any{"row": 1, "column": 1, "layout": layout}
			full, err := readSnapshotFrame(t, "stash-footprint", b, input)
			if err != nil || full["width"] != 1. || full["height"] != 1. {
				t.Fatal(full, err)
			}
			fullPixels := b.total
			b.calls, b.total = 0, 0
			input["scanRows"] = 2
			short, err := readSnapshotFrame(t, "stash-footprint", b, input)
			if err != nil || short["width"] != full["width"] || short["height"] != full["height"] || b.calls != 1 || b.total*100 > 52*fullPixels {
				t.Fatalf("short=%v err=%v pixels=%d full=%d", short, err, b.total, fullPixels)
			}
			for _, limit := range []int{0, 5, 2} {
				b.calls, b.total = 0, 0
				input["scanRows"] = limit
				if limit == 2 {
					input["checkOrigin"] = true
				}
				if _, err = readSnapshotFrame(t, "stash-footprint", b, input); err == nil || b.calls != 0 {
					t.Fatal("invalid footprint request reached observer", input)
				}
			}
		})
	}
}

func TestPoE2SnapshotLabel(t *testing.T) {
	for _, bad := range []string{"", "antialias", "antialias-prefix", "antialias-suffix", "solid-gap", "expanded", "upper", "upper-guild", "lower", "expanded-guild", "lower-guild", "prefix", "suffix", "missing", "one", "box", "pixels", "exe", "width"} {
		t.Run(bad, func(t *testing.T) {
			cx, cy := 1100, 410
			if strings.HasPrefix(bad, "expanded") {
				cx, cy = 880, 291
			} else if strings.HasPrefix(bad, "upper") {
				cx, cy = 950, 156
			}
			if strings.HasPrefix(bad, "lower") {
				cx, cy = 1370, 708
			}
			b := &snapshotFrame{bad: bad, pixel: func(x, y int) int {
				x -= cx
				y -= cy - 11
				if strings.HasPrefix(bad, "lower") {
					y += 3
				}
				if (bad == "prefix" || bad == "upper-guild" || bad == "expanded-guild" || bad == "lower-guild") && x == -30 || bad == "suffix" && x == 32 {
					return 0xffffff
				}
				if strings.HasPrefix(bad, "antialias") && (y == 9 && x >= -19 && x <= -5 || bad == "antialias-prefix" && x == -30 || bad == "antialias-suffix" && x == 32) {
					return 0xb2b1c2
				}
				if bad == "solid-gap" && y == 9 && x >= -19 && x <= -5 {
					return 0xe4e4e4
				}
				if bad == "missing" || y < 0 || y > 22 {
					return 0x161616
				}
				if x < 0 && x >= -20 {
					switch y {
					case 5, 8, 11, 13, 16, 21:
						return 0xe4e4e4
					}
				}
				if x > 0 && x < 21 && bad != "one" {
					switch y {
					case 2, 3, 6, 7, 9, 12, 13, 15, 16, 18, 19:
						return 0xe4e4e4
					}
				}
				return 0x161616
			}}
			got, err := readSnapshotFrame(t, "stash-label-check", b, map[string]any{"x": cx, "y": cy})
			switch bad {
			case "box", "pixels", "exe", "width":
				if err == nil {
					t.Fatal("accepted corrupt label evidence")
				}
			default:
				if err != nil || got["matched"] != (bad == "" || bad == "antialias" || bad == "expanded" || bad == "upper" || bad == "lower") {
					t.Fatal(got, err)
				}
			}
		})
	}
}

func TestPoE2SnapshotInputMode(t *testing.T) {
	for _, tc := range []struct {
		name, panel, mode string
		left, right       int
	}{
		{"red", "HUD", "KEYBOARD", 0xd43d41, 0xd83b41},
		{"split", "HUD", "CONTROLLER", 0xce3840, 0x307ce4},
		{"obscured", "UNKNOWN", "UNKNOWN", 0xce3840, 0x454545},
		{"no-life", "UNKNOWN", "UNKNOWN", 0x111111, 0x307ce4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := &snapshotFrame{pixel: func(x, y int) int {
				if y < 1300 {
					return 0
				}
				if x < 160 {
					return tc.left
				}
				return tc.right
			}}
			got, err := readSnapshotFrame(t, "snapshot-panel", frame, map[string]any{})
			if err != nil || got["inputMode"] != tc.mode || got["panel"] != tc.panel || frame.calls != 1 || frame.total != 62592 {
				t.Fatal(got, err, frame.calls, frame.total)
			}
		})
	}
}

// Synthetic interior shading only. No chrome or grid lines.
func slotArt(x int, small bool) int {
	if x < 24 || x > 727 {
		return 0
	}
	pos := (x - 22) % 35
	if pos < 5 || pos > 29 {
		return 0
	}
	shape := []int{7, 12, 19, 20, 23, 24, 21, 2, 31, 24, 40, 4, 5}
	if (x-22)/35%2 != 0 {
		shape = []int{12, 6, 1, 38, 27, 28, 5, 24, 22, 25, 25, 18, 6}
	}
	if small {
		shape = []int{23, 6, 21, 20, 25, 26, 26, 24, 26, 24, 23, 19, 10}
	}
	return shape[(pos-5)/2] * 0x010101
}

func TestPoE2SnapshotPanel(t *testing.T) {
	for _, kind := range []string{"HUD", "CHARACTER", "STASH", "dense", "unclear", "hidden-list", "duplicate", "fire", "map-text", "pid", "UNKNOWN"} {
		t.Run(kind, func(t *testing.T) {
			b := &snapshotFrame{bad: kind, pixel: func(x, y int) int {
				if kind == "HUD" && y >= 1300 {
					return 0x990000
				}
				if kind == "UNKNOWN" || kind == "HUD" {
					return 0
				}
				if y >= 76 && y < 112 {
					if kind == "CHARACTER" {
						if y == 90 || y == 102 {
							return 0
						}
					} else if y == 93 || y == 94 || y == 105 {
						return 0
					}
					return 0xfedc94
				}
				if x >= 884 && kind != "hidden-list" {
					if y == 120 || y == 188 || x == 887 {
						return 0x866942
					}
					// Warm glyphs above and below a dark line meet the old
					// population checks but do not form two aligned arms.
					if kind == "map-text" && x >= 895 && x < 911 && y >= 135 && y <= 143 && y%2 == 1 && y != 139 {
						return 0xcd6240
					}
					if kind == "fire" && x >= 895 && x < 911 && y >= 135 && y <= 143 {
						return 0xe68a42
					}
					if x >= 895 && x < 911 && (y >= 166 && y <= 174 || kind == "duplicate" && y >= 135 && y <= 143) {
						if x >= 899 && x <= 904 && (y == 170 || y == 139) {
							return 0x221511
						}
						return 0xcd6240
					}
				}
				if kind == "unclear" {
					return 0x2e2e2e
				}
				return slotArt(x, kind == "dense")
			}}
			out, err := readSnapshotFrame(t, "snapshot-panel", b, map[string]any{})
			if kind == "duplicate" || kind == "hidden-list" || kind == "pid" {
				if err == nil {
					t.Fatal("accepted ambiguous panel")
				}
				return
			}
			if kind == "dense" || kind == "unclear" {
				want := map[string]string{"dense": "QUAD", "unclear": "UNSUPPORTED"}[kind]
				if err != nil || out["panel"] != "STASH" || out["layout"] != want {
					t.Fatal(out, err)
				}
				if kind == "dense" && (b.calls != 1 || b.total != 62592) {
					t.Fatal("expected a bounded survey of the interiors and active tab")
				}
				return
			}
			if kind == "fire" || kind == "map-text" {
				if err != nil || out["panel"] != "STASH" || out["selected"] != 2. || out["tabCount"] != 2. {
					t.Fatal(out, err)
				}
				return
			}
			if err != nil || out["panel"] != kind {
				t.Fatal(out, err)
			}
			if kind == "STASH" && (out["layout"] != "NORMAL" || out["selected"] != 2. || out["tabCount"] != 2.) {
				t.Fatal(out)
			}
			for _, expected := range []string{"HUD", "CHARACTER"} {
				b.calls, b.total = 0, 0
				got, err := readSnapshotFrame(t, "snapshot-panel", b, map[string]any{"verifyPanel": expected})
				if (err == nil) != (kind == expected) || err == nil && got["panel"] != expected || b.calls != 1 || b.total != 4288 {
					t.Fatalf("title-only check %s: got %v, %v, %d pixels", expected, got, err, b.total)
				}
			}
		})
	}
}

func TestPoE2BoundedIndex(t *testing.T) {
	for _, count := range []int{1, 2, 3, 4, 18, 24} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			center := 139 + (count-1)*63/2
			b := &snapshotFrame{pixel: func(x, y int) int {
				switch {
				case y >= 76 && y < 108:
					if y == 93 || y == 94 || y == 105 {
						return 0
					}
					return 0xffdf80
				case x >= 884:
					if y == 120 || y == center+19 || x == 887 {
						return 0x866942
					}
					if x >= 895 && x < 911 && y >= center-4 && y <= center+4 {
						if x >= 899 && x <= 904 && y == center {
							return 0x221511
						}
						return 0xcd6240
					}
					if x >= 922 && x <= 935 && x != 929 && y >= center-7 && y <= center+6 && y != center {
						return 0xbcb531
					}
				case y >= 168:
					return slotArt(x, true)
				}
				return 0
			}}
			tab := map[string]any{"index": count, "count": count}
			input := map[string]any{"expectedTab": tab}
			for _, verify := range []bool{false, true} {
				if verify {
					input["verifyLayout"] = "QUAD"
				}
				b.calls, b.total = 0, 0
				got, err := readSnapshotFrame(t, "snapshot-panel", b, input)
				if err != nil || got["layout"] != "QUAD" || got["selected"] != float64(count) || got["tabCount"] != float64(count) || b.total > 50000 || b.calls != 1 {
					t.Fatal(got, err, b.total, b.calls)
				}
			}
			for _, pair := range [][2]int{{1, count - 1}, {1, count + 1}, {count + 1, count}, {1, count}} {
				if pair == [2]int{count, count} {
					continue
				}
				tab["index"], tab["count"] = pair[0], pair[1]
				b.calls, b.total = 0, 0
				if _, err := readSnapshotFrame(t, "snapshot-panel", b, input); err == nil {
					t.Fatal("accepted a wrong pinned page", pair)
				}
			}
			b.calls, b.total = 0, 0
			input["verifyPanel"] = "HUD"
			if _, err := readSnapshotFrame(t, "snapshot-panel", b, input); err == nil || b.calls != 0 {
				t.Fatal("mixed title and layout requests reached the observer")
			}
		})
	}
}

// Coloured occupied backing with textured art, no slot boundaries.
func gemItem(x, y int) int {
	if x >= 64 && x < 80 && y%3 == 0 {
		return 0x98c9cd
	}
	return 0x11115a
}

func TestPoE2SnapshotVerifyLayout(t *testing.T) {
	for _, layout := range []string{"CURRENCY", "GEMS_VISIBLE", "FRAGMENTS", "SOCKETABLES", "WAYSTONES"} {
		t.Run(layout, func(t *testing.T) {
			gemY, gemHeight := 320, 4
			b := &snapshotFrame{pixel: func(x, y int) int {
				switch {
				case y >= 76 && y < 112:
					if y == 93 || y == 94 || y == 105 {
						return 0
					}
					return 0xffdf80
				case x >= 884:
					if y == 120 || y == 157 || x == 887 {
						return 0x866942
					}
					if x >= 895 && x < 911 && y >= 135 && y <= 143 {
						if x >= 899 && x <= 904 && y == 139 {
							return 0x221511
						}
						return 0xcd6240
					}
				case layout == "CURRENCY" && y >= 884:
					return slotArt(x, true)
				case layout == "CURRENCY" && y >= 236 && y < 240:
					return currencyInterior(x - 22)
				case layout == "GEMS_VISIBLE" && y >= 212 && y < 216:
					return gemIcon(x)
				case layout == "GEMS_VISIBLE" && y >= gemY && y < gemY+gemHeight && x >= 43 && x <= 100:
					return gemItem(x, y)
				case layout == "WAYSTONES" && y == 206:
					return 0xbb8541
				case layout == "FRAGMENTS" && y == 194, layout == "SOCKETABLES" && y == 178:
					if x < 310 {
						return 0xffdf80
					}
					return 0xbb8541
				}
				return 0
			}}
			discovered, err := readSnapshotFrame(t, "snapshot-panel", b, map[string]any{})
			if err != nil || discovered["layout"] != layout || b.calls != 1 {
				t.Fatal(discovered, b.calls, err)
			}
			b.calls, b.total = 0, 0
			verified, err := readSnapshotFrame(t, "snapshot-panel", b, map[string]any{"verifyLayout": layout})
			if err != nil || verified["layout"] != layout || verified["selected"] != 1. || verified["section"] != discovered["section"] || b.calls != 1 || b.total > 31696 {
				t.Fatal(verified, b.calls, b.total, err)
			}
			b.calls, b.total = 0, 0
			if layout == "CURRENCY" {
				if _, e := readSnapshotFrame(t, "snapshot-panel", b, map[string]any{"verifyLayout": "QUAD"}); e == nil {
					t.Fatal("currency with lower free slots accepted as quad")
				}
				b.calls, b.total = 0, 0
			}
			wrong := "CURRENCY"
			if layout == wrong {
				wrong = "GEMS_VISIBLE"
			}
			if _, err := readSnapshotFrame(t, "snapshot-panel", b, map[string]any{"verifyLayout": wrong}); err == nil || b.calls != 1 {
				t.Fatal("failed to stop on missing layout signature", b.calls, err)
			}
			b.calls, b.total = 0, 0
			lower := map[string]any{"verifyLayout": layout, "gemViewport": true}
			if _, err := readSnapshotFrame(t, "snapshot-panel", b, lower); err == nil || b.calls != 0 {
				t.Fatal("unbound lower view reached the observer")
			}
			lower["expectedTab"] = map[string]any{"index": 1, "count": 1}
			if _, err := readSnapshotFrame(t, "snapshot-panel", b, lower); err == nil || layout != "GEMS_VISIBLE" && b.calls != 0 {
				t.Fatal("accepted a partial icon or unrelated layout as a gem viewport")
			}
			if layout == "GEMS_VISIBLE" {
				gemY, gemHeight = 330, 61
				b.calls, b.total = 0, 0
				out, err := readSnapshotFrame(t, "snapshot-panel", b, lower)
				if err != nil || out["layout"] != layout || b.calls != 1 || fmt.Sprint(out["gemRows"]) != "[359]" {
					t.Fatal(out, b.calls, err)
				}
			}
		})
	}
}

func TestPoE2GemPanelClipping(t *testing.T) {
	const count = 24
	const last = 139 + (count-1)*63/2
	input := map[string]any{"expectedTab": map[string]any{"index": count, "count": count}, "verifyLayout": "GEMS_VISIBLE", "gemViewport": true}
	for _, test := range []struct {
		name    string
		centers []int
		want    string
	}{
		{"clipped-ends", []int{258, 365, 472, 579, 686, 793, 900, 1007}, "[365 472 579 686 793 900]"},
		{"dense", []int{322, 386, 450, 514, 578, 642, 706, 770, 834, 898, 962}, "[322 386 450 514 578 642 706 770 834 898 962]"},
		{"mixed", []int{322, 429, 493, 557, 664, 771, 835, 942}, "[322 429 493 557 664 771 835 942]"},
		{"rounding", []int{297, 405, 512, 619, 726, 833, 940}, "[297 405 512 619 726 833 940]"},
		{"one-pixel-clipped", []int{366, 473, 580, 687, 794, 901, 965}, "[366 473 580 687 794 901]"},
		{"cross-bottom", []int{271, 378, 485, 592, 699, 806, 913, 1020}, "[378 485 592 699 806 913]"},
		{"cross-wrap", []int{269, 333, 440, 547, 654, 761, 868, 932, 996}, "[333 440 547 654 761 868 932]"},
		{"clipped-top", []int{283, 390, 497, 604}, "[390 497 604]"},
		{"missing-row", []int{322, 429, 643}, ""},
		{"occluded", []int{322, 429, 536}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := &snapshotFrame{pixel: func(x, y int) int {
				switch {
				case y >= 76 && y < 108:
					if y == 93 || y == 94 || y == 105 {
						return 0
					}
					return 0xffdf80
				case x >= 884:
					if y == 120 || y == last+19 || x == 887 {
						return 0x866942
					}
					if x >= 895 && x < 911 && y >= last-4 && y <= last+4 {
						if x >= 899 && x <= 904 && y == last {
							return 0x221511
						}
						return 0xcd6240
					}
				case y >= 212 && y < 216:
					return gemIcon(x)
				case x >= 43 && x <= 100:
					for _, center := range test.centers {
						if test.name == "occluded" && center == 429 && y >= 400 && y <= 408 || test.name == "rounding" && y == 436 {
							return 0
						}
						if y >= center-29 && y <= center+31 {
							if strings.HasPrefix(test.name, "cross-") {
								// The artwork interrupts both patches, then exposes an
								// interior run that could be stitched to a clipped row.
								if (test.name == "cross-bottom" && center == 913 && y >= 925 && y < 935) ||
									(test.name == "cross-wrap" && center == 932 && y >= 928 && y < 935) {
									return 0
								}
								if center%2 == 0 && (x < 64 || x >= 80) {
									return 0x521411
								}
							}
							return gemItem(x, y)
						}
					}
				}
				return 0
			}}
			v, err := readSnapshotFrame(t, "snapshot-panel", f, input)
			if test.want == "" {
				if err == nil || !strings.Contains(err.Error(), "SNAPSHOT_GEM_ROWS") {
					t.Fatal("invalid gem sequence accepted", err)
				}
				return
			}
			if err != nil || fmt.Sprint(v["gemRows"]) != test.want || f.calls != 1 {
				t.Fatal(err, v, f.calls)
			}
			if strings.HasPrefix(test.name, "cross-") || test.name == "clipped-top" {
				rows := []any{}
				for _, y := range v["gemRows"].([]any) {
					rows = append(rows, int(y.(float64)))
				}
				grid, e := readSnapshotFrame(t, "stash-grid", &snapshotFrame{pixel: f.pixel}, map[string]any{"layout": "GEMS_VISIBLE", "gemViewport": rows})
				if e != nil || len(grid["cells"].([]any)) != len(rows)*12 {
					t.Fatalf("grid mismatch %v", e)
				}
			}

		})
	}
}

func TestPoE2GemViewports(t *testing.T) {
	for _, test := range []string{"inner-top", "inner-bottom", "inner-broken", "inner-gap", "inner-tip", "inner-mixed", "flat", "missing", "masked", "near-before", "near-after", "near-both", "near-weak", "near-double", "near-run", "spark-before", "spark-after", "two-columns", "two-rows", "both-ends", "top", "bottom", "middle", "bevel", "wrong-stop", "no-thumb", "broken-thumb", "no-divider", "moved", "clipped", "pitch", "reordered", "non-gem", "profiles"} {
		t.Run(test, func(t *testing.T) {
			first, observed := 2, "BOTTOM"
			ys := []int{359, 466, 573, 680, 787, 894, 958}
			if test == "top" {
				first, observed = 1, "TOP"
				ys = []int{322, 429, 536, 643, 750, 857, 964}
			}
			if test == "middle" {
				observed = "MIDDLE"
			}
			if test == "wrong-stop" {
				observed = "TOP"
			}
			if test == "no-thumb" || test == "broken-thumb" {
				observed = "OTHER"
			}
			bands := map[int]int{}
			for i, y := range ys {
				bands[(y-2)/4] = []int{0, 4, 2, 5, 1, 3, 1, 12, 7}[first+i]
			}
			f := &snapshotFrame{pixel: func(x, y int) int {
				if y == 88 {
					return 0xffdf80
				}
				if strings.HasPrefix(test, "inner-") && x >= 833 && x <= 835 {
					if test == "inner-bottom" {
						y = 911 - y
					}
					if y == 340 && (x == 835 || test == "inner-tip" && x == 833) || y == 344 && test == "inner-gap" && x == 833 {
						return 0x3c3a36
					}
					if y < 347 || y > 564 || y == 348 && (x == 835 || test == "inner-broken" && x == 833) || test == "inner-mixed" && y == 349 && x == 833 {
						return 0x302c27
					}
					return 0xaa9466
				}
				if strings.HasPrefix(test, "near-") && (x == 834 || x == 835) {
					if y >= 350 && y <= 586 && (test != "near-weak" || x == 834) {
						return 0xa19066
					}
					if y == 340 && test != "near-after" && (x == 835 || test == "near-double") ||
						y == 341 && x == 835 && test == "near-run" ||
						y == 588 && x == 834 && (test == "near-after" || test == "near-both") {
						return 0x3c3a36
					}
					return 0x222222
				}
				if test == "spark-before" || test == "spark-after" || test == "two-columns" || test == "two-rows" || test == "both-ends" {
					if x == 834 || x == 835 {
						if y >= 413 && y <= 610 {
							return 0x695942
						}
						if y == 340 && test != "spark-after" && (x == 835 || test == "two-columns") ||
							y == 341 && x == 835 && test == "two-rows" ||
							y == 752 && x == 834 && (test == "spark-after" || test == "both-ends") {
							return 0x534b38
						}
						return 0x222222
					}
				}
				if test == "bevel" && y == 322 && x == 834 {
					return 0x534b38
				}
				if x == 835 {
					if test == "bevel" && y == 322 {
						return 0
					}
					if test == "no-thumb" || test == "broken-thumb" && y == 325 {
						return 0
					}
					if observed == "TOP" && y < 932 || observed == "MIDDLE" && y >= 290 && y <= 964 || observed != "TOP" && observed != "MIDDLE" && y >= 321 {
						return 0x534b38
					}
					return 0x222222
				}
				if x >= 43 && x <= 100 {
					for i, center := range ys {
						if test == "moved" {
							center++
						}
						if test == "missing" && i == 0 {
							continue
						}
						if y >= center-29 && y <= center+31 {
							if test == "flat" {
								return 0x12125a
							}
							if test == "masked" && x >= 96 {
								return 0
							}
							return gemItem(x, y)
						}
					}
				}
				if n := bands[y/4]; n != 0 {
					if (x-39)%64 == 0 && test != "no-divider" {
						return 0x806050
					}
					if x >= 42 && x < 40+n*64 {
						return 0x050560
					}
				}
				if x%5 == 0 {
					return 0x080808
				}
				return 0x141414
			}}
			viewport := make([]any, len(ys))
			for i, y := range ys {
				viewport[i] = y
			}
			if test == "clipped" {
				viewport[0] = 283
			}
			if test == "pitch" {
				viewport[1] = ys[1] + 2
			}
			input := map[string]any{"layout": "GEMS_VISIBLE", "gemViewport": viewport}
			switch test {
			case "non-gem":
				input["layout"] = "NORMAL"
			case "profiles":
				input["profiles"] = true
			case "reordered":
				f.bad = "box"
			}
			out, err := readSnapshotFrame(t, "stash-grid", f, input)
			switch test {
			case "non-gem", "profiles", "clipped", "pitch":
				if err == nil || f.calls != 0 {
					t.Fatal("invalid mode reached observer")
				}
				return
			case "flat", "missing", "masked", "moved", "reordered":
				if err == nil || f.calls != 1 {
					t.Fatal("accepted incomplete lower geometry")
				}
				return
			}
			switch test {
			case "spark-before", "spark-after", "near-before", "near-after", "inner-top", "inner-bottom":
				observed = "MIDDLE"
			case "inner-broken", "inner-gap", "inner-tip", "inner-mixed", "two-columns", "two-rows", "both-ends", "near-weak", "near-double", "near-both", "near-run":
				observed = "OTHER"
			}
			if err != nil || f.calls != 1 || out["gemScroll"] != observed || len(out["cells"].([]any)) != 84 {
				t.Fatal(err, f.calls, out["gemScroll"])
			}
			thumb := map[string]string{"TOP": "[257 931]", "BOTTOM": "[321 995]", "MIDDLE": "[290 964]", "OTHER": "[]"}
			if test == "spark-before" || test == "spark-after" {
				thumb["MIDDLE"] = "[413 610]"
			}
			if strings.HasPrefix(test, "near-") {
				thumb["MIDDLE"] = "[350 586]"
			}
			if strings.HasPrefix(test, "inner-") {
				thumb["MIDDLE"] = "[347 564]"
			}
			if fmt.Sprint(out["gemThumb"]) != thumb[observed] {
				t.Fatal(out["gemThumb"])
			}
			for i, raw := range out["cells"].([]any) {
				c := raw.(map[string]any)
				y := ys[i/12]
				want := "EMPTY"
				if i%12 < bands[(y-2)/4] {
					want = "OCCUPIED"
				}
				if c["row"] != float64(1+i/12) || c["column"] != float64(i%12+1) || c["y"] != float64(y) || c["x"] != float64(72+64*(i%12)) || c["state"] != want {
					t.Fatalf("wrong slot %d %+v", i, c)
				}
			}
		})
	}
}

func TestPoE2TintedQuadGrid(t *testing.T) {
	for _, test := range []string{"tinted", "missing-row", "alternating"} {
		t.Run(test, func(t *testing.T) {
			b := &stashBroker{layout: "QUAD_TOP", pixel: func(x, y int) int {
				if y == 88 {
					return 0xffdf80
				}
				if x == 863 {
					return 0
				}
				if (x-22)%35 != 0 || test == "missing-row" && y >= 252 && y < 256 {
					return 0x02023e
				}
				// Wide items can hide alternating sets of the vertical dividers.
				if (x-57)%70 == 0 && x < 540 && (test == "alternating" || y < 300) {
					return 0x02023e
				}
				if (x-92)%70 == 0 && x < 440 && y > 300 && test != "alternating" {
					return 0x02023e
				}
				if x > 550 {
					return 0x67311e
				}
				return 0x3c3145
			}}
			slots, err := readStash(t, b)
			if err != nil || len(slots) != 288 || b.calls != 1 {
				t.Fatal(len(slots), err)
			}
		})
	}
}

func TestPoE2StashLayoutAuthority(t *testing.T) {
	for _, test := range []struct {
		name, layout string
		ok           bool
	}{
		{"packed", "QUAD", true}, {"light-cross", "QUAD", true}, {"packed-normal", "NORMAL", true}, {"packed", "NORMAL", false},
		{"ordinary", "NORMAL", true}, {"ordinary", "QUAD", false},
		{"loading", "NORMAL", false}, {"loading", "QUAD", false},
		{"no-rim", "QUAD", true}, {"solid-icon", "QUAD", false},
		{"unselected-icon", "QUAD", false}, {"trimmed-icon", "QUAD", false},
		{"standalone", "NORMAL", true}, {"standalone", "QUAD", false},
	} {
		t.Run(test.name+"/"+test.layout, func(t *testing.T) {
			b := &snapshotFrame{pixel: func(x, y int) int {
				if y >= 76 && y < 112 {
					if y == 93 || y == 94 || y == 105 {
						return 0
					}
					return 0xffdf80
				}
				if x >= 884 && test.name != "standalone" {
					if y == 120 || y == 188 || x == 887 {
						return 0x866942
					}
					if x >= 895 && x < 911 && y >= 135 && y <= 143 {
						if x >= 899 && x <= 904 && y == 139 {
							return 0x221511
						}
						return 0xcd6240
					}
					if x >= 921 && x <= 937 && y >= 131 && y <= 147 {
						if test.name == "packed-normal" {
							return 0x965525
						}
						if test.name == "light-cross" && (x == 929 || y == 139) {
							return 0x998a28
						}
						if test.name == "solid-icon" {
							return 0xbcb531
						}
						if test.name == "unselected-icon" || test.name == "trimmed-icon" && x > 929 && y > 139 {
							return 0
						}
						if test.name != "ordinary" && test.name != "loading" && x != 929 && y != 139 {
							return 0xbcb531
						}
					}
					if test.name == "unselected-icon" && x >= 921 && x <= 937 && x != 929 && y >= 162 && y <= 178 && y != 170 {
						return 0xbcb531
					}
					return 0
				}
				if test.name == "ordinary" || test.name == "standalone" {
					return slotArt(x, false)
				}
				if test.name == "loading" {
					return 0x303030
				}
				return 0x02023e
			}}
			got, err := readSnapshotFrame(t, "snapshot-panel", b, map[string]any{"verifyLayout": test.layout})
			if (err == nil) != test.ok || test.ok && got["layout"] != test.layout {
				t.Fatalf("%s %v %v", test.name, got, err)
			}
			if test.ok && test.name == "packed" && b.calls != 1 {
				t.Fatal("single native frame required")
			}
		})
	}
}

func TestPoE2DenseQuadRightRail(t *testing.T) {
	for _, variant := range []string{"rim", "three-lines", "two-lines", "gap", "recoloured", "no-rail", "fourteen", "packed"} {
		t.Run(variant, func(t *testing.T) {
			b := &stashBroker{layout: "QUAD_BOTTOM", pixel: func(x, y int) int {
				if y == 88 {
					return 0xffdf80
				}
				switch x {
				case 862:
					if variant == "no-rail" || variant == "two-lines" && y%4 < 2 || variant == "three-lines" && y%4 == 0 {
						return 0
					}
					return 0x564a30
				case 863:
					if variant == "gap" {
						return 0x101010
					}
					return 0
				case 864:
					if variant == "recoloured" {
						return 0x808000
					}
					return 0x803b00
				}
				// Row 23 under ten two-cell items, or every row under twelve.
				if (x-57)%70 == 0 && (variant == "packed" || y >= 952 && y < 956 &&
					(x < 650 || variant == "fourteen" && x == 687)) {
					return 0x02023e
				}
				if (x-22)%35 == 0 {
					return 0x564a30
				}
				return 0x02023e
			}}
			slots, err := readStash(t, b)
			{
				if err != nil || len(slots) != 288 || b.calls != 1 {
					t.Fatal(len(slots), b.calls, err)
				}
				for i, slot := range slots {
					if slot.Row != 13+i/24 || slot.Column != 1+i%24 || slot.X != 40+i%24*35 || slot.Y != 606+i/24*35 {
						t.Fatal("shifted grid", i, slot)
					}
				}

			}
		})
	}
}

func TestPoE2SnapshotGroupCounters(t *testing.T) {
	for _, pattern := range []string{"zero", "eight", "suffix", "blank", "pid"} {
		t.Run(pattern, func(t *testing.T) {
			b := &snapshotFrame{bad: pattern, pixel: func(x, y int) int {
				for _, cy := range []int{209, 296} {
					for _, cx := range []int{84, 178, 271, 365, 459, 552, 646, 739} {
						dx, dy := x-cx, y-cy
						if dx < -12 || dx >= 12 || dy < -6 || dy > 6 {
							continue
						}
						if cx == 84 && cy == 209 {
							if pattern == "blank" {
								return 0
							}
							if pattern == "eight" && dy == 0 && dx >= -3 && dx < 3 || pattern == "suffix" && dx == -9 {
								return 0xffffff
							}
						}
						if dx >= -4 && dx < 4 && (dy <= -4 || dy >= 4 || dx <= -3 || dx >= 2) {
							return 0xffffff
						}
					}
				}
				return 0
			}}
			out, err := readSnapshotFrame(t, "stash-special", b, map[string]any{"layout": "WAYSTONES", "section": 1})
			if pattern == "pid" {
				if err == nil {
					t.Fatal("invalid batch PID")
				}
				return
			}
			if err != nil || out["checked"] != 16. {
				t.Fatal(out, err)
			}
			want := 1
			if pattern == "zero" {
				want = 0
			}
			if len(out["candidates"].([]any)) != want {
				t.Fatal(out)
			}
		})
	}
}

func TestPoE2SnapshotTrials(t *testing.T) {
	// Simple strokes exercise the badge geometry independently of slot occupancy.
	one := func(x, y int) bool {
		return x >= -5 && x <= 4 && y >= -8 && y <= 7 &&
			(x >= -1 && x <= 1 || y >= 6 || y >= -7 && y <= -6 && x >= -4 && x <= -1)
	}
	zero := func(x, y int) bool {
		if x < -5 || x > 4 || y < -8 || y > 8 {
			return false
		}
		if y <= -7 || y >= 7 {
			return x >= -3 && x <= 2
		}
		if y <= -5 || y >= 5 {
			return x >= -4 && x <= -2 || x >= 1 && x <= 3
		}
		return x <= -4 || x >= 2
	}
	for _, tc := range []struct {
		fault, counts string
	}{
		{"single", "[1 0]"}, {"offset", "[10 0]"}, {"low-contrast", ""}, {"ten", "[10 0]"}, {"blank", "[<nil> 0]"}, {"clipped", "[<nil> 0]"},
		{"full", "[1 0]"}, {"unknown", "[1 0]"}, {"no-page", ""}, {"two-groups", ""},
		{"shifted", "[1 0]"}, {"short", ""}, {"reordered", ""}, {"pixels", ""}, {"pid", ""},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			f := &snapshotFrame{bad: tc.fault, pixel: func(x, y int) int {
				switch {
				case y < 308:
					dx, dy := x-379, y-294
					mark := one(dx, dy)
					switch tc.fault {
					case "offset":
						mark = one(dx+4, dy) || zero(dx-8, dy)
					case "ten":
						mark = one(dx+6, dy) || zero(dx-6, dy)
					case "blank":
						mark = false
					case "clipped":
						mark = mark || dx == -14 && dy == 1
					}
					if mark || zero(x-462, dy) {
						return 0xffffff
					}
					return 0x37302b
				case y < 348:
					if x < 440 || tc.fault == "two-groups" {
						return 0xf59330
					}
					return 0x998246
				case y < 420:
					if tc.fault == "low-contrast" {
						if x > 610 {
							return 0x759500
						}
						return 0x6a8800
					}
					if x > 610 && tc.fault != "no-page" {
						return 0x82a901
					}
					return 0x506700
				}
				for _, edge := range []int{122, 187, 252, 317, 382, 446, 511, 576, 641, 706, 770} {
					if x == edge && !(tc.fault == "shifted" && edge == 317 && y > 910) {
						return 0x836727
					}
					if x == edge-1 {
						return 0
					}
				}
				if tc.fault == "full" || x > 775 && y >= 910 {
					if tc.fault == "unknown" {
						return 0
					}
					return 0x284ca5
				}
				if x%10 < 2 {
					return 0x080808
				}
				return 0x191919
			}}
			out, err := readSnapshotFrame(t, "stash-special", f, map[string]any{"layout": "FRAGMENTS", "section": 3})
			if tc.counts == "" {
				if err == nil {
					t.Fatal("invalid Trials frame accepted", out)
				}
				return
			}
			if err != nil || f.calls != 1 || f.total != 54272 || fmt.Sprint(out["trialCounts"]) != tc.counts ||
				out["checked"] != 96. || out["trialPage"] != 6. || out["trialGroup"] != 1. {
				t.Fatal(out, err)
			}
			cells := out["candidates"].([]any)
			size, state := 1, "OCCUPIED"
			if tc.fault == "full" {
				size = 96
			}
			if tc.fault == "unknown" {
				state = "UNKNOWN"
			}
			if len(cells) != size {
				t.Fatal(len(cells))
			}
			last := cells[size-1].(map[string]any)
			if last["row"] != 8. || last["column"] != 12. || last["x"] != 803. || last["y"] != 915. || last["state"] != state {
				t.Fatal(last)
			}
		})
	}
}

func TestPoE2SnapshotSpecialSlots(t *testing.T) {
	for _, pattern := range []string{"empty", "stack", "obscured"} {
		t.Run(pattern, func(t *testing.T) {
			b := &snapshotFrame{pixel: func(x, y int) int {
				// The fifth section contains a central single slot and four four-slot rows.
				for _, cx := range []int{310, 400, 445, 490, 580} {
					if x == cx-39 && !(pattern == "obscured" && cx == 310 && y < 400) {
						return 0xeac587
					}
				}
				if pattern == "obscured" && y < 400 && x >= 281 && x < 305 {
					return 0
				}
				if pattern == "stack" && y < 400 && x >= 282 && x < 301 {
					if x < 288 {
						return 0xffffff
					}
					return 0x0b1066
				}
				return 0x202020 + (x%9)*0x010101
			}}
			for _, patch := range []bool{false, true} {
				q := map[string]any{"layout": "SOCKETABLES", "section": 5}
				if patch {
					q["patch"] = true
				}
				out, err := readSnapshotFrame(t, "stash-special", &snapshotFrame{pixel: b.pixel}, q)
				if err != nil || out["checked"] != 17. {
					t.Fatal(err, out)
				}
				hits := out["candidates"].([]any)
				if pattern == "empty" && len(hits) != 0 || pattern != "empty" && (len(hits) != 1 || hits[0].(map[string]any)["state"] != map[string]string{"stack": "OCCUPIED", "obscured": "UNKNOWN"}[pattern]) {
					t.Fatal(out)
				}
			}
		})
	}
}

func TestPoE2SnapshotSlotBindings(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	move, err := pointeraction.Load(filepath.Join(root, "stash-move"))
	if err != nil {
		t.Fatal(err)
	}
	cp, err := inputaction.Load(filepath.Join(root, "stash-copy"))
	if err != nil {
		t.Fatal(err)
	}
	check := func(x, y int) {
		t.Helper()
		in := map[string]any{"expectedProcessId": 7, "x": x, "y": y}
		if err := move.ValidateInput(in); err != nil {
			t.Fatalf("unreachable slot (%d,%d): %v", x, y, err)
		}
		in["modifier"] = "CTRL"
		if err := cp.ValidateInput(in); err != nil {
			t.Fatalf("uncopyable slot (%d,%d): %v", x, y, err)
		}
	}
	for _, rows := range []int{0, 4, 7} {
		b := &stashBroker{layout: "GEMS_VISIBLE", pixel: func(x, y int) int {
			if y == 88 {
				return 0xffdf80
			}
			if y >= 212 && y < 216 {
				return gemIcon(x)
			}
			if y >= 320+107*rows-3 {
				return 0x515151
			}
			if x%5 == 0 {
				return 0x080808
			}
			return 0x141414
		}}
		slots, err := readStash(t, b)
		if rows == 0 {
			if err == nil {
				t.Fatal("accepted absent first gem row")
			}
			continue
		}
		if err != nil || len(slots) != rows*12 {
			t.Fatalf("expected %d gem rows, got %d cells: %v", rows, len(slots), err)
		}
		for i, s := range slots {
			if s.State != "EMPTY" || s.Row != 1+i/12 || s.Column != 1+i%12 {
				t.Fatalf("unexpected gem position %+v", s)
			}
			check(s.X, s.Y)
		}
	}
	for layout, counts := range map[string][]int{"FRAGMENTS": {20}, "SOCKETABLES": {67, 61, 48, 31, 17}} {
		for i, n := range counts {
			// Occluding the entire row must expose every unresolved slot.
			f := &snapshotFrame{pixel: func(int, int) int { return 0x303030 }}
			out, err := readSnapshotFrame(t, "stash-special", f, map[string]any{"layout": layout, "section": i + 1})
			if err != nil || out["checked"] != float64(n) || len(out["candidates"].([]any)) != n {
				t.Fatalf("%s section %d: %v %v", layout, i+1, out, err)
			}
			for _, entry := range out["candidates"].([]any) {
				s := entry.(map[string]any)
				if s["state"] != "UNKNOWN" {
					t.Fatal("occluded position treated as known")
				}
				check(int(s["x"].(float64)), int(s["y"].(float64)))
			}
		}
	}
}

func TestPoE2CleanupRejectsInteriorHover(t *testing.T) {
	for _, layout := range []string{"NORMAL", "QUAD"} {
		pitch := 70
		if layout == "QUAD" {
			pitch = 35
		}
		for _, neighbor := range []string{"none", "left", "above", "both", "bad-region"} {
			t.Run(layout+"/"+neighbor, func(t *testing.T) {
				f := &snapshotFrame{pixel: func(x, y int) int {
					col, row := (x-22)/pitch, (y-168)/pitch
					if col >= 3 && col < 5 && row >= 5 && row < 9 || (neighbor == "left" || neighbor == "both") && col == 2 && row == 5 || (neighbor == "above" || neighbor == "both") && col == 3 && row == 4 {
						return 0x094209
					}
					return 0x101020
				}}
				if neighbor == "bad-region" {
					f.bad = "reordered"
				}
				got, err := readSnapshotFrame(t, "stash-footprint", f, map[string]any{"row": 6, "column": 4, "layout": layout, "checkOrigin": true})
				if f.calls != 1 {
					t.Fatal("expected a single native frame")
				}
				if neighbor == "bad-region" {
					if err == nil {
						t.Fatal("accepted reordered batch")
					}
					return
				}
				w, h := 0., 0.
				if neighbor == "none" {
					w, h = 2, 4
				} else if got["issue"] != map[string]string{"left": "LEFT_GUARD", "above": "ABOVE_GUARD", "both": "BOTH_GUARDS"}[neighbor] {
					t.Fatal(got)
				}
				if err != nil || got["width"] != w || got["height"] != h {
					t.Fatal(got, err)
				}
			})
		}
	}
}

func TestPoE2GemTabDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name             string
		selector, bottom int
		want             string
	}{
		{"top", 8, 18, "TOP_RAIL expected=8/18 selected=0 count=0 row=0"},
		{"side", 8, 18, "SIDE_RAIL expected=8/18 selected=8 count=18 row=2"},
		{"strict", 8, 0, "SIDE_RAIL expected=8/18 selected=8 count=0 row=2"},
		{"probe", 8, 0, ""},
		{"obscured-wrong", 7, 0, "SIDE_RAIL expected=8/18 selected=7 count=0 row=2"},
		{"duplicate", 8, 0, "DUPLICATE_SELECTOR expected=8/18 selected=8 count=0 row=9"},
		{"missing", 0, 18, "NO_SELECTOR expected=8/18 selected=0 count=18"},
		{"wrong", 9, 18, "WRONG_SELECTOR expected=8/18 selected=9 count=18"},
		{"short", 8, 17, "TAB_COUNT expected=8/18 selected=8 count=17"},
		{"long", 8, 19, "BOTTOM_RAIL expected=8/18 selected=8 count=0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := map[string]any{"expectedTab": map[string]any{"index": 8, "count": 18}, "verifyLayout": "GEMS_VISIBLE", "gemViewport": true}
			if tc.name != "strict" {
				in["probeSideRail"] = true
			}
			center := func(i int) int { return 139 + (i-1)*63/2 }
			gap := tc.name == "side" || tc.bottom == 0
			selectors := []int{tc.selector}
			if tc.name == "duplicate" {
				selectors = append(selectors, 9)
			}
			f := &snapshotFrame{pixel: func(x, y int) int {
				if y >= 76 && y < 108 && y != 93 && y != 94 && y != 105 {
					return 0xffdf80
				}
				if x < 884 {
					return 0
				}
				if y == 120 && tc.name != "top" || tc.bottom > 0 && y == center(tc.bottom)+19 || x == 887 && (!gap || y < center(2)) {
					return 0x866942
				}
				if x >= 895 && x < 911 {
					for _, i := range selectors {
						if i > 0 && y >= center(i)-4 && y <= center(i)+4 && y != center(i) {
							return 0xcd6240
						}
					}
				}
				return 0
			}}
			v, err := readSnapshotFrame(t, "snapshot-panel", f, in)
			if f.calls != 1 {
				t.Fatal(f.calls, err)
			}
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), "SNAPSHOT_TAB_CHANGED") || !strings.Contains(err.Error(), "reason="+tc.want) {
					t.Fatal(err)
				}
				return
			}
			if err != nil || v["panel"] != "UNKNOWN" || v["obstructedRow"] != 2. || v["gemRows"] != nil || v["selected"] != 0. || v["tabCount"] != 0. {
				t.Fatal(v, err)
			}
			delete(in, "gemViewport")
			f.calls, f.total = 0, 0
			if _, err := readSnapshotFrame(t, "snapshot-panel", f, in); err == nil || f.calls != 0 {
				t.Fatal("unbound probe", err)
			}
		})
	}
}

func TestPoE2ArmourMiddleGap(t *testing.T) {
	for _, mode := range []string{"gap", "strict", "corner", "double", "above", "left", "below", "unguarded"} {
		t.Run(mode, func(t *testing.T) {
			counts := []int{324, 406, 48, 114, 197, 656}
			if mode == "corner" {
				counts[0], counts[2] = 48, 114
			}
			if mode == "double" {
				counts[3] = 48
			}
			b := &snapshotFrame{pixel: func(x, y int) int {
				x -= 22 + 6*70
				y -= 168 + 4*70
				if x < 0 || y < 0 || y >= 210 || x >= 140 {
					if mode == "above" && y < 0 || mode == "left" && x < 0 || mode == "below" && y >= 210 {
						return 0x094209
					}
					return 0
				}
				if ((y%70)/2-1)*33+(x%70)/2-1 < counts[y/70*2+x/70] {
					return 0x094209
				}
				return 0
			}}
			in := map[string]any{"layout": "NORMAL", "row": 5, "column": 7, "checkOrigin": true, "probeMiddle": true}
			if mode == "strict" {
				delete(in, "probeMiddle")
			}
			if mode == "unguarded" {
				delete(in, "checkOrigin")
			}
			v, err := readSnapshotFrame(t, "stash-footprint", b, in)
			if mode == "unguarded" {
				if err == nil || b.calls != 0 {
					t.Fatal("unguarded probe")
				}
				return
			}
			if err != nil || v["width"] != 0. || v["height"] != 0. || (v["middleGap"] == 1.) != (mode == "gap") {
				t.Fatal(v, err)
			}
		})
	}
}

func TestPoE2GuardedSingleHighlight(t *testing.T) {
	for _, mode := range []string{"above", "left", "both", "wide", "dark", "quad"} {
		t.Run(mode, func(t *testing.T) {
			pitch, layout := 70, "NORMAL"
			if mode == "quad" {
				pitch, layout = 35, "QUAD"
			}
			f := &snapshotFrame{pixel: func(x, y int) int {
				r, c := (y-168)/pitch+1, (x-22)/pitch+1
				target := r == 8 && c == 3 && mode != "dark"
				above := r == 7 && c == 3 && mode != "left"
				left := r == 8 && c == 2 && (mode == "left" || mode == "both")
				if target || above || left || mode == "wide" && r == 8 && c == 4 {
					return 0x094209
				}
				return 0
			}}
			got, err := readSnapshotFrame(t, "stash-footprint", f, map[string]any{"layout": layout, "row": 8, "column": 3, "checkOrigin": true})
			if err != nil || got["width"] != 0. || got["height"] != 0. || (got["singletonHighlight"] == true) != (mode == "above" || mode == "left") {
				t.Fatal(got, err)
			}
		})
	}
}

func TestStashCompactEquivalence(t *testing.T) {
	for _, layout := range []string{"NORMAL", "QUAD_TOP", "QUAD_BOTTOM"} {
		for _, kind := range []string{"empty", "occupied", "unknown", "mixed"} {
			pixel := func(x, y int) int {
				switch {
				case y < 100:
					return 0xffdf80
				case x == 862:
					return 0x806050
				case x == 863:
					return 0
				}
				state := kind
				if kind == "mixed" {
					state = []string{"empty", "occupied", "unknown"}[(x/70+y/70)%3]
				}
				switch state {
				case "empty":
					if x%5 == 0 {
						return 0
					}
					return 0x141414
				case "occupied":
					return 0xffbaff
				}
				return 0
			}
			f := &snapshotFrame{pixel: pixel}
			raw, err := readSnapshotFrame(t, "stash-grid", f, map[string]any{"layout": layout})
			if err != nil {
				t.Fatal(err)
			}
			g := &snapshotFrame{pixel: pixel}
			compact, err := readSnapshotFrame(t, "stash-grid", g, map[string]any{"layout": layout, "compact": true})
			if err != nil || f.total != g.total || g.calls != 1 || compact["layout"] != layout {
				t.Fatal(layout, err, g.calls, g.total)
			}
			xs, ys, states := compact["xs"].([]any), compact["ys"].([]any), compact["states"].(string)
			cells := raw["cells"].([]any)
			start := 1
			if layout == "QUAD_BOTTOM" {
				start = 13
			}
			if len(cells) != len(states) || len(xs)*len(ys) != len(cells) {
				t.Fatal("count")
			}
			for i, c := range cells {
				cell := c.(map[string]any)
				if cell["row"] != float64(start+i/len(xs)) || cell["column"] != float64(1+i%len(xs)) || cell["x"] != xs[i%len(xs)] || cell["y"] != ys[i/len(xs)] || cell["state"].(string)[0] != states[i] {
					t.Fatal(layout, kind, i, cell)
				}
			}
			a, _ := json.Marshal(raw)
			b, _ := json.Marshal(compact)
			if len(b)*10 >= len(a) {
				t.Fatal(len(a), len(b))
			}
			if kind == "mixed" {
				t.Log(layout, len(a), len(b))
			}
		}
	}
	for _, in := range []map[string]any{{"layout": "CURRENCY", "compact": true}, {"layout": "NORMAL", "compact": true, "profiles": true}} {
		f := &snapshotFrame{}
		if _, err := readSnapshotFrame(t, "stash-grid", f, in); err == nil || f.calls != 0 {
			t.Fatal(in, err)
		}
	}
}

func TestPoE2EndgameGrid(t *testing.T) {
	for _, fault := range []string{"valid", "missing-group", "missing-page", "divider", "bright-idle", "pid"} {
		t.Run(fault, func(t *testing.T) {
			f := &snapshotFrame{bad: fault, pixel: func(x, y int) int {
				switch {
				case y == 209 && x >= 112 && x <= 122 && fault != "missing-group":
					return 0xb00000
				case y == 440:
					if x >= 231 && x <= 261 && fault != "missing-page" {
						return 0x70a000
					}
					if fault == "bright-idle" {
						return 0x628400
					}
					return 0x507000
				case y >= 488:
					if fault != "divider" {
						switch x {
						case 121, 185, 250, 315, 380, 445, 509, 574, 639, 704, 769:
							return 0x660000
						}
					}
					if x < 114 && y < 492 {
						return 0x4444aa
					}
					if y%4 != 0 {
						return 0x151515
					}
				}
				return 0
			}}
			out, err := readSnapshotFrame(t, "stash-special", f, map[string]any{"layout": "WAYSTONES", "section": 1, "grid": true})
			if fault != "valid" && fault != "divider" && fault != "bright-idle" {
				if err == nil {
					t.Fatal(out)
				}
				return
			}
			if err != nil || out["group"] != 1. || out["page"] != 1. || len(out["candidates"].([]any)) != 1 {
				t.Fatal(out, err)
			}
		})
	}
}

func TestBackpackOccludedFootprint(t *testing.T) {
	for _, tc := range []struct {
		mode                                  string
		width, height, row, col, wantW, wantH int
	}{
		{"shield", 2, 3, 1, 1, 2, 3}, {"staff", 1, 4, 1, 1, 1, 4}, {"behind", 2, 3, 3, 1, 0, 0}, {"below-hole", 2, 3, 3, 1, 0, 0},
		{"hole", 2, 3, 1, 1, 0, 0}, {"one-side", 2, 3, 1, 1, 0, 0}, {"red", 2, 3, 1, 1, 0, 0}, {"noise", 2, 3, 1, 1, 0, 0},
		{"weak-top", 2, 3, 1, 1, 0, 0}, {"weak-bottom", 2, 3, 1, 1, 0, 0}, {"inside", 2, 3, 2, 2, 0, 0},
		{"last", 2, 3, 3, 11, 2, 3}, {"unguarded", 2, 3, 1, 1, 0, 0},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			f := &snapshotFrame{pixel: func(x, y int) int {
				x -= 1696
				y -= 788
				if tc.mode == "last" {
					x -= 700
					y -= 140
				}
				if x < 0 || y < 0 || x >= 70*tc.width || y >= 70*tc.height || tc.mode == "red" {
					return 0x570303
				}
				r := y / 70
				if (r == 0 && tc.mode != "weak-top") || (r == tc.height-1 && tc.mode != "weak-bottom") {
					return 0x064806
				}
				// Icon obscures both central cells. Each visible strip has 100
				// green pixels but only 30 hits on the regular stride-two grid.
				if tc.mode == "hole" || tc.mode == "below-hole" || tc.mode == "one-side" && x >= 70 {
					return 0x101010
				}
				if tc.mode == "noise" && y%2 != 0 {
					return 0x101010
				}
				if (x >= 2 && x < 7 || x >= 70*tc.width-7 && x < 70*tc.width-2) && y%70 >= 4 && y%70 < 24 {
					return 0x064806
				}
				return 0x101010
			}}
			args := map[string]any{"row": tc.row, "column": tc.col, "layout": "BACKPACK", "checkOrigin": true}
			if tc.mode == "unguarded" {
				delete(args, "checkOrigin")
			}
			got, err := readSnapshotFrame(t, "stash-footprint", f, args)
			if err != nil || got["width"] != float64(tc.wantW) || got["height"] != float64(tc.wantH) {
				t.Fatal(got, err)
			}
			if (tc.mode == "behind" || tc.mode == "below-hole") && got["issue"] != "ABOVE_GUARD" {
				t.Fatal(got)
			}
		})
	}
}

// A narrow leading stroke shifts the estimated origin right by one pixel.
// Construct generic strokes from block densities without game screenshots.
func TestWaystoneCounterAlignment(t *testing.T) {
	for _, tc := range []struct {
		name, right string
		want        any
	}{
		{"eighteen", "144322041423233341042323", 18.0},
		{"twenty", "144322044204420422041433", 20.0},
		{"damaged", "444444444444444444444444", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			left := "034000400040004000402444"
			if tc.name == "twenty" {
				left = "244210140014003103303444"
			}
			b := &snapshotFrame{pixel: func(x, y int) int {
				for _, cy := range []int{209, 296} {
					for _, cx := range []int{84, 178, 271, 365, 459, 552, 646, 739} {
						dx, dy := x-cx+9, y-cy+6
						if dx < 0 || dx >= 18 || dy < 0 || dy >= 12 || dx%9 == 8 {
							continue
						}
						col := dx % 9
						density := int((left + tc.right)[dx/9*24+dy/2*4+col/2] - '0')
						if (dy%2)*2+col%2 < density {
							return 0xffffff
						}
					}
				}
				return 0x362e28
			}}
			out, err := readSnapshotFrame(t, "stash-special", b, map[string]any{"layout": "WAYSTONES", "section": 1})
			if err != nil {
				t.Fatal(err)
			}
			for _, v := range out["counts"].([]any) {
				if v != tc.want {
					t.Fatal(v, tc.want)
				}
			}
		})
	}
}

func TestPoE2VisibleGroupPatch(t *testing.T) {
	for _, fault := range []string{"trial", "tablet", "two", "none", "weak"} {
		t.Run(fault, func(t *testing.T) {
			section, center := 3, 402
			if fault == "tablet" {
				section, center = 2, 776
			}
			f := &snapshotFrame{pixel: func(x, y int) int {
				if fault == "weak" && y < 345 {
					return 0
				}
				if fault == "two" || (fault != "none" && x >= center-20 && x <= center+20) {
					return 0xff8100
				}
				return 0xa99200
			}}
			out, err := readSnapshotFrame(t, "stash-special", f, map[string]any{"layout": "FRAGMENTS", "section": section, "patch": true})
			if fault == "trial" || fault == "tablet" {
				if err != nil || out["measurement"] != "GROUP_PATCH" || fmt.Sprint(out["group"]) != map[string]string{"trial": "1", "tablet": "9"}[fault] {
					t.Fatal(err, out)
				}
			} else if err == nil || !strings.Contains(err.Error(), "SPECIAL_PATCH") {
				t.Fatal(err, out)
			}
		})
	}
}

func TestVisibleHUDEntry(t *testing.T) {
	for _, cover := range []bool{false, true} {
		frame := &snapshotFrame{pixel: func(x, y int) int {
			if y >= 1300 {
				return 0x990000
			}
			if cover && y >= 76 && y < 82 && x < 402 {
				return 0xffb200
			}
			return 0
		}}
		out, err := readSnapshotFrame(t, "snapshot-panel", frame, map[string]any{"entryPatch": true})
		if err != nil || (out["panel"] == "HUD") == cover {
			t.Fatal(out, err)
		}
	}
}
