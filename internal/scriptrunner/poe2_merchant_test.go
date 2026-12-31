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
					return merchantButtonPixel(x, true)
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

// Synthetic chart with a tab seam, lower rail, two title masses and a
// selected six. No glyphs from the earnings caption are sampled.
func merchantHeaderPixel(x, y int, fault string, shift int) int {
	switch {
	case x >= 828:
		if fault != "cross" && (y-80)*4+(x-828)%4 < []int{0, 26, 20, 24, 0}[(x-828)/4] {
			return 0xffdd99
		}
		return 0x881100
	case y < 108:
		if fault != "wrongTitle" && (y-80)*36+(x-408)%36 < []int{168, 89}[(x-408)/36] {
			return 0
		}
		return 0xffe8af
	case y < 172:
		if x >= 372 && x < 384 {
			if fault == "seam" {
				return 0xffee99
			}
			if fault != "wrongFrame" && y >= 165 && y <= 166 {
				return 0xdd9944
			}
			return 0x302820
		}
		if x >= 388 {
			return 0xd0b978 + shift*256
		}
		if x >= 360 {
			return 0x806440
		}
		if fault == "unselected" {
			return 0
		}
		return 0xdd8844
	default:
		if fault == "dimTab" {
			return 0x884411
		}
		if fault == "brighter" && x == 444 && y == 192 {
			return 0xffd600
		}
		if fault == "bowl" && x == 443 && y == 196 {
			return 0xffffff
		}
		if fault == "wrongTab" {
			return 0xff8800
		}
		if x >= 439 && x <= 440 && y >= 189 && y <= 198 || x >= 442 && x <= 445 && (y == 186 || y == 193 || y == 202) || x >= 446 && x <= 447 && y >= 195 && y <= 199 {
			return 0xffffff
		}
		if shift > 0 {
			if (x == 438 || x == 441) && y >= 189 && y <= 198 || x >= 442 && x <= 445 && (y == 185 || y == 187 || y == 201) {
				return 0xffd600
			}
			if fault == "detached" && x == 449 && y == 203 {
				return 0xffd600
			}
			if fault == "uneven" && x >= 452 {
				return 0xff6f00
			}
		}
		return 0xff7000 + shift*256
	}
}

// The caption occupies the inner 48 pixels. The outer tray supplies
// independent evidence of selection, uniqueness and modal dimming.
func merchantTray(x, y int, dim bool, fault string) (int, bool) {
	upper := y >= 180 && y < 184
	if !upper && !(y >= 208 && y < 212) {
		return 0, false
	}
	if upper && x >= 420 && x < 468 {
		return 0, false
	}
	margin := 32
	if !upper && fault != "flat-foot" {
		margin += 4
	}
	if x >= 444-margin && x < 444+margin || fault == "another" && x >= 550 && x < 620 {
		if dim {
			return 0x934401, true
		}
		return 0xff7000, true
	}
	if upper {
		if dim {
			return 0x181818, true
		}
		return 0x313131, true
	}
	if dim {
		return 0x090909, true
	}
	return 0x171717, true
}

func TestMerchantRenamedPage(t *testing.T) {
	for _, color := range []int{0xad1717, 0x1276ac, 0x538d24} {
		for _, dx := range []int{-1, 0, 1} {
			pixel := func(x, y int) int {
				if y >= 180 && y < 212 {
					if v, ok := merchantTray(x, y, false, ""); ok && v != 0xff7000 {
						return v
					}
					if y >= 187 && y < 202 && (x >= 433 && x < 437 || x >= 447 && x < 451) {
						return 0xffffff
					}
					return color
				}
				if x >= 828 {
					x -= dx
					if x < 828 || x >= 848 {
						return 0
					}
				}
				return merchantHeaderPixel(x, y, "", 0)
			}
			for _, mode := range []string{"QUICK_PAGE", "QUICK_CONTROLS", "PAGE"} {
				out, err := readSnapshotFrame(t, "merchant-state", &snapshotFrame{pixel: pixel}, map[string]any{"mode": mode})
				if err != nil || (out["state"] == "SHOP") != (mode != "PAGE") {
					t.Fatal(color, dx, mode, out, err)
				}
			}
		}
	}
}

func TestMerchantEvidenceLayers(t *testing.T) {
	trim := [][]int{{43, 42, 41, 42, 43, 44, 45, 42}, {38, 40, 39, 39, 39, 40, 41, 41}, {51, 54, 58, 54, 60, 58, 56, 55}, {53, 56, 48, 50, 55, 62, 57, 54}, {63, 57, 56, 57}, {50, 49, 52, 51}, {42, 36, 41, 45}, {60, 51, 46, 41}}
	for _, tc := range []struct {
		fault, reason string
		shift         int
		panel, page   bool
	}{
		{"", "OK", 0, true, true}, {"bright", "OK", 12, true, true}, {"brighter", "OK", 15, true, true},
		{"unselected", "ACTIVE_TAB", 12, false, false}, {"wrongFrame", "FRAME", 12, false, false},
		{"seam", "TAB_LAYOUT", 12, false, false}, {"cross", "CLOSE_BUTTON", 12, false, false}, {"wrongTitle", "TITLE", 12, false, false},
		{"another", "TAB_LAYOUT", 0, true, true}, {"flat-foot", "TAB_LAYOUT", 0, true, true}, {"dimTab", "PAGE_COLOR", 12, true, false}, {"wrongTab", "PAGE_GLYPH", 12, true, false},
		{"bowl", "PAGE_GLYPH", 12, true, false}, {"uneven", "PAGE_GLYPH", 12, true, false}, {"detached", "PAGE_GLYPH", 12, true, false},
		{"cover", "FOOTER", 12, true, true}, {"inventory", "INVENTORY_TITLE", 12, true, true},
	} {
		pixel := func(x, y int) int {
			if v, ok := merchantTray(x, y, tc.fault == "dimTab", tc.fault); ok {
				return v
			}
			switch {
			case x >= 2076 && y < 108:
				if tc.fault != "inventory" && (y-80)*8+(x-2076)%8 < []int{0, 11, 70, 45, 38, 49, 56, 40}[(x-2076)/8] {
					return 0
				}
				return 0xffe8af
			case y == 1132 && x >= 1692:
				return 0x804020
			case x >= 2136 && x < 2200 && y >= 1136 && y < 1200:
				row, col := (y-1136)/8, (x-2136)/8
				if col >= len(trim[row]) || tc.fault == "cover" && col == 1 && row == 3 {
					return 0
				}
				return (trim[row][col] + tc.shift*2/3) * 0x010101
			case x >= 396 && x < 492 && y < 80:
				return 0
			case y >= 180 && y < 208 || y >= 132 && y < 172 || y >= 80 && y < 108 && (x >= 408 && x < 480 || x >= 828):
				return merchantHeaderPixel(x, y, tc.fault, tc.shift)
			}
			return 0
		}
		reason := tc.reason
		if tc.fault == "bowl" || tc.fault == "uneven" || tc.fault == "detached" {
			reason = "OK"
		} // caption need not spell six in QUICK
		header := reason == "OK" || reason == "FOOTER" || reason == "INVENTORY_TITLE"
		for _, mode := range []string{"PAGE", "QUICK_PAGE", "CLOSE", "CONTEXT"} {
			want := reason == "OK"
			if mode == "PAGE" {
				want = tc.page
			}
			if mode == "QUICK_PAGE" {
				want = header
			}
			out, err := readSnapshotFrame(t, "merchant-state", &snapshotFrame{pixel: pixel}, map[string]any{"mode": mode})
			if err != nil || (out["state"] == "SHOP") != want {
				t.Fatal(tc, mode, out, err)
			}
			if mode == "CONTEXT" {
				life := out["life"].(map[string]any)
				if life["shopPanel"] != tc.panel || life["shopHeader"] != header || life["shopReason"] != reason {
					t.Fatal(tc, life)
				}
			}
		}
	}
}

func TestMerchantShop(t *testing.T) {
	for _, tc := range []struct{ fault, want string }{{"", "EMPTY"}, {"filled", "OCCUPIED"}, {"socket", "OCCUPIED"}, {"quadrant", "OCCUPIED"}, {"origin-icon", "UNKNOWN"}, {"two-icons", "UNKNOWN"}, {"missing-quadrant", "UNKNOWN"}, {"redSocket", "OCCUPIED"}, {"neutralSocket", "UNKNOWN"}, {"gap", "UNKNOWN"}, {"dim", "UNKNOWN"}, {"partial", "UNKNOWN"}, {"wrongTab", "UNKNOWN"}, {"wrongTitle", "UNKNOWN"}, {"wrongFrame", "UNKNOWN"}, {"unselected", "UNKNOWN"}, {"black", "UNKNOWN"}} {
		t.Run(tc.fault, func(t *testing.T) {
			f := &snapshotFrame{pixel: func(x, y int) int {
				switch {
				case y < 210:
					return merchantHeaderPixel(x, y, tc.fault, 0)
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
			case "wrongTab", "wrongTitle", "wrongFrame", "unselected":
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
				if x == 978 && y >= 810 {
					return 0xd8c9a5
				}
				if v, ok := merchantTray(x, y, true, ""); ok {
					return v
				}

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
					return merchantButtonPixel(x, false)
				case x >= 1408 && fault != "no-button":
					return merchantButtonPixel(x, true)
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
				quickWant := want
				if fault == "number" {
					quickWant = "UNKNOWN"
				} // four bars have length but no digit identity
				if e != nil || quick["state"] != quickWant {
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
	for _, tc := range []struct {
		kind string
		band int
	}{{"STASH", 2}, {"ANGE", 2}, {"DIALOGUE", 0}, {"DIALOGUE", 1}} {
		kind := tc.kind
		for _, fault := range []string{"dark", "bright", "pixels", "exe"} {
			f := &snapshotFrame{bad: fault, pixel: func(x, y int) int {
				if fault == "bright" {
					return 0xffffff
				}
				return 0
			}}
			out, err := readSnapshotFrame(t, "merchant-sign", f, map[string]any{"kind": kind, "band": tc.band})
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
			{0, 0, 12, "0"}, {1, -4, 12, "14"}, {0, -3, 12, "14"}, {0, -2, 12, "1415"}, {0, -1, 12, "15"}, {0, 3, edge, boundary}, {0, 12, 12, middle}, {1, 13, edge, next}, {1, 27, edge, last}, {1, -5, 708, ""},
		} {
			f := &snapshotFrame{pixel: func(x, y int) int {
				if tc.strip != -5 && x >= left+tc.x && x < left+tc.x+40 && y >= top+4+20*tc.strip && y < top+8+20*tc.strip {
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
			if kind == "ANGE_SCAN" && tc.strip == 0 {
				tc.want = "015"
			}
			if kind == "STASH_SCAN" && tc.strip < 0 {
				tc.want = ""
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
		{1356, 467, 14, true}, {1356, 466, 14, false}, {2107, 502, 14, true}, {2292, 507, 14, true}, {2292, 507, 15, true}, {1356, 547, 15, true}, {2140, 1083, 13, true}, {1873, 982, 10, true}, {2292, 1088, 13, true}, {2293, 1088, 13, false}, {1356, 547, 0, true}, {2140, 1067, 12, true}, {2140, 1067, 13, true},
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

func TestMerchantAngeAnchorVariation(t *testing.T) {
	for _, tc := range []struct {
		x, band, lead int
		fault         string
	}{
		{1460, 1, 1, ""}, {1500, 1, 2, "weak-row"}, {2107, 9, 3, ""}, {1800, 5, 1, "duplicate"},
		{1864, 7, 1, "prefix"}, {1923, 10, 1, "suffix"}, {2011, 12, 1, "broken"},
		{1548, 3, 1, "narrow"}, {1550, 4, 0, "shifted"}, {1355, 0, 1, "clipped"},
	} {
		rows := []int{6, 16, 38, 33, 31, 17, 15, 23, 25, 18, 30, 29, 15, 17, 15, 25, 27, 15, 18, 21, 26, 25, 10}
		ink := merchantInk(rows, []int{31, 45, 55, 42, 42, 21, 25, 28, 63, 59, 46, 38}, 2, 4-tc.lead)
		cy := 536 + 40*tc.band + 19
		f := &snapshotFrame{pixel: func(x, y int) int {
			x, y = x-tc.x+24, y-cy+11
			if tc.fault == "duplicate" && x >= 100 {
				x -= 100
			}
			// Leave the anchor but remove enough ink to fall below 28 on this row.
			if tc.fault == "weak-row" && y == 2 && x >= 20 {
				return 0
			}
			if y == 5 && (tc.fault == "prefix" && x == -8 || tc.fault == "suffix" && x == 51) {
				return 0xffffff
			}
			if x < 0 || x >= 48 || y < 0 || y >= 23 || tc.fault == "broken" && y >= 6 && y <= 11 || tc.fault == "narrow" && x == 47 {
				return 0
			}
			if y == 9 && (x == 0 || x == 47) || x%4 >= 4-ink[y][x/4] {
				return 0xffffff
			}
			return 0
		}}
		out, err := readSnapshotFrame(t, "merchant-sign", f, map[string]any{"kind": "ANGE", "band": tc.band})
		if tc.fault == "duplicate" {
			if err == nil || !strings.Contains(err.Error(), "AMBIGUOUS") {
				t.Fatal(tc, out, err)
			}
			continue
		}
		want := tc.fault == "" || tc.fault == "weak-row"
		if err != nil || out["matched"] != want || want && (out["x"] != float64(tc.x) || out["y"] != float64(cy)) {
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
						return merchantButtonPixel(x, true)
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

func merchantHudRim(y int) int {
	switch y {
	case 1240, 1244:
		return 0xbcbcbc
	case 1242:
		return 0x666666
	default:
		return 0x404040
	}
}

func TestMerchantLifeFringe(t *testing.T) {
	// Construct non-font ink using independent row and column totals.
	ink := merchantInk([]int{0, 0, 6, 7, 11, 10, 25, 28, 23, 9, 5, 17, 17, 24, 24, 10, 10, 13, 16, 9, 25, 23, 2},
		[]int{0, 21, 31, 52, 24, 22, 4, 34, 37, 38, 26, 27}, 0, 0)
	var pixels [24][48]int
	for y, line := range ink {
		for col, n := range line {
			for i := 0; i < n; i++ {
				pixels[y][4*col+i] = 0xd8d8d8
			}
		}
	}
	// Put weak pixels immediately beside strong strokes, never in gaps.
	for col, n := range map[int]int{3: 15, 9: 10} {
		for y := 1; y < 23 && n > 0; y++ {
			for x := col * 4; x < col*4+4 && n > 0; x++ {
				if pixels[y][x] == 0 && (pixels[y][x-1] == 0xd8d8d8 || pixels[y+1][x] == 0xd8d8d8 || pixels[y-1][x] == 0xd8d8d8) {
					pixels[y][x] = 0xa0a0a0
					n--
				}
			}
		}
		if n != 0 {
			t.Fatal("insufficient fringe", col, n)
		}
	}
	for _, fault := range []string{"", "noise", "cluster", "detached", "ground", "flask", "skill", "pad", "blank-orb", "occluded", "right", "left", "far", "right-covered", "shift", "dim", "solid", "flood"} {
		for _, mode := range []string{"CLOSE", "CONTEXT"} {
			f := &snapshotFrame{pixel: func(x, y int) int {
				if y >= 1240 && y < 1256 {
					if fault == "skill" && x >= 1992 || fault == "flask" && x < 1992 {
						return 0x808080
					}
					return merchantHudRim(y)
				}
				if y >= 1300 {
					if fault == "pad" && x >= 168 {
						return 0x0000ff
					}
					if fault == "blank-orb" {
						return 0
					}
					return 0xff0000
				}
				x, y = x-64, y-1088
				if x < 0 || x >= 48 || y < 0 || y >= 24 {
					return 0
				}
				switch fault {
				case "noise", "cluster":
					if y == 0 && x >= 4 && x < 48 && pixels[2][x] != 0 && pixels[1][x] == 0 {
						if fault == "cluster" {
							return 0xafafaf
						}
						return 0x9c9c9c
					}
				case "ground":
					if pixels[y][x] == 0 && (x*11+y*7)%5 == 0 {
						return 0xaaaaaa
					}
				case "detached":
					if x == 0 && y == 0 {
						return 0xa0a0a0
					}
				case "right", "right-covered", "far", "left":
					if fault == "right-covered" && y == 7 {
						return 0
					}
					// Pack ink against the boundary crossed by the translation.
					if fault == "left" {
						x++
					} else {
						x--
						if fault == "far" {
							x--
						}
						if x < 44 {
							x ^= 3
						}
					}
					if x < 0 || x >= 48 {
						return 0
					}
				case "occluded":
					if y == 7 {
						return 0
					}
				case "shift":
					y = (y + 4) % 24
				case "dim":
					return pixels[y][x] / 2
				case "solid":
					return 0xffffff
				case "flood":
					if pixels[y][x] == 0 {
						return 0xa0a0a0
					}
				}
				return pixels[y][x]
			}}
			out, err := readSnapshotFrame(t, "merchant-state", f, map[string]any{"mode": mode})
			if mode == "CONTEXT" {
				life := out["life"].(map[string]any)
				reason := map[string]string{"": "FRINGE_MATCH", "noise": "FRINGE_MATCH", "cluster": "FRINGE_MATCH", "detached": "FRINGE_MATCH", "ground": "FRINGE_MATCH", "flask": "FLASK_FRAME", "skill": "SKILL_FRAME", "pad": "LAYOUT", "blank-orb": "LAYOUT", "shift": "ROWS", "dim": "DEFICIT", "solid": "EXCESS", "flood": "EXCESS"}[fault]
				if len(life["columns"].([]any)) != 12 || reason != "" && life["reason"] != reason {
					t.Fatal(fault, life)
				}
			}
			want := "UNKNOWN"
			if fault == "right" || fault == "left" || fault == "" || fault == "noise" || fault == "cluster" || fault == "detached" || fault == "ground" {
				want = "HUD"
			}
			if err != nil || out["state"] != want || f.calls != 1 || mode == "CONTEXT" && want == "HUD" && (out["panel"] != "HUD" || out["inputMode"] != "KEYBOARD") {
				t.Fatal(fault, mode, out, err)
			}
		}
	}
}

func TestMerchantContext(t *testing.T) {
	for _, tc := range []struct{ rail, panel, mode string }{
		{"none", "HUD", "KEYBOARD"}, {"keyboard", "INVENTORY", "KEYBOARD"}, {"both", "UNKNOWN", "UNKNOWN"}, {"conflict", "UNKNOWN", "UNKNOWN"}, {"pad", "INVENTORY", "CONTROLLER"},
	} {
		f := &snapshotFrame{pixel: func(x, y int) int {
			if y >= 1240 && y < 1256 {
				return merchantHudRim(y)
			}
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
		if err != nil || f.calls != 1 || f.total != 55312 || out["panel"] != tc.panel || out["inputMode"] != tc.mode || out["state"] != "UNKNOWN" {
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
	invalid := &snapshotFrame{}
	if _, err := readSnapshotFrame(t, "merchant-sign", invalid, map[string]any{"kind": "DIALOGUE", "band": 2}); err == nil || invalid.calls != 0 {
		t.Fatal("invalid dialogue band reached observer", err)
	}
	for _, band := range []int{0, 1} {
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
				y -= 124 * band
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
			out, err := readSnapshotFrame(t, "merchant-sign", f, map[string]any{"kind": "DIALOGUE", "band": band})
			if err != nil || out["reason"] != tc.want || out["matched"] != (tc.want == "MATCH") || f.calls != 2 {
				t.Fatal(tc, out, f.calls, err)
			}
		}
	}
}

func TestMerchantDimmedPageContrast(t *testing.T) {
	for _, tc := range []struct {
		lift        int
		fault, want string
	}{{0, "", "CARET"}, {11, "", "CARET"}, {11, "blink", "BLANK"}, {11, "closed", "CARET"}, {11, "another", "UNKNOWN"}, {11, "side", "UNKNOWN"}, {11, "bright", "UNKNOWN"}} {
		f := &snapshotFrame{pixel: func(x, y int) int {
			if x == 978 && y >= 810 {
				return 0xd8c9a5
			}
			if v, ok := merchantTray(x, y, tc.fault != "bright", tc.fault); ok {
				return v
			}

			switch {
			case x >= 420 && x < 468 && y >= 180 && y < 208:
				if tc.fault == "bright" {
					return 0xee7800
				}
				if tc.fault == "side" && x >= 452 {
					return 0
				}
				if x == 443 && y == 192 && tc.lift > 0 {
					if tc.fault == "closed" {
						return 0xeeeeee
					}
					return 0xffa0aa
				}
				if (x >= 442 && x <= 445 && (y == 185 || y == 186 || y == 193 || y == 194 || y == 201 || y == 202)) || (x >= 438 && x <= 440 && y >= 189 && y <= 198) || (x >= 446 && x <= 448 && y >= 195 && y <= 199) {
					return 0xbbbbbb
				}
				return 0x9c0000 + ((69 + tc.lift) << 8)
			case x == 985 && tc.fault != "blink":
				return 0xffffff
			case x >= 1408:
				return merchantButtonPixel(x, false)
			}
			return 0
		}}
		out, err := readSnapshotFrame(t, "merchant-state", f, map[string]any{"mode": "QUICK_EDITOR", "height": 1})
		if err != nil || out["state"] != tc.want {
			t.Fatal(tc, out, err)
		}
	}
}

func merchantButtonPixel(x int, gold bool) int {
	mid := x >= 1449 && x < 1531
	if gold {
		if mid {
			return 0x807650
		}
		return 0x594d34
	}
	if mid {
		return 0x777777
	}
	return 0x494949
}

func TestMerchantQuickQuoteGlyphs(t *testing.T) {
	for _, digits := range []string{"5", "50", "505", "5050", "500", "5005"} {
		for _, fault := range []string{"", "grey", "flat", "partial", "selected", "heavy", "heavy-caret", "broken-caret"} {
			f := &snapshotFrame{pixel: func(x, y int) int {
				if x == 978 && y >= 810 {
					return 0xd8c9a5
				}
				if v, ok := merchantTray(x, y, true, ""); ok {
					return v
				}

				if y < 210 {
					if x >= 439 && x <= 440 && y >= 189 && y <= 198 || x >= 442 && x <= 445 && (y == 186 || y == 193 || y == 202) || x >= 446 && x <= 447 && y >= 195 && y <= 199 {
						return 0xb7aaaa
					}
					return 0x934401
				}
				if x >= 1408 {
					if fault == "flat" {
						return 0xece379
					}
					return merchantButtonPixel(x, fault != "grey")
				}
				x, y = x-985, y-854
				if x == len(digits)*13 && (fault == "heavy-caret" && y < 25 || fault == "broken-caret" && y == 6) {
					return 0xffffff
				}
				if x < 0 || x >= len(digits)*13 {
					return 0
				}
				if fault == "selected" {
					return 0xdf9040
				}
				if y < 0 || y >= 19 || fault == "partial" && y > 12 {
					return 0
				}
				rows := "- 2a 2a 24 24 24 23 28 29 238a 9b 9b 9b 9b 9b 128a 19 28 56"
				if digits[x/13] == '0' {
					rows = "- 48 39 248a 239a 139a 139b 129b 129b 129b 129b 129b 139b 139a 239a 248a 39 48 -"
					if strings.HasPrefix(fault, "heavy") {
						rows = "66 38 29 248a 138a 139b 139b 139b 139b 139b 139b 139b 139b 139b 138a 248a 29 39 57"
					}
				}
				run := strings.Fields(rows)[y]
				for i := 0; i+1 < len(run); i += 2 {
					if x%13 >= strings.IndexByte("0123456789ab", run[i]) && x%13 <= strings.IndexByte("0123456789ab", run[i+1]) {
						return 0xffffff
					}
				}
				return 0
			}}
			out, err := readSnapshotFrame(t, "merchant-state", f, map[string]any{"mode": "QUICK_NUMBER", "height": 1})
			valid := fault == "" || strings.HasPrefix(fault, "heavy")
			if err != nil || valid && out["digits"] != digits || !valid && out["state"] != "UNKNOWN" {
				t.Fatal(digits, fault, out, err)
			}
			if fault == "selected" {
				focused, e := readSnapshotFrame(t, "merchant-state", &snapshotFrame{pixel: f.pixel}, map[string]any{"mode": "QUICK_EDITOR", "height": 1})
				if e != nil || focused["state"] != "FOCUSED" {
					t.Fatal(digits, focused, e)
				}
			}
		}
	}
}
