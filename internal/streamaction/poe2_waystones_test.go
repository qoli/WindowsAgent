package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/pointeraction"
)

type stoneUI struct {
	fault                          string
	seq, clicks, tier, page, reads int
	slots                          []string
	last                           string
}

func (u *stoneUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	u.seq++
	o := snapshotObject{"processId": 7, "capturedAt": fmt.Sprintf("2026-12-22T00:00:00.%04dZ", u.seq), "source": "resident-wgc"}
	switch id {
	case "poe2/snapshot-panel":
		o["panel"], o["selected"], o["inputMode"], o["layout"], o["section"], o["tabCount"] = "STASH", 8, "KEYBOARD", "WAYSTONES", 1, 18
		if u.fault == "guild" {
			o["stashKind"] = "GUILD"
		}
	case "poe2/stash-special":
		counts := make([]int, 16)
		counts[14] = len(u.slots)
		if u.fault == "cross" {
			counts[13] = 1
			if u.clicks == 2 {
				counts[13], counts[14] = 0, 2
			}
		}
		if u.fault == "count" {
			counts[14] += u.clicks
		}
		o["measurement"], o["counts"], o["checked"] = "COUNTERS", counts, 16
		if u.clicks == 1 && in["grid"] != true {
			u.reads++
			switch u.fault {
			case "delay":
				if u.reads == 1 {
					counts[14]++
				}
				if u.reads == 2 {
					values := make([]any, 16)
					for i, n := range counts {
						values[i] = n
					}
					values[14] = nil
					o["counts"] = values
				}
			case "drift":
				counts[1]++
			case "excess":
				counts[14]--
			}
		}
		if in["grid"] == true {
			cells := []snapshotObject{}
			for i := range u.slots {
				cells = append(cells, snapshotObject{"row": i + 1, "column": 1, "x": 89, "y": []int{489, 554, 619, 684}[i], "state": "OCCUPIED"})
			}
			o["measurement"], o["checked"], o["group"], o["page"], o["candidates"] = "ENDGAME_GRID", 96, u.tier, u.page, cells
		}
	case "poe2/settled-backpack":
		cells := make([]string, 60)
		for i := range cells {
			cells[i] = "EMPTY"
			if i <= u.clicks || u.fault == "full" {
				cells[i] = "OCCUPIED"
			}
		}
		if u.fault == "extra" && u.clicks > 0 {
			cells[40] = "OCCUPIED"
		}
		if u.fault == "unknown" {
			cells[40] = "UNKNOWN"
		}
		o["cells"] = cells
	case "poe2/stash-section-click", "poe2/stash-move", "poe2/inventory-move", "poe2/waystone-quick-click":
		path, _ := filepath.Abs(filepath.Join("../../Rules/PathOfExileSteam.exe/Actions", strings.TrimPrefix(id, "poe2/")))
		pkg, e := pointeraction.Load(path)
		if e != nil {
			return nil, e
		}
		if e = pkg.ValidateInput(in); e != nil {
			return nil, e
		}
		if id == "poe2/stash-section-click" && u.fault != "page" {
			if in["x"] == int64(508) && in["y"] == int64(246) {
				u.tier = 15
			} else if in["x"] == int64(438) && in["y"] == int64(246) {
				u.tier = 14
			} else if in["x"] == int64(185) && in["y"] == int64(322) {
				u.page = 1
			}
		}
		if id == "poe2/waystone-quick-click" {
			u.clicks++
			if u.fault == "lost" {
				return nil, fmt.Errorf("lost receipt")
			}
			i := int(in["y"].(int64)-489) / 65
			u.last = u.slots[i]
			u.slots = append(u.slots[:i], u.slots[i+1:]...)
			if (u.fault == "reorder" || u.fault == "ambiguous") && u.clicks == 1 {
				u.slots[0], u.slots[1] = u.slots[1], u.slots[0]
			}
			o["ctrlVerified"], o["released"], o["modifier"], o["screenX"], o["screenY"] = true, true, in["modifier"], in["x"], in["y"]
		}
	case "poe2/snapshot-copy", "poe2/gear-copy":
		fp := u.last
		if id == "poe2/snapshot-copy" {
			fp = u.slots[int(in["y"].(int64)-489)/65]
			if u.fault == "origin" && in["y"] == int64(489) {
				fp = "b"
			}
		} else if u.fault == "dest" {
			fp = "c"
		}
		name := "換界石（階級 15）"
		if u.fault == "tier" || u.tier == 14 {
			name = "換界石（階級 14）"
		}
		o["status"], o["fields"], o["sections"], o["fingerprint"] = "FRESH", []string{"換界石", "中", name}, [][]string{{}}, strings.Repeat(fp, 64)
	default:
		return nil, fmt.Errorf("unexpected %s", id)
	}
	return json.Marshal(o)
}

func TestPoE2WithdrawWaystones(t *testing.T) {
	pkg := loadPoE2Stream(t, "withdraw-waystones")
	for _, tc := range []struct {
		fault, want string
		clicks      int
	}{
		{"delay", "VERIFIED", 2}, {"drift", "tiers=[2]", 1}, {"excess", "tiers=[15]", 1},
		{"cross", "VERIFIED", 2}, {"ok", "VERIFIED", 2}, {"reorder", "VERIFIED", 2}, {"duplicate", "PLAN", 0}, {"origin", "ORIGIN", 0}, {"page", "SELECTION", 0}, {"guild", "PANEL", 0}, {"tier", "TIER", 0}, {"full", "CAPACITY", 0}, {"unknown", "UNCERTAIN", 0}, {"lost", "lost receipt", 1}, {"count", "COUNTS", 1}, {"extra", "DELTA", 1}, {"dest", "DESTINATION", 1}, {"ambiguous", "AMBIGUOUS", 1},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			u := &stoneUI{fault: tc.fault, tier: 1, page: 6, slots: []string{"a", "b", "a"}}
			if tc.fault == "ambiguous" {
				u.slots = append(u.slots, "a")
			}
			item := func(row int) snapshotObject {
				return snapshotObject{"tier": 15, "page": 1, "row": row, "column": 1, "fingerprint": strings.Repeat("a", 64)}
			}
			row := 3
			if tc.fault == "duplicate" {
				row = 1
			}
			in := snapshotObject{"expectedProcessId": 7, "modifier": "WIN_AS_CTRL", "tabCount": 18, "confirmation": "WITHDRAW_WAYSTONES", "tab": 8, "maps": []any{item(1), item(row)}}
			if tc.fault == "cross" {
				in["maps"].([]any)[0].(snapshotObject)["tier"] = 14
			}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, u, &fixtureReporter{})
			if tc.fault == "count" && u.reads != 3 || (tc.fault == "drift" || tc.fault == "excess") && u.reads != 1 {
				t.Fatal("unexpected reads", u.reads)
			}
			if (err == nil) != (tc.clicks == 2) || u.clicks != tc.clicks || !strings.Contains(string(out)+fmt.Sprint(err), tc.want) {
				t.Fatal(u.clicks, string(out), err)
			}
		})
	}
}
