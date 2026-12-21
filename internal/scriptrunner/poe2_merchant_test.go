package scriptrunner

import (
	"fmt"
	"strings"
	"testing"
)

func TestMerchantState(t *testing.T) {
	for _, tc := range []struct{ name, want string }{{"selected", "FOCUSED"}, {"caret", "FOCUSED"}, {"one", "ONE"}, {"two", "TWO"}, {"three", "THREE"}, {"disabled", "UNKNOWN"}, {"extra", "UNKNOWN"}, {"blank", "UNKNOWN"}, {"pixels", ""}, {"exe", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			f := &snapshotFrame{bad: tc.name, pixel: func(x, y int) int {
				if x >= 1408 && tc.name != "disabled" {
					return 0xece379
				}
				i, j := x-980, y-856
				switch tc.name {
				case "selected":
					if i >= 5 && i <= 17 {
						return 0xdf9040
					}
				case "caret":
					if i == 5 {
						return 0xffffff
					}
				case "one", "disabled", "extra":
					if tc.name == "extra" && i == 24 || j >= 7 && j <= 21 && i >= 10 && i <= 12 || j >= 22 && j <= 23 && i >= 7 && i <= 16 || j == 8 && i >= 7 && i <= 10 {
						return 0xffffff
					}
				case "three":
					glyph := []string{"    ##", " ########", "##########", "###    ###", "       ###", "       ###", "       ###", "      ####", "   ######", "   ######", "    ######", "       ###", "        ###", "        ###", "#       ###", "##     ####", "##########", " ########", "   ####"}
					if j >= 6 && j <= 24 && i >= 6 && i-6 < len(glyph[j-6]) && glyph[j-6][i-6] == '#' {
						return 0xffffff
					}
				case "two":
					if j >= 6 && j <= 9 && i >= 7 && i <= 14 || j >= 10 && j <= 16 && i >= 13 && i <= 15 || j >= 17 && j <= 21 && i >= 27-j && i <= 29-j || j >= 22 && j <= 23 && i >= 6 && i <= 16 {
						return 0xffffff
					}
				}
				return 0
			}}
			out, err := readSnapshotFrame(t, "merchant-state", f, map[string]any{"mode": "FIELD", "row": 1, "column": 1, "height": 2})
			if tc.want == "" && err != nil {
				return
			}
			if err != nil || out["state"] != tc.want {
				t.Fatal(out, err)
			}
		})
	}
}

func TestMerchantShop(t *testing.T) {
	for _, tc := range []struct{ fault, want string }{{"", "EMPTY"}, {"filled", "OCCUPIED"}, {"socket", "OCCUPIED"}, {"quadrant", "OCCUPIED"}, {"origin-icon", "UNKNOWN"}, {"two-icons", "UNKNOWN"}, {"missing-quadrant", "UNKNOWN"}, {"redSocket", "OCCUPIED"}, {"neutralSocket", "UNKNOWN"}, {"gap", "UNKNOWN"}, {"dim", "UNKNOWN"}, {"partial", "UNKNOWN"}, {"wrongTab", "UNKNOWN"}, {"wrongTitle", "UNKNOWN"}, {"wrongCaption", "UNKNOWN"}, {"unselected", "UNKNOWN"}, {"black", "UNKNOWN"}} {
		t.Run(tc.fault, func(t *testing.T) {
			f := &snapshotFrame{pixel: func(x, y int) int {
				switch {
				case y < 108:
					if tc.fault != "wrongTitle" && x < 478 && (y-80)*10+(x-408)%10 < []int{21, 64, 62, 22, 44, 42, 2}[(x-408)/10] {
						return 0
					}
					return 0xffe8af
				case x >= 396 && y < 170:
					if tc.fault != "wrongCaption" && (y-140)*8+(x-396)%8 < []int{29, 55, 68, 35, 72, 80, 3, 0, 8, 28, 50, 39, 28, 42, 69, 25, 78, 70, 42, 67, 57, 29, 9}[(x-396)/8] {
						return 0
					}
					return 0xffe8af
				case y < 170:
					if tc.fault == "unselected" {
						return 0
					}
					return 0xdd8844
				case y < 210:
					if tc.fault != "wrongTab" && (x >= 439 && x <= 440 && y >= 189 && y <= 198 || x >= 442 && x <= 445 && (y == 186 || y == 193 || y == 202) || x >= 446 && x <= 447 && y >= 195 && y <= 199) {
						return 0xffffff
					}
					return 0xff8800
				case tc.fault == "quadrant" || tc.fault == "origin-icon" || tc.fault == "two-icons" || tc.fault == "missing-quadrant":
					if y > 290 && x < 375 && tc.fault == "missing-quadrant" {
						return 0
					}
					if (tc.fault == "origin-icon" && y < 290 && x < 375) || (tc.fault != "origin-icon" && y > 290 && (x < 375 || tc.fault == "two-icons")) {
						if x%10 >= 4 {
							return 0x888888
						}
					}
					return 0x080858
				case tc.fault == "black":
					return 0
				case tc.fault == "socket" || tc.fault == "redSocket" || tc.fault == "neutralSocket" || tc.fault == "gap" || tc.fault == "dim":
					bg := 0x080858
					if tc.fault == "redSocket" {
						bg = 0x580808
					}
					if y < 290 || y > 350 {
						return bg
					}
					if x > 375 && tc.fault == "gap" {
						return 0
					}
					if x%10 < 4 {
						if tc.fault == "neutralSocket" {
							return 0x585808
						}
						return bg
					}
					if tc.fault == "dim" {
						return 0x181818
					}
					return 0x888888
				case tc.fault == "filled" || tc.fault == "partial" && x < 375:
					return 0x080858
				case x%20 < 2:
					return 0
				case x%20 < 16:
					return 0x161616
				default:
					return 0x0c0c0c
				}
			}}
			page, e := readSnapshotFrame(t, "merchant-state", &snapshotFrame{pixel: f.pixel}, map[string]any{"mode": "PAGE"})
			expected := "SHOP"
			switch tc.fault {
			case "wrongTab", "wrongTitle", "wrongCaption", "unselected":
				expected = "UNKNOWN"
			}
			if e != nil || page["state"] != expected || page["cells"] != nil {
				t.Fatal(page, e)
			}
			height := 3
			switch tc.fault {
			case "quadrant", "origin-icon", "two-icons", "missing-quadrant":
				height = 2
			}
			out, err := readSnapshotFrame(t, "merchant-state", f, map[string]any{"mode": "SHOP", "row": 1, "column": 5, "height": height})
			if err != nil || out["state"] != tc.want {
				t.Fatal(out, err)
			}
		})
	}
}

func TestMerchantEditorTarget(t *testing.T) {
	for _, fault := range []string{"", "shifted", "tab", "uniform", "sockets", "centre-socket", "socket-mismatch", "blink", "visible", "no-button", "selected4", "number", "gap", "extra-ink"} {
		t.Run(fault, func(t *testing.T) {
			f := &snapshotFrame{pixel: func(x, y int) int {
				switch {
				case y < 210:
					if fault == "tab" {
						return 0
					}
					if x >= 439 && x <= 440 && y >= 189 && y <= 198 || x >= 442 && x <= 445 && (y == 186 || y == 193 || y == 202) || x >= 446 && x <= 447 && y >= 195 && y <= 199 {
						return 0xb7aaaa
					}
					return 0x934401
				case x >= 1408 && (fault == "blink" || fault == "visible"):
					return 0xcccccc
				case x >= 1408 && (fault == "number" || fault == "gap" || fault == "extra-ink"):
					return 0xece379
				case x >= 980 && x < 1040:
					if fault == "selected4" && x >= 985 && x < 1037 {
						return 0xdf9040
					}
					if fault == "number" || fault == "gap" || fault == "extra-ink" {
						if fault == "gap" && x >= 998 && x < 1011 {
							return 0
						}
						if fault == "extra-ink" && x == 1039 || x >= 985 && x < 1037 && (x-985)%13 < 4 && y >= 862 && y <= 879 {
							return 0xffffff
						}
						return 0
					}
					if fault == "blink" || fault == "no-button" {
						return 0
					}
					if fault == "visible" {
						if x == 985 {
							return 0xffffff
						}
						return 0
					}
					if x >= 985 && x <= 997 {
						return 0xdf9040
					}
					return 0
				case (fault == "centre-socket" || fault == "socket-mismatch") && x < 900:
					d := (x-373)*(x-373) + (y-495)*(y-495)
					if d < 24*24 {
						return 0x0b0b0b
					}
					if d <= 30*30 {
						return 0x777777
					}
					if (x < 373) == (fault == "centre-socket") {
						return 0xcccccc
					}
					return 0x101010
				case fault == "uniform":
					return 0x202020
				case fault == "sockets" && x < 900 && y > 706 && y < 774:
					// Two socket rims cover the middle of the held gear.
					if x > 373 {
						return 0xffffff
					}
					return 0
				case x < 900:
					if fault == "shifted" {
						return 0
					}
					if x < 373 {
						return 0xcccccc
					}
				case x >= 1224 && x < 1280:
					return 0x999999
				}
				return 0x101010
			}}
			row, height := 4, 2
			if fault == "sockets" {
				row, height = 7, 3
			}
			mode := "EDITOR"
			if fault == "number" || fault == "gap" || fault == "extra-ink" {
				mode = "NUMBER"
			}
			out, err := readSnapshotFrame(t, "merchant-state", f, map[string]any{"mode": mode, "row": row, "column": 5, "height": height})
			want := "UNKNOWN"
			if fault == "number" {
				want = "LEN4"
			}
			if fault == "" || fault == "sockets" || fault == "centre-socket" || fault == "selected4" {
				want = "FOCUSED"
			}
			if fault == "blink" {
				want = "BLANK"
			}
			if fault == "visible" {
				want = "CARET"
			}
			if fault == "" || fault == "tab" || fault == "number" || fault == "extra-ink" {
				quick, e := readSnapshotFrame(t, "merchant-state", &snapshotFrame{pixel: f.pixel}, map[string]any{"mode": "QUICK_" + mode, "height": height})
				if e != nil || quick["state"] != want {
					t.Fatal("quick", quick, e)
				}
			}
			if err != nil || out["state"] != want {
				t.Fatal(out, err)
			}
		})
	}
}

func TestMerchantTooltipAmount(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"one", "ONE"}, {"two", "TWO"}, {"three", "THREE"}, {"lock", "ONE"}, {"missing-x", "UNKNOWN"}, {"extra", "UNKNOWN"}, {"wrong-currency", "UNKNOWN"}, {"missing-heading", "UNKNOWN"}, {"partial", "UNKNOWN"}, {"wrong-pid", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Synthetic ink bands exercise the registration, without game images.
			heading := []int{12, 32, 33, 25, 66, 75, 33, 34, 52, 29, 41, 50, 38, 43, 42, 50, 46, 35, 38, 24, 35, 41, 23}
			currency := []int{6, 10, 51, 64, 26, 7, 19, 29, 28, 22, 39, 35, 40, 28, 32, 44, 24, 18, 25, 42, 33, 24, 13}
			digit := []string{
				"     #", "  #####", " ######", " ######", "    ###", "    ###", "    ###", "    ###", "    ###", "    ###", "    ###", "    ###", "    ###", "    ###", "    ###", "    ###", "    ###", "##########", "##########",
			}
			width := 12
			if tc.name == "two" {
				width = 13
				digit = []string{"   #####", " ########", "#### #####", "##      ###", "        ###", "        ###", "        ###", "        ###", "        ##", "       ###", "       ###", "      ###", "     ###", "    ###", "   ###", "  ####", " ####", "############", "############"}
			}
			if tc.name == "three" {
				width = 13
				digit = []string{"   #####", " #########", "##### ####", " ##     ###", "        ###", "        ###", "        ###", "       ###", "    #####", "   #####", "    ######", "        ###", "         ##", "         ###", "         ###", "         ###", "###     ###", "##########", "  #######"}
			}
			cross := []string{" ##      ###", " ###     ##", "  ###   ###", "  ###  ###", "   ### ##", "    #####", "    ####"}
			f := &snapshotFrame{pixel: func(x, y int) int {
				x -= 745
				y -= 395
				if y >= -11 && y <= 11 && x >= -48 && x < heading[y+11]-48 && tc.name != "missing-heading" {
					return 0xcccccc
				}
				if y >= 34 && y <= 56 && x >= 0 && x < currency[y-34] && tc.name != "wrong-currency" {
					return 0xeeddaa
				}
				if tc.name == "lock" && y >= 64 {
					return 0xcccccc
				}
				if tc.name == "extra" && x == -82 && y > 37 && y < 54 {
					return 0xffddaa
				}
				if tc.name == "partial" && y >= 43 && y <= 50 {
					return 0
				}
				x += 71
				if y >= 36 && y <= 54 && x >= 0 && x < len(digit[y-36]) && digit[y-36][x] == '#' {
					return 0xeeddaa
				}
				x -= width
				if tc.name != "missing-x" && y >= 41 && y <= 54 {
					row := y - 41
					if row >= 7 {
						row = 13 - row
					}
					if x >= 0 && x < len(cross[row]) && cross[row][x] == '#' {
						return 0xeeddaa
					}
				}
				return 0
			}}
			pid := 7
			if tc.name == "wrong-pid" {
				pid = 8
			}
			out, err := readSnapshotFrame(t, "merchant-amount", f, map[string]any{"expectedProcessId": pid, "headingX": 746, "headingY": 393})
			if tc.want == "" && err != nil {
				return
			}
			if err != nil || out["state"] != tc.want {
				t.Fatal(out, err)
			}
		})
	}
}

func TestMerchantEditorBag(t *testing.T) {
	for _, fault := range []string{"empty", "last", "dark", "uniform"} {
		f := &snapshotFrame{pixel: func(x, y int) int {
			if fault == "last" && x > 2490 && y >= 1096 {
				return 0x901000
			}
			if fault == "dark" {
				return 0
			}
			if fault == "uniform" {
				return 0x070707
			}
			if x%16 < 2 {
				return 0
			}
			if x%16 < 10 {
				return 0x0a0a0a
			}
			return 0x060606
		}}
		out, err := readSnapshotFrame(t, "merchant-state", f, map[string]any{"mode": "EDITOR_BAG"})
		if err != nil || (out["state"] == "EMPTY") != (fault == "empty") {
			t.Error(fault, out, err)
		}
	}
}

func TestMerchantSignRejectsUnrelatedPixels(t *testing.T) {
	for _, kind := range []string{"STASH", "ANGE", "DIALOGUE"} {
		for _, fault := range []string{"dark", "bright", "pixels", "exe"} {
			f := &snapshotFrame{bad: fault, pixel: func(x, y int) int {
				if fault == "bright" {
					return 0xffffff
				}
				return 0
			}}
			out, err := readSnapshotFrame(t, "merchant-sign", f, map[string]any{"kind": kind, "band": 2})
			if fault == "pixels" || fault == "exe" {
				if err == nil {
					t.Error(kind, fault, out)
				}
				continue
			}
			if err != nil || out["matched"] != false {
				t.Error(kind, fault, out, err)
			}
		}
	}
}

func TestMerchantScanCoverage(t *testing.T) {
	for _, kind := range []string{"STASH_SCAN", "ANGE_SCAN"} {
		left, top := 688, 148
		edge, boundary, middle, next, last := 948, "1", "56", "6", "13"
		if kind == "ANGE_SCAN" {
			left, top = 1320, 536
		}
		for _, tc := range []struct {
			part, strip, x int
			want           string
		}{
			{0, 0, 12, "0"}, {0, 3, edge, boundary}, {0, 12, 12, middle}, {1, 13, edge, next}, {1, 27, edge, last}, {1, -1, 708, ""},
		} {
			f := &snapshotFrame{pixel: func(x, y int) int {
				if tc.strip >= 0 && x >= left+tc.x && x < left+tc.x+40 && y >= top+4+20*tc.strip && y < top+8+20*tc.strip {
					return 0xffffff
				}
				return 0
			}}
			out, err := readSnapshotFrame(t, "merchant-sign", f, map[string]any{"kind": kind, "band": tc.part})
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			for _, v := range out["bands"].([]any) {
				got += fmt.Sprint(v)
			}
			if got != tc.want || out["matched"] != false {
				t.Fatal(kind, tc, out)
			}
		}
	}
}

// A dense caption stroke alone is never sufficient to select a menu row.
func TestMerchantDialogueIncomplete(t *testing.T) {
	for _, tc := range []struct {
		kind   string
		x, y   int
		reason string
	}{
		{"DIALOGUE_NEAR", 1716, 1082, "NAME"},
		{"DIALOGUE_NEAR", 1696, 1082, "EDGE"},
		{"DIALOGUE_NEAR", 1676, 1099, "NO_MANAGE_ANCHOR"},
		{"DIALOGUE", 1676, 1099, "NAME"},
		{"DIALOGUE", 1784, 1043, "NAME"},
	} {
		f := &snapshotFrame{pixel: func(x, y int) int {
			if y == tc.y && x >= tc.x+8 && x <= tc.x+95 {
				return 0xffffff
			}
			return 0
		}}
		out, err := readSnapshotFrame(t, "merchant-sign", f, map[string]any{"kind": tc.kind, "band": 0})
		if err != nil || out["matched"] != false || out["reason"] != tc.reason {
			t.Fatal(tc, out, err)
		}
	}
}

// Synthesize a non-font pattern satisfying the horizontal and vertical
// projections. No screenshots or glyph assets are needed for this test.
func TestMerchantAngeBand(t *testing.T) {
	rows := []int{6, 16, 38, 33, 31, 17, 15, 23, 25, 18, 30, 29, 15, 17, 15, 25, 27, 15, 18, 21, 26, 25, 10}
	remaining := []int{31, 45, 55, 42, 42, 21, 25, 28, 63, 59, 46, 38}
	ink := merchantInk(rows, remaining, 2, 2)
	for _, tc := range []struct {
		x, y, band int
		want       bool
	}{
		{2140, 1083, 13, true}, {1873, 982, 10, true}, {2292, 1088, 13, true}, {2293, 1088, 13, false}, {1356, 547, 0, true}, {2140, 1067, 12, true}, {2140, 1067, 13, true},
	} {
		f := &snapshotFrame{pixel: func(x, y int) int {
			x, y = x-tc.x+24, y-tc.y+11
			if x >= 0 && x < 48 && y >= 0 && y < 23 && x%4 >= 4-ink[y][x/4] {
				return 0xffffff
			}
			return 0
		}}
		out, err := readSnapshotFrame(t, "merchant-sign", f, map[string]any{"kind": "ANGE", "band": tc.band})
		if err != nil || out["matched"] != tc.want || tc.want && (out["x"] != float64(tc.x) || out["y"] != float64(tc.y)) {
			t.Fatal(tc, out, err)
		}
	}
}

// Synthetic stroke spans in a 13-column field. Each pair is an inclusive
// interval (a=10, b=11); the top row starts at field offset 6.
func TestMerchantSingleDigits(t *testing.T) {
	for _, tc := range []struct{ name, rows string }{
		{"ZERO", "- 48 39 248a 239a 139a 139b 129b 129b 129b 129b 129b 139b 139a 239a 248a 39 48 -"},
		{"FOUR", "- 79 69 59 59 49 49 3579 2479 2479 1379 0b 0b 0b 79 79 79 79 -"},
		{"FIVE", "- 2a 2a 24 24 24 23 28 29 238a 9b 9b 9b 9b 9b 128a 19 28 56"},
		{"SIX", "77 4a 3b 259a 24 13 13 1368 1a 146a 139b 139b 139b 139b 239b 249a 3a 49 67"},
		{"SEVEN", "- 1b 1b 8a 8a 79 79 68 68 67 57 57 57 56 46 46 46 46 -"},
		{"EIGHT", "- 39 2a 248a 238a 239b 238a 246a 39 39 246a 138a 129b 129b 129b 139b 2b 48 57"},
		{"NINE", "56 38 29 138a 138a 129a 129b 129b 139b 146b 2b 469b 9b 9a 8a 228a 19 27 46"},
	} {
		rows := strings.Fields(tc.rows)
		for _, fault := range []string{"", "caret", "partial", "extra", "disabled", "clipped"} {
			t.Run(tc.name+"/"+fault, func(t *testing.T) {
				f := &snapshotFrame{pixel: func(x, y int) int {
					if x >= 1408 && fault != "disabled" {
						return 0xece379
					}
					x, y = x-985, y-862
					if x == 13 && (fault == "caret" || fault == "partial" && y == 9) || fault == "extra" && x == 19 && y == 6 {
						return 0xffffff
					}
					if y < 0 || y >= len(rows) || rows[y] == "-" || fault == "clipped" && y >= 15 {
						return 0
					}
					for i := 0; i < len(rows[y]); i += 2 {
						l := strings.IndexByte("0123456789ab", rows[y][i])
						r := strings.IndexByte("0123456789ab", rows[y][i+1])
						if x >= l && x <= r {
							return 0xffffff
						}
					}
					return 0
				}}
				out, err := readSnapshotFrame(t, "merchant-state", f, map[string]any{"mode": "FIELD", "row": 1, "column": 1, "height": 2})
				want := tc.name
				if fault != "" && fault != "caret" {
					want = "UNKNOWN"
				}
				if err != nil || out["state"] != want {
					t.Fatal(out, err)
				}
			})
		}
	}
}

func TestMerchantContext(t *testing.T) {
	for _, tc := range []struct{ rail, panel, mode string }{
		{"none", "HUD", "KEYBOARD"}, {"keyboard", "INVENTORY", "KEYBOARD"}, {"both", "UNKNOWN", "UNKNOWN"}, {"conflict", "UNKNOWN", "UNKNOWN"}, {"pad", "INVENTORY", "CONTROLLER"},
	} {
		f := &snapshotFrame{pixel: func(x, y int) int {
			if y >= 1300 {
				if tc.rail == "pad" && x >= 168 {
					return 0x0000ff
				}
				return 0xff0000
			}
			if (y == 1132 && (tc.rail == "keyboard" || tc.rail == "both")) || (y == 1220 && (tc.rail == "pad" || tc.rail == "both" || tc.rail == "conflict")) {
				return 0x804020
			}
			if y >= 1088 && y < 1112 && x >= 64 && x < 112 && (y-1088)*4+(x-64)%4 < []int{0, 21, 31, 52, 24, 22, 4, 34, 37, 38, 26, 27}[(x-64)/4] {
				return 0xffffff
			}
			return 0
		}}
		out, err := readSnapshotFrame(t, "merchant-state", f, map[string]any{"mode": "CONTEXT"})
		if err != nil || f.calls != 1 || f.total != 48944 || out["panel"] != tc.panel || out["inputMode"] != tc.mode || out["state"] != "HUD" {
			t.Fatal(tc, out, f.calls, f.total, err)
		}
	}
	for _, bad := range []string{"pid", "exe", "pixels", "short", "box", "reordered"} {
		f := &snapshotFrame{bad: bad, pixel: func(int, int) int { return 0 }}
		if _, err := readSnapshotFrame(t, "merchant-state", f, map[string]any{"mode": "CONTEXT"}); err == nil || f.calls != 1 {
			t.Fatal(bad, err)
		}
	}
}

func merchantInk(rows, remaining []int, anchor, count int) [23][12]int {
	var ink [23][12]int
	for y, n := range rows {
		for k := 0; k < n; k++ {
			best := -1
			for i, v := range remaining {
				if ink[y][i] < 4 && (best < 0 || v > remaining[best]) {
					best = i
				}
			}
			remaining[best]--
			ink[y][best]++
		}
	}
	ink[anchor][0] = count

	return ink
}

func TestMerchantStashBand(t *testing.T) {
	ink := merchantInk([]int{4, 6, 27, 28, 12, 21, 38, 28, 22, 32, 25, 24, 22, 33, 25, 21, 34, 22, 30, 29, 21, 22, 19}, []int{23, 63, 58, 59, 54, 7, 32, 39, 49, 77, 46, 38}, 6, 3)
	for _, tc := range []struct {
		x, y, band int
		fault      string
		want       bool
	}{
		{724, 159, 0, "", true}, {723, 159, 0, "", false}, {1432, 547, 9, "", true}, {1432, 547, 10, "", false},
		{1660, 700, 13, "", true}, {1661, 700, 13, "", false}, {1658, 679, 12, "", true}, {1658, 679, 13, "", true},
		{1432, 547, 9, "prefix", false}, {1432, 547, 9, "duplicate", false},
	} {
		f := &snapshotFrame{pixel: func(x, y int) int {
			x, y = x-tc.x+24, y-tc.y+11
			if tc.fault == "duplicate" && x >= 100 {
				x -= 100
			}
			if tc.fault == "prefix" && x == -5 && y == 3 {
				return 0xffffff
			}
			if x >= 0 && x < 48 && y >= 0 && y < 23 && x%4 >= 4-ink[y][x/4] {
				return 0xffffff
			}
			return 0
		}}
		out, err := readSnapshotFrame(t, "merchant-sign", f, map[string]any{"kind": "STASH", "band": tc.band})
		if tc.fault == "duplicate" {
			if err == nil || !strings.Contains(err.Error(), "AMBIGUOUS") {
				t.Fatal(tc, err)
			}
			continue
		}
		if err != nil || out["matched"] != tc.want || tc.want && (out["x"] != float64(tc.x) || out["y"] != float64(tc.y)) {
			t.Fatal(tc, out, err)
		}
	}
}

func TestMerchantDialogueTriple(t *testing.T) {
	for _, tc := range []struct{ fault, want string }{{"firstRow", "MATCH"}, {"lastRow", "MATCH"}, {"right", "MATCH"}, {"", "MATCH"}, {"name", "NAME"}, {"exchange", "EXCHANGE"}, {"manage", "MANAGE"}, {"swap", "EXCHANGE"}, {"two", "AMBIGUOUS"}} {
		pixels := map[[2]int]int{}
		for _, x := range []int{1676, 1808} {
			if x == 1808 && tc.fault != "two" {
				break
			}
			y := 1001
			if tc.fault == "right" {
				x, y = 1864, 1000
			} else if tc.fault == "firstRow" {
				x, y = 1888, 984-6
			} else if tc.fault == "lastRow" {
				y = 984 + 124 - 1 - 6
			}
			// Distribute synthetic ink across each four-column bin. Keep only
			// one anchor stroke and leave the entire portrait region black.
			for i := 8; i <= 95; i++ {
				pixels[[2]int{x + i, y + 6}] = 0xffffff
			}
			paint := func(l, top int, bins []int) {
				for bin, n := range bins {
					if top == y && bin >= 2 && bin <= 23 {
						n -= 4
					}
					for i := 0; i < n; i++ {
						row := (i + bin*7) % 27
						if row >= 6 {
							row++
						}
						pixels[[2]int{l + 4*bin + i/27, top + row}] = 0xffffff
					}
				}
			}
			if tc.fault != "name" {
				paint(x-292, y-120, []int{2, 29, 38, 43, 35, 30, 21, 5, 22, 22, 51, 30, 28, 25})
			}
			ex, m := y-36, y
			if tc.fault == "swap" {
				ex, m = m, ex
			}
			if tc.fault != "exchange" {
				paint(x, ex, []int{0, 18, 53, 49, 61, 58, 38, 11, 64, 43, 54, 63, 9, 27, 41, 39, 41, 33, 6, 39, 52, 52, 53, 34, 0})
			}
			if tc.fault != "manage" {
				paint(x, m, []int{0, 8, 59, 54, 55, 59, 20, 18, 48, 46, 63, 52, 30, 49, 46, 42, 52, 55, 6, 51, 40, 54, 40, 37, 0})
			}
		}
		f := &snapshotFrame{pixel: func(x, y int) int { return pixels[[2]int{x, y}] }}
		out, err := readSnapshotFrame(t, "merchant-sign", f, map[string]any{"kind": "DIALOGUE", "band": 0})
		if err != nil || out["reason"] != tc.want || out["matched"] != (tc.want == "MATCH") || f.calls != 2 {
			t.Fatal(tc, out, f.calls, err)
		}
	}
}
