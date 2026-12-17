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
