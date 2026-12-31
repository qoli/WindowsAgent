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

	"github.com/qoli/WindowsAgent/internal/eventstream"
	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

type cleanupPackages struct {
	main    *Package
	probe   *Package
	copy    *inputaction.Package
	move    map[string]*pointeraction.Package
	observe map[string]*scriptpackage.Package
}

func loadCleanup(t *testing.T) *cleanupPackages {
	t.Helper()
	dir, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	p := &cleanupPackages{move: map[string]*pointeraction.Package{}, observe: map[string]*scriptpackage.Package{}}
	var err error
	p.main, err = Load(filepath.Join(dir, "stash-withdraw"))
	if err != nil {
		t.Fatal(err)
	}
	p.probe, err = Load(filepath.Join(dir, "probe-item-footprint"))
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
	for _, name := range []string{"stash-move", "inventory-move", "withdraw-item"} {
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

// The withdrawal action cannot infer a destination from a successful
// click. Model the backpack and stash as independently observed boards.
type cleanupUI struct {
	unknownInterior bool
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
	case "name-drift":
		if u.copies == 1 {
			fields[2] = "改名"
		}
	case "later-stale":
		if j == 2 {
			j = 3
		}
	case "source-changed":
		if u.copies == 3 {
			j = 3
		}
	case "twins":
		j = 1
	case "stale-first":
		if u.copies == 1 {
			j = 3
		}
	case "wrong-last-copy":
		if u.clicks == 2 && u.x >= 1700 && u.copies == 4 {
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
				if (u.unknownInterior || u.fault == "unknown" || u.fault == "unknown-source") && r == u.n/2+1 && c == 2 {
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
	if id == "poe2/probe-item-footprint" {
		return (Runner{Sleep: immediateSleep}).Run(ctx, u.probe, in, u, &fixtureReporter{})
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
		if id == "poe2/gear-copy" || id == "poe2/withdraw-item" {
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
		if in["compact"] == true {
			var xs, ys []any
			var codes strings.Builder
			for i, v := range out["cells"].([]any) {
				cell := v.(snapshotObject)
				if i < u.n {
					xs = append(xs, cell["x"].(int))
				}
				if i%u.n == 0 {
					ys = append(ys, cell["y"].(int))
				}
				codes.WriteByte(cell["state"].(string)[0])
			}
			delete(out, "cells")
			out["layout"], out["xs"], out["ys"], out["states"] = in["layout"], xs, ys, codes.String()
			switch u.fault {
			case "axes":
				ys[11] = ys[11].(int) + 1
			case "part":
				out["layout"] = "QUAD_BOTTOM"
			case "short":
				out["states"] = codes.String() + "E"
			}
		}
		if u.fault == "pid" {
			out["processId"] = 8
		}
	case "poe2/inventory-grid":
		u.bagReads++
		times := []any{stamp}
		if in["layout"] == "KEYBOARD_FRAME" {
			if in["expectedProcessId"] != int64(7) || in["after"] == nil {
				return nil, errors.New("expected pinned single-frame bag")
			}
			if u.fault == "stale-row" {
				times[0] = in["after"]
			}
		}
		if in["layout"] == "KEYBOARD" || u.fault == "extra-frame" {
			for len(times) < 6 {
				times = append(times, u.stamp())
			}
			if u.fault == "stale-row" {
				times[3] = times[2]
			}
		}
		cells := make([]any, 60)
		for i, v := range u.bag {
			cells[i] = "EMPTY"
			if v != 0 {
				cells[i] = "OCCUPIED"
			}
		}
		if (u.fault == "glass" || u.fault == "wrong-glass") && u.clicks > 0 {
			cells[29] = "UNKNOWN"
		}
		if u.fault == "uncertain" || (u.fault == "pending" && u.clicks > 0) {
			cells[58] = "UNKNOWN"
		}
		if (u.fault == "bag-changed" && u.bagReads >= 4) || (u.fault == "foreign-gain" && u.clicks > 0) {
			cells[59] = "OCCUPIED"
		}
		out = snapshotObject{"processId": 7, "source": "resident-wgc", "times": times, "cells": cells}
	case "poe2/stash-move", "poe2/inventory-move":
		u.x, u.y = int(in["x"].(int64)), int(in["y"].(int64))
		out["observedX"], out["observedY"] = u.x, u.y
	case "poe2/stash-footprint":
		if in["layout"] == "BACKPACK" && in["checkOrigin"] == true && in["row"] == int64(2) && in["column"] == int64(6) {
			out["width"], out["height"] = 2, 4
			if u.fault == "wrong-glass" {
				out["height"] = 3
			}
			break
		}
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
			out["width"], out["height"], out["issue"] = 0, 0, "NO_HIGHLIGHT"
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
	case "poe2/withdraw-item":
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
		if u.fault == "bad-shape" && u.clicks == 1 {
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
	items := []any{}
	for i, p := range u.items {
		items = append(items, snapshotObject{"row": p.row, "column": p.col, "width": p.w, "height": p.h, "fingerprint": cleanupHash(i + 1)})
	}
	switch u.fault {
	case "approval":
		delete(in, "confirmation")
	case "unreviewed":
		delete(in, "tabCount")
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

func TestPoE2StashReview(t *testing.T) {
	p := loadCleanup(t)
	for _, layout := range []string{"NORMAL", "QUAD"} {
		for _, tc := range []struct {
			issue, result string
			copies        int
		}{
			{"ok", "COMPLETE", 2}, {"settle", "COMPLETE", 2},
			{"empty", "COMPLETE", 0}, {"extent", "PARTIAL", 0}, {"no-update", "PARTIAL", 2},
			{"protected", "COMPLETE", 2}, {"unidentified", "COMPLETE", 2},
			{"material", "COMPLETE", 2}, {"price", "COMPLETE", 2},
			{"missing-level", "COMPLETE", 2}, {"socketed", "COMPLETE", 2},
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
				if tc.issue == "extent" && result.Unresolved[0]["footprintIssue"] != "NO_HIGHLIGHT" {
					t.Fatal(result.Unresolved)
				}
				if tc.issue == "settle" && u.probes != 3 {
					t.Fatal("wrong probe count")
				}
				if tc.result == "PARTIAL" && len(result.Unresolved) == 0 {
					t.Fatal("lost unresolved position")
				}
				if tc.copies == 2 && tc.result == "COMPLETE" {
					if len(result.Items) != 2 || result.Items[0]["fingerprint"] == result.Items[1]["fingerprint"] || result.Items[0]["name"] != result.Items[1]["name"] {
						t.Fatal("merged contents", string(out))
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

func TestPoE2StashWithdraw(t *testing.T) {
	p := loadCleanup(t)
	for _, tc := range []struct {
		issue, code      string
		clicks, verified int
	}{
		{"ok", "", 2, 2}, {"quad", "", 2, 2}, {"approval", "schema", 0, 0}, {"unreviewed", "schema", 0, 0},
		{"belt-life", "", 2, 2}, {"belt-mana", "", 2, 2},
		{"belt-salvage", "", 2, 2}, {"belt-magic", "", 2, 2},
		{"belt-quality", "", 2, 2}, {"belt-unknown-quality", "", 2, 2},
		{"belt-mod", "", 2, 2}, {"belt-recheck", "", 2, 2},
		{"belt-shape", "", 2, 2}, {"belt-price", "", 2, 2},
		{"forged-hash", "schema", 0, 0}, {"keep", "schema", 0, 0}, {"empty-list", "schema", 0, 0},
		{"future-review", "schema", 0, 0}, {"overlap", "FOOTPRINT_CONFLICT", 0, 0},
		{"duplicate", "FOOTPRINT_CONFLICT", 0, 0}, {"bounds", "OUTSIDE_GRID", 0, 0},
		{"tab", "WRONG_TAB", 0, 0}, {"tab-count", "TABS_CHANGED", 0, 0}, {"layout", "WRONG_TAB", 0, 0},
		{"pid", "PID_CHANGED", 0, 0}, {"stale", "STALE_FRAME", 0, 0}, {"stale-row", "STALE_FRAME", 0, 0}, {"extra-frame", "BAD_SWEEP", 0, 0},
		{"axes", "GRID_GEOMETRY", 0, 0}, {"part", "GRID_GEOMETRY", 0, 0}, {"short", "INCOMPLETE_GRID", 0, 0}, {"geometry", "GRID_GEOMETRY", 0, 0}, {"fragmented", "NO_SPACE", 0, 0}, {"uncertain", "BAG_UNCERTAIN", 0, 0},
		{"no-update", "reason=NO_UPDATE", 0, 0}, {"extent", "", 2, 2}, {"unknown-source", "SOURCE_UNCERTAIN", 0, 0}, {"later-stale", "SOURCE_CHANGED", 0, 0},
		{"stale-first", "phase=PREFLIGHT", 0, 0}, {"slow", "SOURCE_EXPIRED", 0, 0},
		{"protected", "", 2, 2}, {"unidentified", "", 2, 2}, {"material", "", 2, 2},
		{"price", "", 2, 2}, {"missing-level", "", 2, 2}, {"socketed", "", 2, 2},
		{"board", "BOARD_CHANGED", 0, 0}, {"cancel-hover", "cancel", 0, 0}, {"cancel-click", "cancel", 1, 0},
		{"ignored", "STASH_DELTA", 2, 0}, {"extra-removal", "STASH_DELTA", 2, 0},
		{"no-delivery", "BAG_DELTA", 2, 0}, {"bad-shape", "BAG_SHAPE", 2, 0}, {"overwrote", "BAG_DELTA", 2, 0},
		{"post-tab", "WRONG_TAB", 2, 0}, {"wrong-destination", "DESTINATION_MISMATCH", 2, 0},
		{"foreign-gain", "BAG_DELTA", 2, 0}, {"wrong-last-copy", "DESTINATION_MISMATCH", 2, 0},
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
			if report.Result != "VERIFIED" || report.Verified != 2 || u.copies != 4 || u.grids != 3 || u.bagReads != 3 || len(report.Items) != 2 || u.bag[0] != 9 {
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

func TestPoE2StashNarrowPoints(t *testing.T) {
	p := loadCleanup(t)
	for _, v := range []struct {
		x, y        int
		copy, click bool
	}{
		{58, 203, true, true}, {845, 991, true, true}, {40, 203, false, false}, {1731, 823, true, false},
		{2503, 1103, true, false}, {72, 322, false, false}, {440, 1136, false, false}, {1715, 911, false, false},
	} {
		in := snapshotObject{"x": v.x, "y": v.y, "expectedProcessId": 7, "modifier": "CTRL"}
		if (p.copy.ValidateInput(in) == nil) != v.copy || (p.move["poe2/withdraw-item"].ValidateInput(in) == nil) != v.click {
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

func TestPoE2StashProgress(t *testing.T) {
	p := loadCleanup(t)
	for _, tc := range []struct {
		name, phase string
		clicks      int
	}{{"uncertain", "BAG_PRECLICK", 0}, {"pending", "BAG_PENDING", 2}, {"ok", "ITEM_VERIFIED", 2}, {"glass", "ITEM_VERIFIED", 2}, {"wrong-glass", "WITHDRAW_DESTINATION_SHAPE", 2}, {"no-update", "WITHDRAW_SOURCE_CHANGED", 0}} {
		u := cleanupFixture(p, "NORMAL", tc.name, nil)
		in := u.inputs(true)
		rep := &fixtureReporter{}
		out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), u.main, in, u, rep)
		if !strings.Contains(fmt.Sprintf("%s %v", rep.payloads, err), tc.phase) || u.clicks != tc.clicks || (tc.name == "ok" || tc.name == "glass") != (err == nil) {
			t.Fatal(tc, err, string(out))
		}
		if strings.HasPrefix(tc.phase, "BAG_") && !strings.Contains(err.Error(), "R5C11") {
			t.Fatal(err)
		}
	}
}

func TestStashNameSelection(t *testing.T) {
	p := loadCleanup(t)
	for _, tc := range []struct {
		name             string
		quantity, clicks int
		want             string
	}{
		{"同名測試", 1, 0, "AMBIGUOUS"}, {"同名測試", 2, 2, ""}, {"不存在", 1, 0, "NOT_FOUND"},
	} {
		u := cleanupFixture(p, "NORMAL", "ok", nil)
		in := u.inputs(true)
		in["items"] = []any{snapshotObject{"itemName": tc.name, "quantity": tc.quantity}}
		_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), u.main, in, u, &fixtureReporter{})
		if u.clicks != tc.clicks || (tc.want == "") != (err == nil) || !strings.Contains(fmt.Sprint(err), tc.want) {
			t.Fatal(tc, err, u.clicks)
		}
	}
}

func TestPoE2CheckItemFootprint(t *testing.T) {
	p := loadCleanup(t)
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/check-item")
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, fault := range []string{"ok", "extent", "no-update", "different", "empty"} {
		t.Run(fault, func(t *testing.T) {
			u := cleanupFixture(p, "NORMAL", fault, nil)
			if fault != "empty" {
				u.items = []cleanupPiece{{8, 3, 1, 1, 0, false}}
			}
			fp := cleanupHash(1)
			if fault == "different" {
				fp = cleanupHash(2)
			}
			in := snapshotObject{"expectedProcessId": 7, "tabCount": 5, "tabIndex": 2, "layout": "NORMAL", "side": "STASH", "row": 8, "column": 3, "fingerprint": fp, "modifier": "WIN_AS_CTRL", "probeFootprint": true}
			raw, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, u, &fixtureReporter{})
			var result struct {
				Result    string
				Footprint snapshotObject
			}
			if err != nil || json.Unmarshal(raw, &result) != nil || u.clicks != 0 || u.grids != 2 || u.x != 440 {
				t.Fatal(err, string(raw))
			}
			if fault == "empty" {
				if result.Result != "EMPTY" || result.Footprint != nil || u.copies != 0 || u.probes != 0 {
					t.Fatal(result)
				}
				return
			}
			want := map[string]string{"ok": "MATCH", "extent": "MATCH", "no-update": "UNRESOLVED", "different": "DIFFERENT"}[fault]
			wantProbes := 1
			if fault == "extent" {
				wantProbes = 3
			}
			if result.Result != want || u.copies != 1 || u.probes != wantProbes || result.Footprint["capturedAt"] == nil {
				t.Fatal(result, u.copies, u.probes)
			}
			if fault == "extent" {
				if result.Footprint["issue"] != "NO_HIGHLIGHT" || result.Footprint["width"] != 0. {
					t.Fatal(result)
				}
			} else if result.Footprint["width"] != 1. || result.Footprint["height"] != 1. {
				t.Fatal(result)
			}
		})
	}
}

type jewelryGuardUI struct {
	*cleanupUI
	neighborCopies, targetCopies int
}

func (u *cleanupUI) searchInputs() snapshotObject {
	in := u.inputs(true)
	in["items"] = []any{snapshotObject{"itemName": "同名測試", "quantity": 1, "fingerprint": cleanupHash(1)}}
	return in
}

func (u *jewelryGuardUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	raw, err := u.cleanupUI.Call(ctx, id, in)
	if id == "poe2/stash-grid" && u.grids == 2 {
		u.probes = 0
	}
	if err != nil || u.x >= 1700 || (u.fault != "review" && u.grids < 2 && id != "poe2/stash-grid") {
		return raw, err
	}
	if id != "poe2/stash-footprint" && id != "poe2/gear-copy" && id != "poe2/stash-grid" {
		return raw, nil
	}
	var o snapshotObject
	if err = json.Unmarshal(raw, &o); err != nil {
		return nil, err
	}
	j := u.underCursor()
	switch id {
	case "poe2/stash-grid":
		if u.fault == "uncertain-neighbor" {
			if states, ok := o["states"].(string); ok {
				o["states"] = states[:74] + "U" + states[75:]
			} else {
				o["cells"].([]any)[74].(snapshotObject)["state"] = "UNKNOWN"
			}
		}
	case "poe2/stash-footprint":
		if j == 1 {
			if u.fault == "appeared" && u.probes == 1 || u.fault == "disappeared" && u.probes > 4 {
				return raw, nil
			}
			o["width"], o["height"], o["issue"], o["singletonHighlight"] = 0, 0, "ABOVE_GUARD", true
			if u.fault == "left" {
				o["issue"] = "LEFT_GUARD"
			}
			if u.fault == "double" {
				o["issue"] = "BOTH_GUARDS"
				delete(o, "singletonHighlight")
			}
			if u.fault == "wide" {
				delete(o, "singletonHighlight")
			}
			if u.fault == "changed-guard" && u.probes == 4 {
				o["issue"] = "LEFT_GUARD"
			}
		} else if u.fault == "multi" {
			o["height"] = 2
		}
	case "poe2/gear-copy":
		if j == 2 {
			u.neighborCopies++
			if u.neighborCopies == 2 {
				switch u.fault {
				case "slow-neighbor":
					u.now = u.now.Add(2 * time.Second)
				case "total-deadline":
					u.now = u.now.Add(300 * time.Second)
				}
			}
			o["fields"].([]any)[0] = "戒指"
			if u.fault == "same" {
				o["fingerprint"] = cleanupHash(1)
			}
			if u.fault == "neighbor-drift" && u.neighborCopies == 2 {
				o["fingerprint"] = cleanupHash(3)
			}
			if u.fault == "neighbor-stale" {
				return json.RawMessage(`{"status":"NO_UPDATE"}`), nil
			}
		} else {
			u.targetCopies++
			if u.fault != "not-jewelry" {
				o["fields"].([]any)[0] = "項鍊"
			}
			if u.fault == "wrong-item" {
				o["fingerprint"] = cleanupHash(3)
			}
			if u.fault == "target-stale" {
				return json.RawMessage(`{"status":"NO_UPDATE"}`), nil
			}
			if u.fault == "expired" {
				u.now = u.now.Add(2 * time.Second)
			}
		}
	}
	return json.Marshal(o)
}
func TestPoE2JewelryGuard(t *testing.T) {
	p := loadCleanup(t)
	for _, fault := range []string{"ok", "review", "left", "same", "double", "wide", "multi", "uncertain-neighbor", "not-jewelry", "neighbor-stale", "target-stale", "wrong-item", "neighbor-drift", "changed-guard", "expired", "slow-neighbor", "total-deadline", "appeared", "disappeared"} {
		t.Run(fault, func(t *testing.T) {
			u := &jewelryGuardUI{cleanupUI: cleanupFixture(p, "NORMAL", fault, nil)}
			u.items = []cleanupPiece{{8, 3, 1, 1, 17, false}, {7, 3, 1, 1, 9, false}}
			if fault == "left" {
				u.items[1].row, u.items[1].col = 8, 2
			}
			args := u.inputs(fault != "review")
			if fault != "review" {
				args = u.searchInputs()
			}
			rep := &fixtureReporter{}
			raw, err := (Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}).Run(context.Background(), u.main, args, u, rep)
			if fault == "review" {
				if err != nil || u.clicks != 0 || !strings.Contains(string(raw), `"result":"COMPLETE"`) {
					t.Fatal(err, string(raw))
				}
				return
			}
			if fault == "not-jewelry" || fault == "ok" || fault == "left" || fault == "slow-neighbor" {
				if err != nil || u.clicks != 1 || u.neighborCopies != 2 || u.targetCopies != 2 || u.items[1].gone || !u.items[0].gone || !strings.Contains(string(raw), `"result":"VERIFIED"`) {
					t.Fatal(err, string(raw), u.clicks, u.neighborCopies, u.targetCopies)
				}
				return
			}
			want := "WITHDRAW_SOURCE_CHANGED"
			if fault == "total-deadline" {
				want = "WITHDRAW_DEADLINE"
			}
			if fault == "expired" {
				want = "WITHDRAW_SOURCE_EXPIRED"
			}
			if err == nil || !strings.Contains(err.Error(), want) || u.clicks != 0 || u.items[0].gone || u.items[1].gone {
				t.Fatal("unsafe guard decision", err, u.clicks)
			}
		})
	}
}

func TestPoE2StashWithdrawRequireEmpty(t *testing.T) {
	p := loadCleanup(t)
	for _, tc := range []struct{ name, after, want string }{{"clear", "1970-01-01T00:00:00Z", "VERIFIED"}, {"occupied", "1970-01-01T00:00:00Z", "WITHDRAW_BAG_NOT_EMPTY"}, {"stale", "2999-01-01T00:00:00Z", "WITHDRAW_STALE_FRAME"}} {
		t.Run(tc.name, func(t *testing.T) {
			u := cleanupFixture(p, "NORMAL", "ok", nil)
			if tc.name != "occupied" {
				u.bag[0] = 0
			}
			in := u.inputs(true)
			in["requireEmptyAfter"] = tc.after
			out, err := (Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}).Run(context.Background(), u.main, in, u, &fixtureReporter{})
			if !strings.Contains(string(out)+fmt.Sprint(err), tc.want) || (err == nil) != (tc.name == "clear") || err != nil && (u.clicks != 0 || u.copies != 0) {
				t.Fatal(string(out), err, u.clicks, u.copies)
			}
		})
	}
}

// Exercise the real nested footprint probe and its return-to-centre move
// on a shared simulated monotonic clock. No wall-clock sleeps or live input.
type withdrawalTiming struct {
	*cleanupUI
	centers, corners int
}

func (u *withdrawalTiming) runner() Runner {
	return Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}
}
func (u *withdrawalTiming) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if id == "poe2/probe-item-footprint" {
		return u.runner().Run(ctx, u.probe, in, u, &fixtureReporter{})
	}
	raw, err := u.cleanupUI.Call(ctx, id, in)
	if err != nil || u.copies < 2 || u.clicks > 0 {
		return raw, err
	}
	switch id {
	case "poe2/stash-footprint":
		if in["cornerCheck"] == true {
			u.corners++
			if u.fault == "second" && u.corners == 1 {
				u.now = u.now.Add(1600 * time.Millisecond)
			} else {
				u.now = u.now.Add(600 * time.Millisecond)
				return raw, nil
			}
		} else {
			u.centers++
			if u.fault == "settled" {
				if u.centers == 2 {
					return raw, nil
				}
				u.now = u.now.Add(1600 * time.Millisecond)
			} else {
				u.now = u.now.Add(500 * time.Millisecond)
			}
		}
		var box snapshotObject
		if err = json.Unmarshal(raw, &box); err != nil {
			return nil, err
		}
		box["width"], box["height"], box["issue"] = 0, 0, "NO_HIGHLIGHT"
		return json.Marshal(box)
	case "poe2/stash-move":
		if u.corners > 0 && u.x == 548 && u.y == 203 {
			u.now = u.now.Add(158 * time.Millisecond)
			if u.fault == "return-expired" {
				u.now = u.now.Add(time.Second)
			}
		}
	case "poe2/gear-copy":
		if u.copies == 2 {
			return raw, nil
		}
		delay := 200
		switch u.fault {
		case "limit":
			delay = 742
		case "copy-expired":
			delay = 743
		case "deadline":
			delay = 300000
		case "changed":
			var copy snapshotObject
			if err = json.Unmarshal(raw, &copy); err != nil {
				return nil, err
			}
			copy["fingerprint"] = cleanupHash(2)
			return json.Marshal(copy)
		}
		u.now = u.now.Add(time.Duration(delay) * time.Millisecond)
	}
	return raw, nil
}
func TestPoE2StashWithdrawSourceTiming(t *testing.T) {
	p := loadCleanup(t)
	for _, tc := range []struct {
		name, code string
		corners    int
	}{
		{"first", "", 1}, {"second", "", 2}, {"settled", "", 0}, {"limit", "", 1},
		{"copy-expired", "WITHDRAW_SOURCE_EXPIRED ageMs=1501", 1},
		{"return-expired", "WITHDRAW_SOURCE_EXPIRED", 1},
		{"changed", "reason=FINGERPRINT", 1}, {"deadline", "WITHDRAW_DEADLINE", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &withdrawalTiming{cleanupUI: cleanupFixture(p, "NORMAL", tc.name, nil)}
			u.items = []cleanupPiece{{1, 8, 2, 3, 17, false}}
			rep := &fixtureReporter{}
			out, err := u.runner().Run(context.Background(), u.main, u.searchInputs(), u, rep)
			if tc.code == "" {
				if err != nil || u.clicks != 1 || u.copies != 4 || !strings.Contains(string(out), "VERIFIED") {
					t.Fatal(string(out), err, u.clicks, u.copies)
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), tc.code) || u.clicks != 0 {
					t.Fatal(err, u.clicks)
				}
				for _, ev := range rep.payloads {
					if strings.Contains(string(ev), "QUICK_CLICK") {
						t.Fatal("premature click intent")
					}
				}
			}
			if u.corners != tc.corners || u.centers != 2 {
				t.Fatal(u.centers, u.corners)
			}
		})
	}
}

type slowWithdrawalJournal struct {
	fixtureReporter
	ui *withdrawalTiming
}

func (j *slowWithdrawalJournal) Emit(ctx context.Context, kind string, payload json.RawMessage) (eventstream.Event, error) {
	if strings.Contains(string(payload), "QUICK_CLICK") {
		j.ui.now = j.ui.now.Add(time.Second)
	}
	return j.fixtureReporter.Emit(ctx, kind, payload)
}

func TestPoE2StashWithdrawJournalExpiry(t *testing.T) {
	u := &withdrawalTiming{cleanupUI: cleanupFixture(loadCleanup(t), "NORMAL", "first", nil)}
	u.items = []cleanupPiece{{1, 8, 2, 3, 17, false}}
	_, err := u.runner().Run(context.Background(), u.main, u.searchInputs(), u, &slowWithdrawalJournal{ui: u})
	if err == nil || !strings.Contains(err.Error(), "WITHDRAW_SOURCE_EXPIRED ageMs=1958") || u.clicks != 0 || u.copies != 3 {
		t.Fatal(err, u.clicks, u.copies)
	}
}

func TestWithdrawPinnedSettlement(t *testing.T) {
	p := loadCleanup(t)
	for _, ms := range []int{0, 80, 260} {
		u := cleanupFixture(p, "QUAD", "ok", nil)
		u.bag[0] = 0
		in := u.inputs(true)
		in["items"] = in["items"].([]any)[:1]
		in["requireEmptyAfter"] = "1970-01-01T00:00:00Z"
		panels := 0
		var parked time.Time
		delay := -1
		caller := CallerFunc(func(ctx context.Context, id string, args snapshotObject) (json.RawMessage, error) {
			if id == "poe2/snapshot-panel" {
				tab, _ := args["expectedTab"].(snapshotObject)
				if tab["index"] != int64(2) || tab["count"] != int64(5) || args["verifyLayout"] != "QUAD" {
					t.Fatal(args)
				}
				panels++
				u.now = u.now.Add(time.Duration(ms) * time.Millisecond)
			}
			if u.clicks == 1 && id == "poe2/stash-move" && parked.IsZero() {
				parked = u.now
			}
			if u.clicks == 1 && id == "poe2/stash-grid" && delay < 0 {
				delay = int(u.now.Sub(parked).Milliseconds())
			}
			return u.Call(ctx, id, args)
		})
		r := Runner{Now: func() time.Time { return u.now }, Sleep: func(ctx context.Context, d time.Duration) error { u.now = u.now.Add(d); return ctx.Err() }}
		_, err := r.Run(context.Background(), u.main, in, caller, &fixtureReporter{})
		if err != nil || panels != 6 || delay != max(100, ms) || u.grids != 3 || u.bagReads != 3 || u.clicks != 1 || u.copies != 2 {
			t.Fatal(ms, err, panels, delay, u.grids, u.bagReads, u.clicks, u.copies)
		}
	}
}

func TestPoE2StashWithdrawQuickShapes(t *testing.T) {
	p := loadCleanup(t)
	for _, piece := range []cleanupPiece{{12, 1, 2, 1, 17, false}, {2, 1, 2, 1, 17, false}, {4, 5, 2, 3, 17, false}} {
		u := cleanupFixture(p, "NORMAL", "ok", nil)
		u.items = []cleanupPiece{piece}
		u.bag[0] = 0
		in := u.inputs(true)
		in["requireEmptyAfter"] = "1970-01-01T00:00:00Z"
		out, err := (Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}).Run(context.Background(), u.main, in, u, &fixtureReporter{})
		if err != nil || u.clicks != 1 || !strings.Contains(string(out), "VERIFIED") {
			t.Fatal(piece, string(out), err, u.clicks)
		}
	}
}

func TestPoE2StashWithdrawPreserve(t *testing.T) {
	p := loadCleanup(t)
	for _, fault := range []string{"ok", "uncertain", "fragmented", "both", "multiple", "stale"} {
		t.Run(fault, func(t *testing.T) {
			u := cleanupFixture(p, "NORMAL", fault, nil)
			if fault != "fragmented" {
				u.bag[0] = 0
				for i := 48; i < 52; i++ {
					u.bag[i] = 9
				}
			}
			in := u.inputs(true)
			if fault != "multiple" {
				in["items"] = in["items"].([]any)[:1]
			}
			in["preserveBagAfter"] = "1970-01-01T00:00:00Z"
			if fault == "both" {
				in["requireEmptyAfter"] = in["preserveBagAfter"]
			}
			if fault == "stale" {
				in["preserveBagAfter"] = "2999-01-01T00:00:00Z"
			}
			out, err := (Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}).Run(context.Background(), u.main, in, u, &fixtureReporter{})
			if fault != "ok" {
				if err == nil || u.clicks != 0 {
					t.Fatal(err, u.clicks)
				}
				return
			}
			var r struct{ BagBaseline []string }
			if err != nil || json.Unmarshal(out, &r) != nil || fmt.Sprint(r.BagBaseline) != fmt.Sprint(retainedBag()) || u.clicks != 1 {
				t.Fatal(err, string(out), u.clicks)
			}
		})
	}
}

func TestReviewedStashWithdrawPoint(t *testing.T) {
	p := loadCleanup(t)
	for _, layout := range []string{"NORMAL", "QUAD"} {
		for _, size := range [][2]int{{1, 1}, {1, 2}, {1, 3}, {1, 4}, {2, 1}, {2, 2}, {2, 3}, {2, 4}} {
			u := cleanupFixture(p, layout, "extent", nil)
			w, h := size[0], size[1]
			r, c := u.n-h+1, u.n-w+1
			if layout == "QUAD" && h == 4 && w == 2 {
				r, c = 7, 9
			}
			u.items = []cleanupPiece{{r, c, w, h, 17, false}}
			x, y := 23+(c-1+(w-1)/2)*u.pitch+u.pitch/2, 168+(r-1+(h-1)/2)*u.pitch+(u.pitch+1)/2
			if r == 7 && c == 9 && (x != 320 || y != 431) {
				t.Fatal(x, y)
			}
			sourceCopies := 0
			caller := CallerFunc(func(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
				if id == "poe2/stash-footprint" || id == "poe2/probe-item-footprint" {
					t.Fatal("reconstructed reviewed source", in)
				}
				if id == "poe2/withdraw-item" || id == "poe2/gear-copy" && u.clicks == 0 {
					if in["x"] != int64(x) || in["y"] != int64(y) {
						t.Fatal(layout, size, in)
					}
					if id == "poe2/gear-copy" {
						sourceCopies++
					}
				}
				return u.Call(ctx, id, in)
			})
			out, err := (Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}).Run(context.Background(), u.main, u.inputs(true), caller, &fixtureReporter{})
			if err != nil || sourceCopies != 1 || u.copies != 2 || u.clicks != 1 || !strings.Contains(string(out), "VERIFIED") {
				t.Fatal(layout, size, err, string(out), u.copies, u.clicks)
			}
		}
	}
}

func TestReviewedStashWithdrawRejectsDrift(t *testing.T) {
	p := loadCleanup(t)
	for _, fault := range []string{"cursor", "expired", "shape", "moved", "stale-first", "no-update"} {
		t.Run(fault, func(t *testing.T) {
			u := cleanupFixture(p, "QUAD", fault, nil)
			in := u.inputs(true)
			items := in["items"].([]any)
			if fault == "shape" {
				items[1].(snapshotObject)["fingerprint"] = cleanupHash(1)
			} else {
				in["items"] = items[:1]
			}
			if fault == "moved" {
				u.items[0].col++
			}
			caller := CallerFunc(func(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
				raw, err := u.Call(ctx, id, in)
				if fault == "cursor" && id == "poe2/stash-move" && u.y < 1008 {
					return json.RawMessage(`{"observedX":0,"observedY":0}`), nil
				}
				if fault == "expired" && id == "poe2/gear-copy" {
					u.now = u.now.Add(1501 * time.Millisecond)
				}
				return raw, err
			})
			rep := &fixtureReporter{}
			_, err := (Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}).Run(context.Background(), u.main, in, caller, rep)
			want := map[string]string{"cursor": "CURSOR_CHANGED", "expired": "SOURCE_EXPIRED", "shape": "FINGERPRINT_SHAPE", "moved": "FOOTPRINT_CONFLICT", "stale-first": "reason=FINGERPRINT", "no-update": "NO_UPDATE"}[fault]
			if err == nil || !strings.Contains(err.Error(), want) || u.clicks != 0 {
				t.Fatal(err, u.clicks)
			}
			for _, ev := range rep.payloads {
				if strings.Contains(string(ev), "QUICK_CLICK") {
					t.Fatal(string(ev))
				}
			}
		})
	}
}

func TestReviewedStashWithdrawTwins(t *testing.T) {
	u := cleanupFixture(loadCleanup(t), "QUAD", "twins", nil)
	u.items = []cleanupPiece{{7, 9, 2, 4, 17, false}, {7, 11, 2, 4, 19, false}}
	in := u.inputs(true)
	in["items"].([]any)[1].(snapshotObject)["fingerprint"] = cleanupHash(1)
	out, err := (Runner{Sleep: immediateSleep, Now: func() time.Time { return u.now }}).Run(context.Background(), u.main, in, u, &fixtureReporter{})
	if err != nil || u.copies != 4 || u.clicks != 2 || !u.items[0].gone || !u.items[1].gone || u.probes != 0 || !strings.Contains(string(out), "VERIFIED") {
		t.Fatal(err, string(out), u.copies, u.clicks, u.probes)
	}
}
