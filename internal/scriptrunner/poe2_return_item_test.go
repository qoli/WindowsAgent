package scriptrunner

import "testing"

func TestPoE2ReturnHighlight(t *testing.T) {
	for _, layout := range []string{"BACKPACK", "NORMAL", "QUAD"} {
		for _, fault := range []string{"", "hole", "extra", "dim", "pixels", "box", "exe", "short", "reordered"} {
			t.Run(layout+"/"+fault, func(t *testing.T) {
				p, x0, y0 := 70, 22, 168
				if layout == "BACKPACK" {
					x0, y0 = 1696, 788
				}
				if layout == "QUAD" {
					p = 35
				}
				frame := &snapshotFrame{bad: fault, pixel: func(x, y int) int {
					x, y = x-x0, y-y0
					if x < 0 || y < 0 {
						return 0
					}
					i, j := x/p, y/p
					if (i >= 1 && i < 3 && j >= 1 && j < 5 && !(fault == "hole" && i == 1 && j == 3) || fault == "extra" && i == 0 && j == 1) && fault != "dim" {
						return 0x094209
					}
					return 0x101020
				}}
				out, err := readSnapshotFrame(t, "return-item-highlight", frame, map[string]any{"layout": layout, "row": 2, "column": 2, "width": 2, "height": 4})
				if fault != "" && fault != "hole" && fault != "extra" && fault != "dim" {
					if err == nil {
						t.Fatal("accepted invalid frame")
					}
					return
				}
				if err != nil || out["matches"] != (fault == "") {
					t.Fatal(out, err)
				}
			})
		}
	}
}

func TestPoE2ReturnTallBackpackEdges(t *testing.T) {
	for _, fault := range []string{"", "missing", "inner", "short", "end", "guard", "red", "thin"} {
		t.Run(fault, func(t *testing.T) {
			frame := &snapshotFrame{pixel: func(x, y int) int {
				x, y = x-1696, y-788
				if x < 0 || y < 0 {
					return 0
				}
				i, j := x/70, y/70
				if i >= 2 || j >= 4 {
					if fault == "guard" && j == 0 && i == 2 {
						return 0x0b460b
					}
					return 0
				}
				if j == 3 || (j == 0 && fault != "end") {
					return 0x0b460b
				}
				if j == 1 && i == 0 {
					if fault == "missing" || (fault == "short" && y%70 > 33) {
						return 0
					}
					if fault == "inner" {
						i = 1
					}
					if fault == "red" {
						return 0x620909
					}
					if fault == "thin" && x%70 > 6 {
						return 0
					}
				}
				if (i == 0 && x%70 <= 12) || (i == 1 && x%70 >= 56) {
					return 0x0b460b
				}
				return 0
			}}
			out, err := readSnapshotFrame(t, "return-item-highlight", frame, map[string]any{"layout": "BACKPACK", "row": 1, "column": 1, "width": 2, "height": 4})
			if err != nil || out["matches"] != (fault == "") {
				t.Fatal(out, err)
			}
		})
	}
}
