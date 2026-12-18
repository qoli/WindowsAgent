package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
)

// Model the item's actual location separately from successful input delivery.
type gemUI struct {
	bagReads, uncertainReads                            int
	placement                                           *Package
	scan                                                *Package
	fault                                               string
	clock                                               int
	now                                                 time.Time
	cancel                                              context.CancelFunc
	inputs                                              map[string]interface{ ValidateInput(any) error }
	rows                                                [][]string
	bag                                                 [60]string
	cursor                                              string
	x, y                                                int
	picks, places, previews, parks, shortcuts, deposits int
}

func gemHeader(v string) []string {
	kind := map[byte]string{'a': "技能", 'b': "輔助", 'c': "精魂"}[v[0]]
	class := "未切割的" + kind + "寶石"
	return []string{class, "通貨", class + "（等級 " + v[1:] + "）"}
}

func (u *gemUI) cell() int {
	return ((u.y-823)/70)*12 + (u.x-1731)/70
}

func (u *gemUI) source() (int, int) {
	y := 322
	for i, group := range u.rows {
		for j := 0; j < len(group); j += 12 {
			if j > 0 {
				y += 64
			}
			if u.y == y {
				return i, j + (u.x-72)/64
			}
		}
		y += 107
	}
	panic("unexpected gem row")
}

func (u *gemUI) takeSource() {
	i, j := u.source()
	u.cursor = u.rows[i][j]
	if u.fault == "gap" {
		u.rows[i][j] = ""
	} else {
		u.rows[i] = append(u.rows[i][:j], u.rows[i][j+1:]...)
		if len(u.rows[i]) == 0 {
			u.rows = append(u.rows[:i], u.rows[i+1:]...)
		}
	}
}

func (u *gemUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	u.clock++
	stamp := time.Unix(int64(u.clock), 0).UTC().Format(time.RFC3339)
	if u.fault == "stale" {
		stamp = "2000-01-01T00:00:00Z"
	}
	out := snapshotObject{"capturedAt": stamp, "processId": 7, "source": "resident-wgc", "times": []string{stamp}}
	if p := u.inputs[id]; p != nil {
		if err := p.ValidateInput(in); err != nil {
			return nil, err
		}
		if in["expectedProcessId"] != int64(7) {
			return nil, errors.New("unbound pointer")
		}
	}
	switch id {
	case "poe2/settled-backpack":
		path, err := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/settled-backpack")
		if err != nil {
			return nil, err
		}
		pkg, err := Load(path)
		if err != nil {
			return nil, err
		}
		return (Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}).Run(ctx, pkg, in, u, &fixtureReporter{})
	case "poe2/place-held-gem":
		return (Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}).Run(ctx, u.placement, in, u, &fixtureReporter{})
	case "poe2/snapshot-panel":
		out["selected"], out["tabCount"], out["panel"], out["layout"] = 3, 4, "STASH", "GEMS_VISIBLE"
		if u.fault == "tab" && u.clock > 1 {
			out["selected"] = 1
		}
	case "poe2/inventory-grid":
		u.bagReads++
		times := []string{stamp}
		for len(times) < 6 {
			u.clock++
			times = append(times, time.Unix(int64(u.clock), 0).UTC().Format(time.RFC3339))
		}
		out["times"] = times
		cells := make([]string, 60)
		for i, v := range u.bag {
			cells[i] = "EMPTY"
			if v != "" || u.fault == "full" {
				cells[i] = "OCCUPIED"
			}
		}
		if (u.fault == "clears" || u.fault == "clears-held" && u.cursor != "" || u.fault == "clears-after" && u.deposits > 0) && u.uncertainReads < 2 {
			cells[4] = "UNKNOWN"
			u.uncertainReads++
		}
		if u.fault == "drift" {
			if u.bagReads == 1 {
				cells[4] = "UNKNOWN"
			} else {
				cells[49] = "EMPTY"
			}
		}
		if u.fault == "ambiguous" {
			cells[48] = "UNKNOWN"
		}
		if u.cursor != "" && u.places == 0 && (u.x != 440 || u.y != 1136) {
			return nil, errors.New("held item obscures the inventory rail")
		}
		if u.fault == "occupied" && u.picks > 0 {
			cells[47+3] = "OCCUPIED"
		}
		if u.fault == "wrong-slot" && u.places > 0 {
			cells[0] = "OCCUPIED"
		}
		if u.fault == "pid" {
			out["processId"] = 8
		}
		out["cells"] = cells
	case "poe2/stash-scan", "poe2/stash-grid":
		if id == "poe2/stash-scan" && u.scan != nil {
			return (Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}).Run(ctx, u.scan, in, u, &fixtureReporter{})
		}
		slots := []snapshotObject{}
		count, y := 0, 322
		for _, row := range u.rows {
			for j := 0; j < max(1, (len(row)+11)/12)*12; j++ {
				if j == 12 {
					y += 64
					out["gemContinuationRow"] = len(slots)/12 + 1
				}
				slot := snapshotObject{"row": len(slots)/12 + 1, "column": j%12 + 1, "state": "EMPTY", "x": 72 + 64*(j%12), "y": y}
				if j < len(row) && row[j] != "" {
					h := gemHeader(row[j])
					slot["state"], slot["itemClass"], slot["rarity"], slot["name"] = "OCCUPIED", h[0], h[1], h[2]
					slot["copy"], slot["width"], slot["height"] = "FRESH", 1, 1
					count++
				}
				slots = append(slots, slot)
			}
			y += 107
		}
		if id == "poe2/stash-scan" {
			if in["layout"] != "GEMS_VISIBLE" || in["mode"] != "ITEMS" || in["modifier"] != "WIN_AS_CTRL" || in["expectedProcessId"] != int64(7) {
				return nil, errors.New("unexpected scan")
			}
			out["verifiedTimes"], out["occupied"], out["copied"], out["result"] = []string{stamp}, count, count, "COMPLETE"
			if u.fault == "partial" {
				out["result"] = "PARTIAL"
			}
		} else if u.fault == "grid" {
			slots[1]["state"] = "UNKNOWN"
		} else if u.fault == "moved-rail" && u.parks > 0 {
			delete(out, "gemContinuationRow")
		} else if u.fault == "bad-center" {
			slots[len(slots)-1]["y"] = 999
		}
		out["cells"] = slots
	case "poe2/stash-move", "poe2/inventory-move":
		u.x, u.y = int(in["x"].(int64)), int(in["y"].(int64))
		if u.x == 440 {
			u.parks++
		}
	case "poe2/stash-copy", "poe2/inventory-copy":
		if in["modifier"] != "WIN_AS_CTRL" || int(in["x"].(int64)) != u.x || int(in["y"].(int64)) != u.y {
			return nil, errors.New("wrong hover or binding")
		}
		out["status"] = "FRESH"
		if id == "poe2/stash-copy" {
			i, j := u.source()
			v := u.rows[i][j]
			if u.fault == "source" || u.fault == "second" && u.places == 1 {
				v = "b5"
			}
			if u.fault == "cancel-hover" {
				u.cancel()
				return nil, ctx.Err()
			}
			if u.fault == "slow" {
				u.now = u.now.Add(2 * time.Second)
			}
			out["fields"] = append(gemHeader(v), "-")
		} else {
			v := u.bag[u.cell()]
			if u.fault == "identity" {
				v = "b4"
			}
			out["fields"] = gemHeader(v)
		}
	case "poe2/gem-pick":
		if u.cursor != "" || int(in["x"].(int64)) != (u.x*3+2)/4 || int(in["y"].(int64)) != (u.y*3+2)/4 {
			return nil, errors.New("wrong pickup")
		}
		u.picks++
		u.takeSource()
		if u.fault == "cancel-pick" {
			u.cancel()
			return nil, ctx.Err()
		}
	case "poe2/gem-quick-click":
		if u.cursor != "" || in["modifier"] != "WIN_AS_CTRL" || int(in["x"].(int64)) != u.x || int(in["y"].(int64)) != u.y {
			return nil, errors.New("wrong Ctrl click")
		}
		u.shortcuts++
		if u.fault == "modifier" {
			return nil, errors.New("Ctrl inactive")
		}
		if u.fault == "cancel-quick" {
			u.cancel()
			return nil, ctx.Err()
		}
		if u.fault == "ignored" {
			break
		}
		if u.x < 1000 {
			u.takeSource()
			// Deliberately non-linear, non-bottom-row selection.
			dst := []int{23, 0, 39, 8, 25}[u.shortcuts-1]
			if u.bag[dst] != "" {
				return nil, errors.New("simulated game slot busy")
			}
			u.bag[dst], u.cursor = u.cursor, ""
			if u.fault == "extra" {
				u.bag[8] = "a2"
			}
			if u.fault == "removed-extra" {
				u.rows[0][0] = ""
			}
		} else {
			u.deposits++
			dst := u.cell()
			item := u.bag[dst]
			u.bag[dst] = ""
			if u.fault == "extra" {
				u.bag[49] = ""
			}
			if u.fault == "lost" {
				break
			}
			if u.fault == "wrong-gem" {
				item = "b4"
			}
			if u.fault == "substitution" {
				u.rows[0][0] = "a6"
			}
			u.rows[2] = append([]string{item}, u.rows[2]...)
		}
	case "poe2/gem-placement":
		u.previews++
		col := int(in["column"].(int64))
		row := int(in["row"].(int64))
		if u.y != 823+70*(row-1) || col != 1+(u.x-1731)/70 || u.bag[u.cell()] != "" {
			return nil, errors.New("wrong preview")
		}
		out["row"] = row
		out["column"], out["green"], out["quadrants"], out["lit"] = col, 170, 4, 300
		if u.fault == "different" && u.previews > 1 {
			out["green"] = 90
		}
		if u.fault == "cancel-placement" {
			u.cancel()
			return nil, ctx.Err()
		}
		out["highlight"] = u.cursor != "" && u.fault != "no-preview" && (u.fault != "late" || u.previews > 1)
	case "poe2/gem-drop":
		// The click adapter projects reference pixels with integer division.
		dx := int(in["x"].(int64))*4/3 - u.x
		dy := int(in["y"].(int64))*4/3 - u.y
		if u.cursor == "" || dy < -1 || dy > 1 || dx < -1 || dx > 1 {
			return nil, errors.New("wrong drop")
		}
		u.places++
		if u.fault != "ignored" {
			u.bag[u.cell()], u.cursor = u.cursor, ""
		}
		if u.fault == "removed-extra" {
			u.rows[1][0] = ""
		}
	default:
		return nil, fmt.Errorf("unexpected %s", id)
	}
	return json.Marshal(out)
}

func gemWorkflow(t *testing.T, name string) (*Package, *Package, map[string]interface{ ValidateInput(any) error }) {
	t.Helper()
	dir, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	placement, err := Load(filepath.Join(dir, "place-held-gem"))
	if err != nil {
		t.Fatal(err)
	}
	validators := map[string]interface{ ValidateInput(any) error }{}
	for _, n := range []string{"gem-pick", "gem-drop", "gem-quick-click", "stash-move", "inventory-move"} {
		p, err := pointeraction.Load(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		validators["poe2/"+n] = p
	}
	for _, n := range []string{"stash-copy", "inventory-copy"} {
		p, err := inputaction.Load(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		validators["poe2/"+n] = p
	}
	return pkg, placement, validators
}

func TestPoE2WithdrawGems(t *testing.T) {
	pkg, placement, validators := gemWorkflow(t, "withdraw-gems")
	for _, xy := range [][2]int{{55, 242}, {54, 263}, {630, 242}, {54, 724}} {
		if validators["poe2/gem-pick"].ValidateInput(snapshotObject{"x": xy[0], "y": xy[1], "expectedProcessId": 7}) == nil {
			t.Fatal("off-centre click accepted")
		}
	}
	for _, tc := range []struct {
		tag, code     string
		picks, places int
	}{
		{"clears", "", 3, 3}, {"clears-held", "", 3, 3}, {"drift", "BACKPACK_CHANGED", 0, 0},
		{"ok", "", 3, 3}, {"preview", "", 0, 0}, {"gap", "", 3, 3}, {"late", "", 3, 3},
		{"bad-mode", "schema", 0, 0}, {"bad-kind", "schema", 0, 0}, {"count", "COUNT_MISMATCH", 0, 0},
		{"full", "NO_SPACE", 0, 0}, {"missing", "MISSING_GEM", 0, 0}, {"partial", "COUNT_MISMATCH", 0, 0},
		{"tab", "WRONG_TAB", 0, 0}, {"pid", "PID_CHANGED", 0, 0}, {"grid", "STASH_UNCERTAIN", 0, 0},
		{"ambiguous", "BAG_UNCERTAIN", 0, 0}, {"stale", "STALE_SWEEP", 0, 0},
		{"cancel-hover", "cancel", 0, 0}, {"source", "SOURCE_CHANGED", 0, 0}, {"slow", "SOURCE_EXPIRED", 0, 0},
		{"no-preview", "NO_PREVIEW", 1, 0}, {"cancel-pick", "cancel", 1, 0}, {"ignored", "BAG_DELTA", 1, 1},
		{"wrong-slot", "BAG_DELTA", 1, 1}, {"removed-extra", "STASH_DELTA", 1, 1}, {"identity", "DESTINATION_MISMATCH", 1, 1},
		{"second", "SOURCE_CHANGED", 1, 1},
		{"occupied", "NOT_VACANT", 1, 0}, {"different", "PREVIEW_CHANGED", 1, 0}, {"cancel-placement", "cancel", 1, 0},
	} {
		t.Run(tc.tag, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			u := &gemUI{placement: placement, fault: tc.tag, cancel: cancel, now: time.Now(), inputs: validators, rows: [][]string{{"a5"}, {"c4", "a4"}, {"b1", "b1", "b2"}}}
			u.bag[49] = "keep"
			gems := []any{snapshotObject{"kind": "SKILL", "level": 5}, snapshotObject{"kind": "SUPPORT", "level": 1}, snapshotObject{"kind": "SUPPORT", "level": 1}}
			in := snapshotObject{"mode": "APPLY", "expectedProcessId": 7, "expectedCount": 6, "tabIndex": 3, "modifier": "WIN_AS_CTRL", "gems": gems}
			switch tc.tag {
			case "preview":
				in["mode"] = "PREVIEW"
			case "bad-mode":
				in["mode"] = "CLICK"
			case "bad-kind":
				gems[0].(snapshotObject)["kind"] = "ANY"
			case "count":
				in["expectedCount"] = 7
			case "missing":
				gems[0] = gems[1]
			}
			rep := &fixtureReporter{}
			out, err := (Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}).Run(ctx, pkg, in, u, rep)
			if tc.code != "" {
				if err == nil || !strings.Contains(err.Error(), tc.code) {
					t.Fatalf("want %s, got %v", tc.code, err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(tc.tag, "clears") && u.uncertainReads != 2 || tc.tag == "ambiguous" && u.bagReads != 3 || tc.tag == "drift" && u.bagReads != 2 {
				t.Fatalf("unexpected retry count %d/%d", u.uncertainReads, u.bagReads)
			}
			if u.picks != tc.picks || u.places != tc.places || u.bag[49] != "keep" {
				t.Fatalf("unexpected inputs %d/%d: %v", u.picks, u.places, err)
			}
			if (tc.tag == "source" || tc.tag == "cancel-hover") && u.parks != 1 {
				t.Fatal("hover was not compensated")
			}
			if tc.tag == "no-preview" && (u.previews != 3 || u.parks != 0 || u.cursor == "") {
				t.Fatal("unexpected retry or compensation")
			}
			if tc.tag == "cancel-pick" && u.parks != 0 {
				t.Fatal("moved while carrying")
			}
			if tc.code != "" {
				return
			}
			var result struct {
				Result                   string
				Verified, RemainingCount int
				Items                    []snapshotObject
			}
			if err := json.Unmarshal(out, &result); err != nil || result.Verified != tc.places || result.RemainingCount != 6-tc.places || len(result.Items) != 3 {
				t.Fatalf("bad output %s", out)
			}
			if tc.tag == "preview" && result.Result != "PLANNED" {
				t.Fatal("false success")
			}
			if tc.places > 0 && (result.Result != "VERIFIED" || u.bag[48] != "a5" || u.bag[50] != "b1" || u.bag[51] != "b1") {
				t.Fatal("wrong items or order")
			}
			verified := 0
			for i, e := range rep.payloads {
				if rep.types[i] != "action.poe2.withdraw" || strings.Contains(string(e), "寶石") {
					t.Fatal("unexpected event")
				}
				var p struct {
					Phase    string
					Verified int
				}
				if json.Unmarshal(e, &p) != nil {
					t.Fatal("bad event")
				}
				if p.Phase == "ITEM_VERIFIED" {
					verified++
					if p.Verified != verified {
						t.Fatal("unobserved progress")
					}
				}
			}
			if verified != tc.places {
				t.Fatal("missing progress")
			}
		})
	}
}

func TestPoE2ExplicitGemMethods(t *testing.T) {
	pkg, placement, validators := gemWorkflow(t, "withdraw-gems")
	for _, tc := range []struct {
		method, fault, code string
		clicks              int
	}{
		{"QUICK", "clears", "", 3}, {"QUICK", "ambiguous", "BAG_UNCERTAIN", 0}, {"QUICK", "ok", "", 3}, {"QUICK", "preview", "", 0}, {"QUICK", "bottom-full", "", 3},
		{"QUICK", "full", "NO_SPACE", 0}, {"QUICK", "wrong-destination", "schema", 0}, {"QUICK", "source", "SOURCE_CHANGED", 0},
		{"QUICK", "cancel-quick", "cancel", 1}, {"QUICK", "modifier", "Ctrl inactive", 1},
		{"QUICK", "ignored", "QUICK_BAG_DELTA", 1}, {"QUICK", "extra", "QUICK_BAG_DELTA", 1},
		{"QUICK", "identity", "DESTINATION_MISMATCH", 1}, {"QUICK", "removed-extra", "STASH_DELTA", 1},
		{"POSITIONED", "ok", "", 3}, {"POSITIONED", "preview", "", 0}, {"POSITIONED", "duplicate", "DESTINATION_CONFLICT", 0},
		{"POSITIONED", "conflict", "DESTINATION_CONFLICT", 0}, {"POSITIONED", "missing-row", "schema", 0},
		{"POSITIONED", "mixed", "schema", 0}, {"POSITIONED", "bad-column", "schema", 0}, {"POSITIONED", "bad-row", "schema", 0},
		{"POSITIONED", "no-preview", "NO_PREVIEW", 1}, {"POSITIONED", "ignored", "BAG_DELTA", 1}, {"AUTO", "bad-method", "schema", 0},
	} {
		t.Run(tc.method+"/"+tc.fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			u := &gemUI{placement: placement, fault: tc.fault, cancel: cancel, now: time.Now(), inputs: validators, rows: [][]string{{"a5"}, {"c4", "a4"}, {"b1", "b1", "b2"}}}
			u.bag[49] = "keep"
			if tc.fault == "bottom-full" {
				for i := 48; i < 60; i++ {
					u.bag[i] = "keep"
				}
			}
			gems := []any{snapshotObject{"kind": "SKILL", "level": 5}, snapshotObject{"kind": "SUPPORT", "level": 1}, snapshotObject{"kind": "SUPPORT", "level": 1}}
			in := snapshotObject{"mode": "APPLY", "method": tc.method, "expectedProcessId": 7, "expectedCount": 6, "tabIndex": 3, "modifier": "WIN_AS_CTRL", "gems": gems}
			targets := []int{0, 34, 59}
			if tc.method == "POSITIONED" {
				for i, dst := range targets {
					g := gems[i].(snapshotObject)
					g["inventoryRow"] = dst/12 + 1
					g["inventoryColumn"] = dst%12 + 1
				}
			}
			g := gems[2].(snapshotObject)
			switch tc.fault {
			case "preview":
				in["mode"] = "PREVIEW"
			case "wrong-destination":
				g["inventoryColumn"] = 3
			case "duplicate":
				g["inventoryRow"], g["inventoryColumn"] = 1, 1
			case "conflict":
				g["inventoryRow"], g["inventoryColumn"] = 5, 2
			case "missing-row":
				delete(g, "inventoryRow")
			case "mixed":
				delete(g, "inventoryRow")
				delete(g, "inventoryColumn")
			case "bad-column":
				g["inventoryColumn"] = 13
			case "bad-row":
				g["inventoryRow"] = 0
			}
			rep := &fixtureReporter{}
			raw, err := (Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}).Run(ctx, pkg, in, u, rep)
			if tc.code != "" {
				if err == nil || !strings.Contains(err.Error(), tc.code) {
					t.Fatalf("want %s, got %v", tc.code, err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if u.picks+u.shortcuts != tc.clicks || u.bag[49] != "keep" || u.deposits != 0 || tc.method == "QUICK" && (u.picks+u.places+u.previews != 0) || tc.method == "POSITIONED" && u.shortcuts != 0 {
				t.Fatalf("unexpected route (%d picks, %d quick clicks, %d placements)", u.picks, u.shortcuts, u.places)
			}
			if tc.code != "" {
				return
			}
			var result struct {
				Method, Result           string
				Items                    []struct{ InventoryRow, InventoryColumn int }
				Verified, RemainingCount int
			}
			if json.Unmarshal(raw, &result) != nil || result.Method != tc.method || len(result.Items) != 3 || result.Verified != tc.clicks || result.RemainingCount != 6-tc.clicks {
				t.Fatalf("bad method output %s", raw)
			}
			if tc.method == "QUICK" {
				targets = []int{39, 23, 0}
			}
			for i, item := range result.Items {
				if tc.fault == "preview" && tc.method == "QUICK" {
					if item.InventoryRow != 0 || item.InventoryColumn != 0 {
						t.Fatal("predicted a quick destination")
					}
					continue
				}
				dst := (item.InventoryRow-1)*12 + item.InventoryColumn - 1
				if dst != targets[i] || tc.fault != "preview" && u.bag[dst] != []string{"a5", "b1", "b1"}[i] {
					t.Fatalf("unverified destination %d in %s", dst, raw)
				}
			}
		})
	}
}

func TestPoE2WrappedGemBindings(t *testing.T) {
	_, _, inputs := gemWorkflow(t, "withdraw-gems")
	for row := 1; row < 7; row++ {
		y := 322 + row*107 - 43
		for col := 0; col < 12; col++ {
			x := 72 + 64*col
			for _, name := range []string{"stash-move", "stash-copy", "gem-quick-click", "gem-pick"} {
				point := snapshotObject{"expectedProcessId": 7, "x": x, "y": y}
				switch name {
				case "gem-pick":
					point["x"], point["y"] = (x*3+2)/4, (y*3+2)/4
				case "stash-copy", "gem-quick-click":
					point["modifier"] = "WIN_AS_CTRL"
				}
				binding := inputs["poe2/"+name]
				if err := binding.ValidateInput(point); err != nil {
					t.Fatal(name, point, err)
				}
				point["y"] = point["y"].(int) + 1
				if binding.ValidateInput(point) == nil {
					t.Fatal(name, "accepted off-centre", point)
				}
			}
		}
	}
}

func TestPoE2WrappedGemTransfer(t *testing.T) {
	pkg, placement, validators := gemWorkflow(t, "withdraw-gems")
	scan, _, _ := gemWorkflow(t, "stash-scan")
	for _, tc := range []struct {
		name, method, fault, code string
		supports, clicks          int
	}{
		{"full-batch", "QUICK", "", "", 17, 5},
		{"empty-leading-group", "QUICK", "", "", 17, 5},
		{"collapse", "QUICK", "", "", 13, 5},
		{"collapse-positioned", "POSITIONED", "", "", 13, 5},
		{"preview", "QUICK", "preview", "", 17, 0},
		{"changed-rails", "QUICK", "moved-rail", "occupancy", 17, 0},
		{"mismatch", "QUICK", "count", "COUNT_MISMATCH", 17, 0},
		{"wrong-row", "QUICK", "bad-center", "SOURCE_GEOMETRY", 17, 0},
		{"cancel", "QUICK", "cancel-hover", "cancel", 17, 0},
		{"additional-removal", "QUICK", "removed-extra", "STASH_DELTA", 17, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			group := strings.Fields(strings.Repeat("b1 ", 6) + strings.Repeat("b2 ", tc.supports-6))
			// Six groups, seven rows. The first group can remain in place
			// after the batch, or disappear and shift the entire grid up.
			rows := [][]string{
				{"a6", "a6", "a6", "a6", "a6", "c6"}, {"c5", "a5"},
				{"a4", "a4", "a4"}, {"a3", "a3", "a3", "a3"}, {"a2"}, group,
			}
			wantGroups := 6
			if tc.name == "empty-leading-group" {
				rows[0] = []string{"a6", "a6", "c6"}
				wantGroups--
			}
			count := 0
			for _, row := range rows {
				count += len(row)
			}
			u := &gemUI{placement: placement, scan: scan, fault: tc.fault, cancel: cancel, now: time.Now(), inputs: validators, rows: rows}
			u.bag[49] = "keep"
			gems := []any{
				snapshotObject{"kind": "SKILL", "level": 6}, snapshotObject{"kind": "SKILL", "level": 6},
				snapshotObject{"kind": "SPIRIT", "level": 6}, snapshotObject{"kind": "SUPPORT", "level": 1},
				snapshotObject{"kind": "SUPPORT", "level": 2},
			}
			if tc.method == "POSITIONED" {
				for i, g := range gems {
					g.(snapshotObject)["inventoryRow"] = 2
					g.(snapshotObject)["inventoryColumn"] = i + 1
				}
			}
			in := snapshotObject{"method": tc.method, "gems": gems, "mode": "APPLY", "tabIndex": 3, "expectedProcessId": 7, "expectedCount": count, "modifier": "WIN_AS_CTRL"}
			if tc.fault == "count" {
				in["expectedCount"] = count + 1
			}
			if tc.fault == "preview" {
				in["mode"] = "PREVIEW"
			}
			rep := &fixtureReporter{}
			raw, err := (Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}).Run(ctx, pkg, in, u, rep)
			if tc.code != "" {
				if err == nil || !strings.Contains(err.Error(), tc.code) {
					t.Fatalf("want %s got %v", tc.code, err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if u.shortcuts+u.picks != tc.clicks || u.bag[49] != "keep" || u.cursor != "" {
				t.Fatalf("unexpected clicks or mutation: %d/%d", u.shortcuts, u.picks)
			}
			if tc.code != "" {
				return
			}
			var result struct {
				Result                                 string
				Verified, InitialCount, RemainingCount int
				Items                                  []struct{ SourceRow, SourceColumn, InventoryRow, InventoryColumn int }
			}
			if json.Unmarshal(raw, &result) != nil || result.Verified != tc.clicks || result.InitialCount != count || result.RemainingCount != count-tc.clicks || len(result.Items) != 5 ||
				result.Items[4].SourceRow != 7 || result.Items[4].SourceColumn != tc.supports-12 {
				t.Fatalf("bad result %s", raw)
			}
			if tc.clicks == 0 {
				if result.Result != "PLANNED" {
					t.Fatal("preview mutated")
				}
				return
			}
			if result.Result != "VERIFIED" || len(u.rows) != wantGroups || len(u.rows[wantGroups-1]) != tc.supports-2 {
				t.Fatal("incorrect group compaction")
			}
			if tc.name == "full-batch" {
				want := [][2]int{{1, 5}, {1, 4}, {1, 6}, {6, 6}, {7, 5}}
				if result.InitialCount != 33 || result.RemainingCount != 28 {
					t.Fatal("incorrect count across two support rows")
				}
				for i, item := range result.Items {
					if [2]int{item.SourceRow, item.SourceColumn} != want[i] {
						t.Fatal("unexpected gem reservation", item)
					}
				}
			}
			for i, want := range []string{"a6", "a6", "c6", "b1", "b2"} {
				v := result.Items[i]
				if u.bag[(v.InventoryRow-1)*12+v.InventoryColumn-1] != want {
					t.Fatal("wrong gem", i)
				}
			}
		})
	}
}

func TestPoE2ReturnOneGem(t *testing.T) {
	pkg, placement, validators := gemWorkflow(t, "return-gem")
	for _, tc := range []struct {
		fault, code string
		clicks      int
	}{
		{"clears-after", "", 1}, {"ok", "", 1}, {"preview", "", 0}, {"empty", "EMPTY_SOURCE", 0}, {"no-group", "NO_MATCHING_GROUP_SPACE", 0}, {"group-full", "NO_MATCHING_GROUP_SPACE", 0},
		{"identity", "SOURCE_CHANGED", 0}, {"pid", "PID_CHANGED", 0}, {"tab", "WRONG_TAB", 0}, {"partial", "COUNT_MISMATCH", 0},
		{"stale", "STALE_SWEEP", 0}, {"ambiguous", "UNCERTAIN_INVENTORY", 0}, {"bad-level", "schema", 0}, {"bad-col", "schema", 0},
		{"cancel-quick", "cancel", 1}, {"modifier", "Ctrl inactive", 1}, {"ignored", "BAG_DELTA", 1}, {"extra", "BAG_DELTA", 1},
		{"lost", "COUNT_MISMATCH", 1}, {"wrong-gem", "STASH_DELTA", 1}, {"substitution", "STASH_DELTA", 1},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			u := &gemUI{placement: placement, fault: tc.fault, cancel: cancel, now: time.Now(), inputs: validators, rows: [][]string{{"a5"}, {"c4", "a4"}, {"b1", "b1", "b2"}}}
			u.bag[23] = "b1"
			u.bag[49] = "keep"
			in := snapshotObject{"mode": "APPLY", "expectedProcessId": 7, "expectedCount": 6, "tabIndex": 3, "modifier": "WIN_AS_CTRL", "kind": "SUPPORT", "level": 1, "inventoryRow": 2, "inventoryColumn": 12}
			switch tc.fault {
			case "preview":
				in["mode"] = "PREVIEW"
			case "empty":
				u.bag[23] = ""
			case "no-group":
				in["level"] = 3
			case "group-full":
				for len(u.rows[2]) < 12 {
					u.rows[2] = append(u.rows[2], "b1")
				}
				in["expectedCount"] = 15
			case "bad-level":
				in["level"] = 6
			case "bad-col":
				in["inventoryColumn"] = 0
			}
			raw, err := (Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}).Run(ctx, pkg, in, u, &fixtureReporter{})
			if tc.code != "" {
				if err == nil || !strings.Contains(err.Error(), tc.code) {
					t.Fatalf("want %s, got %v", tc.code, err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if tc.fault == "clears-after" && (u.uncertainReads != 2 || u.bag[23] != "") {
				t.Fatal("return not re-observed after deposit")
			}
			if u.shortcuts != tc.clicks || u.picks+u.places != 0 || u.deposits > 1 || tc.fault != "extra" && u.bag[49] != "keep" {
				t.Fatalf("unexpected mutation, clicks %d", u.shortcuts)
			}
			if tc.code != "" {
				return
			}
			var result struct {
				Result                                                  string
				InitialCount, FinalCount, InventoryRow, InventoryColumn int
			}
			if json.Unmarshal(raw, &result) != nil || result.InitialCount != 6 || result.FinalCount != 6+tc.clicks || result.InventoryRow != 2 || result.InventoryColumn != 12 || tc.fault == "preview" && (result.Result != "PLANNED" || u.bag[23] != "b1") || tc.fault == "ok" && (result.Result != "VERIFIED" || u.bag[23] != "") {
				t.Fatalf("bad return %s", raw)
			}
		})
	}
}
