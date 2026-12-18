package scriptrunner

import "testing"

func TestPoE2CornerMeasurement(t *testing.T) {
	for _, layout := range []string{"NORMAL", "QUAD"} {
		pitch := 70
		if layout == "QUAD" {
			pitch = 35
		}
		for _, fault := range []string{"ok", "cursor", "guard", "extension", "hole", "ambiguous"} {
			t.Run(layout+"/"+fault, func(t *testing.T) {
				f := &snapshotFrame{pixel: func(x, y int) int {
					x -= 22 + pitch
					y -= 168 + pitch
					if fault == "ambiguous" && x >= pitch && y >= 0 && y < 2*pitch || fault == "ambiguous" && x >= 0 && y >= pitch && y < 2*pitch {
						return 0x101020
					}
					if fault == "guard" && x < 0 && y >= 0 && y < pitch {
						return 0x094209
					}
					if fault == "extension" && x >= 2*pitch && y >= 3*pitch && y < 4*pitch {
						return 0x094209
					}
					if x < 0 || y < 0 || x >= 2*pitch || y >= 4*pitch ||
						fault == "cursor" && x > 2*pitch-pitch/2 && y > 4*pitch-pitch/2 ||
						fault == "hole" && x < pitch && y >= pitch && y < 2*pitch {
						return 0x101020
					}
					return 0x094209
				}}
				got, err := readSnapshotFrame(t, "stash-footprint", f, map[string]any{"layout": layout, "row": 2, "column": 2, "checkOrigin": true, "cornerCheck": true})
				if err != nil || f.calls != 1 {
					t.Fatal(err, f.calls)
				}
				if fault == "ok" || fault == "hole" {
					if got["width"] != 2. || got["height"] != 4. {
						t.Fatal(got)
					}
				} else if got["width"] != 0. || got["height"] != 0. || got["issue"] == nil {
					t.Fatal(got)
				}
			})
		}
	}
}
