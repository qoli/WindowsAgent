package scriptrunner

import "testing"

func TestGuildPanel(t *testing.T) {
	for _, scenario := range []string{"ready", "loading", "personal", "default", "duplicate", "missing", "no-plus", "wrong-count", "wrong-index", "clipped", "wrong-layout"} {
		t.Run(scenario, func(t *testing.T) {
			frame := &snapshotFrame{pixel: func(x, y int) int {
				if y >= 76 && y < 108 {
					if scenario == "personal" {
						if y == 93 || y == 94 || y == 105 {
							return 0
						}
					} else if (x < 445 && (y == 92 || y == 98 || y == 104)) || (x >= 445 && (y == 93 || y == 96)) {
						return 0
					}
					return 0xfedc94
				}
				if y >= 128 && y < 164 {
					if scenario != "no-plus" && x >= 575 && x <= 599 {
						return 0xffcc88
					}
					if scenario == "clipped" && x < 340 {
						return 0
					}
					if x >= 332 && x < 556 && (x-332)%80 < 64 {
						if scenario != "missing" && (x >= 412 && x < 476 || scenario == "duplicate") {
							return 0x84ad00
						}
						return 0x567100
					}
				}
				if scenario != "loading" && y >= 168 {
					if x == 862 {
						return 0x53452d
					}
					if (y >= 172 && y < 176 && (x-22)%70 == 0) || (x >= 856 && x < 860 && (y-168)%70 == 0) {
						return 0x806050
					}
				}
				return 0
			}}
			tab := map[string]any{"index": 2, "count": 3}
			args := map[string]any{"stashKind": "GUILD", "expectedTab": tab}
			switch scenario {
			case "wrong-count":
				tab["count"] = 4
			case "wrong-index":
				tab["index"] = 1
			case "default":
				delete(args, "stashKind")
			case "wrong-layout":
				args["verifyLayout"] = "QUAD"
			}
			out, err := readSnapshotFrame(t, "snapshot-panel", frame, args)
			if scenario != "ready" && scenario != "loading" {
				if err == nil {
					t.Fatal(out)
				}
				return
			}
			want := "NORMAL"
			if scenario == "loading" {
				want = "UNSUPPORTED"
			}
			if err != nil || out["layout"] != want || out["stashKind"] != "GUILD" {
				t.Fatal(out, err)
			}
		})
	}
}
