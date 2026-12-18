package scriptrunner

import (
	"fmt"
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
	for _, tc := range []struct{ fault, want string }{{"", "EMPTY"}, {"filled", "OCCUPIED"}, {"socket", "OCCUPIED"}, {"redSocket", "OCCUPIED"}, {"neutralSocket", "UNKNOWN"}, {"gap", "UNKNOWN"}, {"dim", "UNKNOWN"}, {"partial", "UNKNOWN"}, {"wrongTab", "UNKNOWN"}, {"wrongTitle", "UNKNOWN"}, {"wrongCaption", "UNKNOWN"}, {"unselected", "UNKNOWN"}, {"black", "UNKNOWN"}} {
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
			out, err := readSnapshotFrame(t, "merchant-state", f, map[string]any{"mode": "SHOP", "row": 1, "column": 5, "height": 3})
			if err != nil || out["state"] != tc.want {
				t.Fatal(out, err)
			}
		})
	}
}

func TestMerchantEditorTarget(t *testing.T) {
	for _, fault := range []string{"", "shifted", "tab", "uniform", "sockets", "blink", "visible", "no-button", "selected4", "number", "gap", "extra-ink"} {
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
			if fault == "" || fault == "sockets" || fault == "selected4" {
				want = "FOCUSED"
			}
			if fault == "blink" {
				want = "BLANK"
			}
			if fault == "visible" {
				want = "CARET"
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
		if kind == "ANGE_SCAN" {
			left, top = 1320, 536
		}
		for _, tc := range []struct {
			part, strip, x int
			want           string
		}{
			{0, 0, 12, "0"}, {0, 3, 708, "01"}, {0, 12, 12, "34"}, {1, 13, 708, "4"}, {1, 27, 12, "8"}, {1, -1, 708, ""},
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
		{"DIALOGUE_NEAR", 1716, 1082, "PORTRAIT"},
		{"DIALOGUE_NEAR", 1696, 1082, "EDGE"},
		{"DIALOGUE_NEAR", 1676, 1099, "NO_MANAGE_ANCHOR"},
		{"DIALOGUE", 1676, 1099, "PORTRAIT"},
		{"DIALOGUE", 1784, 1043, "PORTRAIT"},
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
