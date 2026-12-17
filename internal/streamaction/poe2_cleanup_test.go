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
	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

type cleanupPackages struct {
	main    *Package
	copy    *inputaction.Package
	move    map[string]*pointeraction.Package
	observe map[string]*scriptpackage.Package
}

func loadCleanup(t *testing.T) *cleanupPackages {
	t.Helper()
	dir, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	p := &cleanupPackages{move: map[string]*pointeraction.Package{}, observe: map[string]*scriptpackage.Package{}}
	var err error
	p.main, err = Load(filepath.Join(dir, "stash-cleanup"))
	if err != nil {
		t.Fatal(err)
	}
	p.copy, err = inputaction.Load(filepath.Join(dir, "gear-copy"))
	if err != nil {
		t.Fatal(err)
	}
	if p.copy.ValidateExposure(false) == nil || p.copy.ValidateExposure(true) != nil {
		t.Fatal("public copy")
	}
	for _, name := range []string{"stash-move", "inventory-move", "cleanup-quick-click"} {
		p.move["poe2/"+name], err = pointeraction.Load(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"snapshot-panel", "stash-grid", "inventory-grid", "stash-footprint"} {
		p.observe["poe2/"+name], err = scriptpackage.Load(filepath.Join(dir, name), "poe2/"+name)
		if err != nil {
			t.Fatal(err)
		}
	}
	return p
}

// The cleanup action cannot infer a destination from a successful
// click. Model the backpack and stash as independently observed boards.
type cleanupUI struct {
	*cleanupPackages
	fault                                                          string
	layout                                                         string
	n, pitch, clock, x, y, clicks, copies, probes, grids, bagReads int
	now                                                            time.Time
	cancel                                                         context.CancelFunc
	bag                                                            [60]int
	items                                                          []cleanupPiece
}
type cleanupPiece struct {
	row, col, w, h, destination int
	gone                        bool
}

func cleanupFixture(p *cleanupPackages, layout, fault string, cancel context.CancelFunc) *cleanupUI {
	u := &cleanupUI{cleanupPackages: p, layout: layout, n: 12, pitch: 70, fault: fault, cancel: cancel, now: time.Now()}
	if layout == "QUAD" {
		u.n, u.pitch = 24, 35
	}
	u.bag[0] = 9
	// One rectangle straddles the quad midpoint. The second occupies
	// the last corner. Identical names must not merge these two items.
	u.items = []cleanupPiece{{u.n / 2, 2, 2, 4, 17, false}, {u.n - 1, u.n - 1, 2, 2, 9, false}}
	if strings.HasPrefix(fault, "belt-") {
		u.items = []cleanupPiece{{2, 1, 1, 2, 14, false}, {4, 1, 1, 1, 8, false}}
		if fault == "belt-shape" {
			u.items[1].h = 2
		}
	}
	if fault == "empty" {
		u.items = nil
	}
	if fault == "fragmented" {
		for i := 0; i < 60; i += 2 {
			u.bag[i] = 9
		}
	}
	return u
}

func (u *cleanupUI) stamp() string {
	if u.fault != "stale" {
		u.clock++
	}
	return time.Unix(int64(u.clock+100), 0).UTC().Format(time.RFC3339)
}

func (u *cleanupUI) cell(r, c int) int {
	for j, q := range u.items {
		if !q.gone && r >= q.row && r < q.row+q.h && c >= q.col && c < q.col+q.w {
			return j + 1
		}
	}
	return 0
}

func (u *cleanupUI) underCursor() int {
	if u.x >= 1700 {
		return u.bag[(u.y-823)/70*12+(u.x-1731)/70]
	}
	return u.cell(1+(u.y-168)/u.pitch, 1+(u.x-23)/u.pitch)
}

func cleanupHash(index int) string { return fmt.Sprintf("%064x", index) }

func (u *cleanupUI) beltCopy(j int) snapshotObject {
	fields := []any{"護符", "中", "測試護符"}
	props := []any{"持續 5 秒", "每次使用會從 30 充能次數中消耗 10 次", "目前有 0 充能次數", "+20%冰冷抗性"}
	sections := []any{[]any{}, props, []any{"需求: 等級 4"}, []any{"物品等級: 12"},
		[]any{"{ 固定詞綴 }", "測試觸發"}, []any{"達成特定條件時會自動使用。"}}
	if j == 1 {
		resource := "生命"
		if u.fault == "belt-mana" {
			resource = "魔力"
		}
		fields = []any{resource + "藥劑", "中", "優質" + resource + "藥劑"}
		props[0] = "3 秒內恢復 80 " + resource
		sections = []any{[]any{}, props[:3], []any{"物品等級: 3"}, []any{"右鍵點擊以喝下藥劑。"}}
		if u.fault == "belt-quality" || (u.fault == "belt-recheck" && u.copies == 3) {
			sections[1] = append([]any{"品質: +14% (augmented)"}, props[:3]...)
		}
	} else {
		switch u.fault {
		case "belt-magic":
			fields[1] = "魔法"
		case "belt-rare":
			fields[1] = "稀有"
		case "belt-unknown-quality":
			props[3] = "品質：?"
		case "belt-socket":
			props[3] = "Sockets: S"
		case "belt-mod":
			sections = append(sections, []any{"未知詞綴"})
		case "belt-price":
			sections = append(sections, []any{"Note: test"})
		case "belt-truncated":
			sections = sections[:4]
		case "belt-class":
			fields[0] = "腰帶"
		}
	}
	return snapshotObject{"status": "FRESH", "fields": fields, "sections": sections, "fingerprint": cleanupHash(j)}
}

func (u *cleanupUI) readGear() snapshotObject {
	u.copies++
	j := u.underCursor()
	if strings.HasPrefix(u.fault, "belt-") {
		return u.beltCopy(j)
	}
	if u.fault == "no-update" {
		return snapshotObject{"status": "NO_UPDATE"}
	}
	fields := []any{"手套", "稀有", "同名測試"}
	sections := []any{[]any{"手套基底"}, []any{"品質: +5%", "插槽: S"}, []any{"物品等級: 12"}, []any{fmt.Sprintf("+%d 點閃避值", j)}}
	switch u.fault {
	case "protected":
		fields[1] = "傳奇"
	case "material":
		fields[0] = "可堆疊通貨"
	case "unidentified":
		sections = append(sections, []any{"未鑑定"})
	case "price":
		sections = append(sections, []any{"Note: ~price 1 exalted"})
	case "socketed":
		sections = append(sections, []any{"Adds damage (rune)"})
	case "missing-level":
		sections = sections[:2]
	case "later-stale":
		if j == 2 {
			j = 3
		}
	case "source-changed":
		if u.copies == 3 {
			j = 3
		}
	case "after-one":
		if u.clicks == 1 && u.x < 1700 {
			j = 3
		}
	case "wrong-destination":
		if u.x >= 1700 {
			j = 3
		}
	case "slow":
		u.now = u.now.Add(2 * time.Second)
	}
	return snapshotObject{"status": "FRESH", "fields": fields, "sections": sections, "fingerprint": cleanupHash(j)}
}

func (u *cleanupUI) grid(bottom bool) []any {
	if !bottom {
		u.grids++
	}
	start := 1
	if bottom {
		start += 12
	}
	cells := make([]any, 0, 12*u.n)
	for r := start; r < start+12; r++ {
		for c := 1; c <= u.n; c++ {
			status := "EMPTY"
			if u.cell(r, c) != 0 {
				status = "OCCUPIED"
				if r == u.n/2+1 && c == 2 {
					status = "UNKNOWN"
				}
			}
			if r == 1 && c == 1 && (u.fault == "board" && u.grids > 1 || u.fault == "extra-removal" && u.clicks > 0) {
				status = "OCCUPIED"
			}
			x := 23 + u.pitch/2 + (c-1)*u.pitch
			if u.fault == "geometry" && c == 1 {
				x++
			}
			cells = append(cells, snapshotObject{"row": r, "column": c, "state": status, "x": x, "y": 168 + (u.pitch+1)/2 + (r-1)*u.pitch})
		}
	}
	return cells
}

func (u *cleanupUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if pkg := u.observe[id]; pkg != nil {
		if err := pkg.ValidateInputs(in); err != nil {
			return nil, err
		}
	} else {
		if in["expectedProcessId"] != int64(7) {
			return nil, errors.New("unbound cursor")
		}
		var err error
		if id == "poe2/gear-copy" {
			err = u.copy.ValidateInput(in)
		} else if pkg := u.move[id]; pkg != nil {
			err = pkg.ValidateInput(in)
		} else {
			return nil, fmt.Errorf("unexpected action %s", id)
		}
		if err != nil {
			return nil, err
		}
		if id == "poe2/gear-copy" || id == "poe2/cleanup-quick-click" {
			if in["modifier"] != "WIN_AS_CTRL" || in["x"] != int64(u.x) || in["y"] != int64(u.y) || u.underCursor() == 0 {
				return nil, errors.New("cursor mismatch")
			}
		}
	}
	stamp := u.stamp()
	out := snapshotObject{"processId": 7, "capturedAt": stamp}
	switch id {
	case "poe2/snapshot-panel":
		out["inputMode"] = "KEYBOARD"
		out["panel"], out["selected"], out["tabCount"], out["section"], out["layout"] = "STASH", 2, 5, 0, u.layout
		if u.fault == "tab" {
			out["selected"] = 1
		}
		if u.fault == "tab-count" && u.grids > 0 {
			out["tabCount"] = 4
		}
		if u.fault == "post-tab" && u.clicks > 0 {
			out["selected"] = 1
		}
		if u.fault == "layout" {
			out["layout"] = "CURRENCY"
		}
	case "poe2/stash-grid":
		out = snapshotObject{"processId": 7, "source": "resident-wgc", "times": []any{stamp}, "cells": u.grid(in["layout"] == "QUAD_BOTTOM")}
		if u.fault == "pid" {
			out["processId"] = 8
		}
	case "poe2/inventory-grid":
		u.bagReads++
		times := []any{stamp}
		for i := 0; i < 5; i++ {
			times = append(times, u.stamp())
		}
		if u.fault == "stale-row" {
			times[3] = times[2]
		}
		cells := make([]any, 60)
		for i, v := range u.bag {
			cells[i] = "EMPTY"
			if v != 0 {
				cells[i] = "OCCUPIED"
			}
		}
		if u.fault == "uncertain" || (u.fault == "pending" && u.clicks > 0) {
			cells[58] = "UNKNOWN"
		}
		if u.fault == "bag-changed" && u.bagReads >= 4 {
			cells[59] = "OCCUPIED"
		}
		out = snapshotObject{"processId": 7, "source": "resident-wgc", "times": times, "cells": cells}
	case "poe2/stash-move", "poe2/inventory-move":
		u.x, u.y = int(in["x"].(int64)), int(in["y"].(int64))
	case "poe2/stash-footprint":
		if in["checkOrigin"] != true || in["layout"] != u.layout {
			return nil, errors.New("origin must be checked")
		}
		u.probes++
		j := u.underCursor()
		if j == 0 {
			return nil, errors.New("empty hover")
		}
		q := u.items[j-1]
		out["width"], out["height"] = q.w, q.h
		if u.fault == "extent" || u.fault == "settle" && u.probes == 1 || int64(q.row) != in["row"] || int64(q.col) != in["column"] {
			out["width"], out["height"] = 0, 0
		}
	case "poe2/gear-copy":
		if u.fault == "cancel-hover" {
			u.cancel()
			return nil, ctx.Err()
		}
		out = u.readGear()
		if err := u.copy.ValidateOutput(out); err != nil {
			return nil, err
		}
	case "poe2/cleanup-quick-click":
		u.clicks++
		if u.fault == "cancel-click" {
			u.cancel()
			return nil, ctx.Err()
		}
		if u.fault == "ignored" {
			break
		}
		j := u.underCursor()
		q := &u.items[j-1]
		q.gone = true
		if u.fault == "no-delivery" {
			break
		}
		for r := 0; r < q.h; r++ {
			for c := 0; c < q.w; c++ {
				u.bag[q.destination+r*12+c] = j
			}
		}
		if u.fault == "bad-shape" {
			u.bag[q.destination], u.bag[59] = 0, j
		}
		if u.fault == "overwrote" {
			u.bag[0] = 0
		}
	default:
		return nil, errors.New("unexpected primitive")
	}
	if pkg := u.observe[id]; pkg != nil {
		if err := pkg.ValidateOutput(out); err != nil {
			return nil, fmt.Errorf("%s: %w", id, err)
		}
	}
	return json.Marshal(out)
}

func (u *cleanupUI) inputs(withdraw bool) snapshotObject {
	in := snapshotObject{"expectedProcessId": 7, "mode": "REVIEW", "layout": u.layout, "tabIndex": 2, "modifier": "WIN_AS_CTRL"}
	if !withdraw {
		return in
	}
	in["mode"], in["confirmation"], in["tabCount"] = "WITHDRAW", "WITHDRAW_TO_BACKPACK_ONLY", 5
	in["reviewInvocationId"], in["reviewedAt"] = "act_example", "1970-01-01T00:00:01Z"
	items := []any{}
	for i, p := range u.items {
		decision := "SALVAGE"
		if strings.HasPrefix(u.fault, "belt-") && u.fault != "belt-salvage" {
			decision = "SELL"
		}
		items = append(items, snapshotObject{"row": p.row, "column": p.col, "width": p.w, "height": p.h, "fingerprint": cleanupHash(i + 1), "decision": decision})
	}
	switch u.fault {
	case "approval":
		delete(in, "confirmation")
	case "unreviewed":
		delete(in, "reviewInvocationId")
	case "duplicate":
		items[1] = items[0]
	case "overlap":
		items[1].(snapshotObject)["row"] = u.n/2 + 1
		items[1].(snapshotObject)["column"] = 3
	case "bounds":
		items[1].(snapshotObject)["row"] = u.n
	case "forged-hash":
		items[1].(snapshotObject)["fingerprint"] = "*"
	case "keep":
		items[1].(snapshotObject)["decision"] = "KEEP"
	case "empty-list":
		items = nil
	case "future-review":
		in["reviewedAt"] = "2026-12-01T00:00:00Z"
	}
	in["items"] = items
	return in
}

func (u *cleanupUI) run(ctx context.Context, withdraw bool) (json.RawMessage, *fixtureReporter, error) {
	rep := &fixtureReporter{}
	out, err := (Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}).Run(ctx, u.main, u.inputs(withdraw), u, rep)
	return out, rep, err
}

func TestPoE2CleanupReview(t *testing.T) {
	p := loadCleanup(t)
	for _, layout := range []string{"NORMAL", "QUAD"} {
		for _, tc := range []struct {
			issue, result, restriction string
			copies                     int
		}{
			{"ok", "COMPLETE", "NONE", 2}, {"settle", "COMPLETE", "NONE", 2},
			{"empty", "COMPLETE", "", 0}, {"extent", "PARTIAL", "", 0}, {"no-update", "PARTIAL", "", 2},
			{"protected", "COMPLETE", "RARITY", 2}, {"unidentified", "COMPLETE", "STATUS", 2},
			{"material", "COMPLETE", "CLASS", 2}, {"price", "COMPLETE", "STATUS", 2},
			{"missing-level", "COMPLETE", "FORMAT", 2}, {"socketed", "COMPLETE", "STATUS", 2},
		} {
			t.Run(layout+"/"+tc.issue, func(t *testing.T) {
				u := cleanupFixture(p, layout, tc.issue, nil)
				out, rep, err := u.run(context.Background(), false)
				if err != nil {
					t.Fatal(err)
				}
				var result struct {
					Result            string
					Items, Unresolved []snapshotObject
				}
				if err := json.Unmarshal(out, &result); err != nil {
					t.Fatal(err)
				}
				if result.Result != tc.result || u.copies != tc.copies || u.clicks != 0 || u.bagReads != 0 || u.grids != 2 || u.x != 440 {
					t.Fatal(string(out), u)
				}
				if tc.issue == "settle" && u.probes != 3 {
					t.Fatal("wrong probe count")
				}
				if tc.result == "PARTIAL" && len(result.Unresolved) == 0 {
					t.Fatal("lost unresolved position")
				}
				if tc.restriction != "" {
					if len(result.Items) != 2 || result.Items[0]["fingerprint"] == result.Items[1]["fingerprint"] || result.Items[0]["name"] != result.Items[1]["name"] {
						t.Fatal("merged contents", string(out))
					}
					for _, v := range result.Items {
						if v["restriction"] != tc.restriction {
							t.Fatal(v)
						}
					}
				}
				for _, payload := range rep.payloads {
					if strings.Contains(string(payload), "同名測試") || strings.Contains(string(payload), "fingerprint") {
						t.Fatal("content in progress event")
					}
				}
			})
		}
	}
}

func TestPoE2CleanupBeltReview(t *testing.T) {
	p := loadCleanup(t)
	for _, tc := range []struct{ issue, flask, charm string }{
		{"belt-life", "NONE", "NONE"}, {"belt-mana", "NONE", "NONE"},
		{"belt-quality", "STATUS", "NONE"}, {"belt-unknown-quality", "NONE", "STATUS"},
		{"belt-magic", "NONE", "RARITY"}, {"belt-rare", "NONE", "RARITY"},
		{"belt-socket", "NONE", "STATUS"}, {"belt-price", "NONE", "STATUS"},
		{"belt-shape", "NONE", "FORMAT"}, {"belt-truncated", "NONE", "FORMAT"},
		{"belt-mod", "NONE", "FORMAT"}, {"belt-class", "NONE", "CLASS"},
	} {
		t.Run(tc.issue, func(t *testing.T) {
			u := cleanupFixture(p, "NORMAL", tc.issue, nil)
			out, _, err := u.run(context.Background(), false)
			if err != nil {
				t.Fatal(err)
			}
			var report struct{ Items []snapshotObject }
			if err := json.Unmarshal(out, &report); err != nil || len(report.Items) != 2 ||
				report.Items[0]["restriction"] != tc.flask || report.Items[1]["restriction"] != tc.charm || u.clicks != 0 {
				t.Fatal(err, string(out))
			}
		})
	}
}

func TestPoE2CleanupWithdraw(t *testing.T) {
	p := loadCleanup(t)
	for _, tc := range []struct {
		issue, code      string
		clicks, verified int
	}{
		{"ok", "", 2, 2}, {"quad", "", 2, 2}, {"approval", "schema", 0, 0}, {"unreviewed", "schema", 0, 0},
		{"belt-life", "", 2, 2}, {"belt-mana", "", 2, 2},
		{"belt-salvage", "PROTECTED", 0, 0}, {"belt-magic", "PROTECTED", 0, 0},
		{"belt-quality", "PROTECTED", 0, 0}, {"belt-unknown-quality", "PROTECTED", 0, 0},
		{"belt-mod", "PROTECTED", 0, 0}, {"belt-recheck", "PROTECTED", 0, 0},
		{"belt-shape", "PROTECTED", 0, 0}, {"belt-price", "PROTECTED", 0, 0},
		{"forged-hash", "schema", 0, 0}, {"keep", "schema", 0, 0}, {"empty-list", "schema", 0, 0},
		{"future-review", "STALE_FRAME", 0, 0}, {"overlap", "FOOTPRINT_CONFLICT", 0, 0},
		{"duplicate", "FOOTPRINT_CONFLICT", 0, 0}, {"bounds", "OUTSIDE_GRID", 0, 0},
		{"tab", "WRONG_TAB", 0, 0}, {"tab-count", "TABS_CHANGED", 0, 0}, {"layout", "WRONG_TAB", 0, 0},
		{"pid", "PID_CHANGED", 0, 0}, {"stale", "STALE_FRAME", 0, 0}, {"stale-row", "STALE_FRAME", 0, 0},
		{"geometry", "GRID_GEOMETRY", 0, 0}, {"fragmented", "NO_SPACE", 0, 0}, {"uncertain", "BAG_UNCERTAIN", 0, 0},
		{"no-update", "SOURCE_CHANGED", 0, 0}, {"extent", "SOURCE_CHANGED", 0, 0}, {"later-stale", "SOURCE_CHANGED", 0, 0},
		{"source-changed", "SOURCE_CHANGED", 0, 0}, {"slow", "SOURCE_EXPIRED", 0, 0},
		{"protected", "PROTECTED", 0, 0}, {"unidentified", "PROTECTED", 0, 0}, {"material", "PROTECTED", 0, 0},
		{"price", "PROTECTED", 0, 0}, {"missing-level", "PROTECTED", 0, 0}, {"socketed", "PROTECTED", 0, 0},
		{"board", "BOARD_CHANGED", 0, 0}, {"cancel-hover", "cancel", 0, 0}, {"cancel-click", "cancel", 1, 0},
		{"ignored", "STASH_DELTA", 1, 0}, {"extra-removal", "STASH_DELTA", 1, 0},
		{"no-delivery", "BAG_DELTA", 1, 0}, {"bad-shape", "BAG_SHAPE", 1, 0}, {"overwrote", "BAG_DELTA", 1, 0},
		{"post-tab", "WRONG_TAB", 1, 0}, {"wrong-destination", "DESTINATION_MISMATCH", 1, 0},
		{"bag-changed", "BOARD_CHANGED", 1, 0}, {"after-one", "SOURCE_CHANGED", 1, 1},
	} {
		t.Run(tc.issue, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			layout := "NORMAL"
			if tc.issue == "quad" {
				layout = "QUAD"
			}
			u := cleanupFixture(p, layout, tc.issue, cancel)
			out, rep, err := u.run(ctx, true)
			if tc.code != "" {
				if err == nil || !strings.Contains(err.Error(), tc.code) || out != nil {
					t.Fatalf("expected %s got %v", tc.code, err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			done := 0
			for _, ev := range rep.payloads {
				if strings.Contains(string(ev), "ITEM_VERIFIED") {
					done++
				}
			}
			if u.clicks != tc.clicks || done != tc.verified {
				t.Fatal(u.clicks, done, err)
			}
			if tc.issue == "cancel-hover" && u.x != 440 || tc.issue == "cancel-click" && u.x == 440 {
				t.Fatal("incorrect cancellation compensation")
			}
			if tc.code != "" {
				return
			}
			var report struct {
				Result   string
				Verified int
				Items    []snapshotObject
			}
			if err := json.Unmarshal(out, &report); err != nil {
				t.Fatal(err)
			}
			if report.Result != "VERIFIED" || report.Verified != 2 || u.copies != 6 || len(report.Items) != 2 || u.bag[0] != 9 {
				t.Fatal(string(out))
			}
			for i, q := range u.items {
				if !q.gone || report.Items[i]["inventoryRow"] != float64(q.destination/12+1) || report.Items[i]["inventoryColumn"] != float64(q.destination%12+1) {
					t.Fatal("guessed destination")
				}
			}
		})
	}
}

func TestPoE2CleanupNarrowPoints(t *testing.T) {
	p := loadCleanup(t)
	for _, v := range []struct {
		x, y        int
		copy, click bool
	}{
		{58, 203, true, true}, {845, 991, true, true}, {40, 203, false, false}, {1731, 823, true, false},
		{2503, 1103, true, false}, {72, 322, false, false}, {440, 1136, false, false}, {1715, 911, false, false},
	} {
		in := snapshotObject{"x": v.x, "y": v.y, "expectedProcessId": 7, "modifier": "CTRL"}
		if (p.copy.ValidateInput(in) == nil) != v.copy || (p.move["poe2/cleanup-quick-click"].ValidateInput(in) == nil) != v.click {
			t.Fatal(v)
		}
	}
}

func TestPoE2CheckItem(t *testing.T) {
	p := loadCleanup(t)
	path, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/check-item")
	pkg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		side, fault, want string
		row, col          int
	}{
		{"STASH", "", "MATCH", 6, 2}, {"STASH", "", "EMPTY", 1, 1}, {"STASH", "tab", "CHECK_ITEM_PAGE", 6, 2},
		{"BACKPACK", "", "MATCH", 1, 2}, {"BACKPACK", "different", "DIFFERENT", 1, 2}, {"BACKPACK", "no-update", "UNRESOLVED", 1, 2},
	} {
		u := cleanupFixture(p, "NORMAL", tc.fault, nil)
		u.bag[1] = 1
		fp := cleanupHash(1)
		if tc.fault == "different" {
			fp = cleanupHash(2)
		}
		in := snapshotObject{"expectedProcessId": 7, "tabCount": 5, "tabIndex": 2, "layout": "NORMAL", "side": tc.side, "row": tc.row, "column": tc.col, "fingerprint": fp, "modifier": "WIN_AS_CTRL"}
		out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, u, &fixtureReporter{})
		if u.clicks != 0 || !strings.Contains(fmt.Sprint(string(out), err), tc.want) {
			t.Fatal(tc, string(out), err)
		}
	}
}

func TestPoE2CleanupProgress(t *testing.T) {
	p := loadCleanup(t)
	for _, tc := range []struct {
		name, phase string
		clicks      int
	}{{"uncertain", "BAG_PRECLICK", 0}, {"pending", "BAG_PENDING", 1}, {"ok", "ITEM_VERIFIED", 2}, {"protected", "CLEANUP_PROTECTED", 0}} {
		u := cleanupFixture(p, "NORMAL", tc.name, nil)
		in := u.inputs(true)
		for _, item := range in["items"].([]any) {
			item.(snapshotObject)["decision"] = "BACKPACK"
		}
		rep := &fixtureReporter{}
		out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), u.main, in, u, rep)
		if !strings.Contains(fmt.Sprintf("%s %v", rep.payloads, err), tc.phase) || u.clicks != tc.clicks || (tc.name == "ok") != (err == nil) {
			t.Fatal(tc, err, string(out))
		}
		if strings.HasPrefix(tc.phase, "BAG_") && !strings.Contains(err.Error(), "R5C11") {
			t.Fatal(err)
		}
	}
}
