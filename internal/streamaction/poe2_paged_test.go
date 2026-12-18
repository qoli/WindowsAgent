package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
)

type pagedUI struct {
	*gemScrollUI
	binding, pick *pointeraction.Package
	held          []string
	moved         [][]string
	cut           []string
	probes        int
}

func (u *pagedUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	u.nested = u
	switch id {
	case "poe2/settled-backpack", "poe2/place-held-gem", "poe2/gem-window", "poe2/locate-gems":
		return u.snapshotUI.Call(ctx, id, in)
	case "poe2/inventory-grid":
		cells := make([]string, 60)
		for i := range cells {
			cells[i] = "EMPTY"
			if i < len(u.moved) {
				cells[i] = "OCCUPIED"
			}
		}
		return json.Marshal(snapshotObject{"processId": 7, "source": "resident-wgc", "times": []string{u.stamp(), u.stamp(), u.stamp(), u.stamp(), u.stamp(), u.stamp()}, "cells": cells})
	case "poe2/inventory-move":
		return json.RawMessage("{}"), nil
	case "poe2/inventory-copy":
		if u.fault == "cut-bag" {
			return json.Marshal(snapshotObject{"status": "FRESH", "fields": []string{"輔助寶石", "寶石", "元素武裝 I"}})
		}
		return json.Marshal(snapshotObject{"status": "FRESH", "fields": u.moved[len(u.moved)-1]})
	case "poe2/gem-placement":
		return json.Marshal(snapshotObject{"row": in["row"], "column": in["column"], "highlight": u.held != nil, "green": 170, "quadrants": 4, "lit": 300, "source": "resident-wgc", "capturedAt": u.stamp(), "processId": 7})
	case "poe2/gem-drop":
		if u.held == nil {
			return nil, errors.New("no held gem")
		}
		u.moved = append(u.moved, u.held)
		u.held = nil
		return json.RawMessage("{}"), nil
	case "poe2/stash-copy", "poe2/gem-window-click", "poe2/gem-pick":
		start, rows := u.visible()
		r, c := -1, (int(in["x"].(int64))-72)/64
		if id == "poe2/gem-pick" {
			c = (int(in["x"].(int64)) - 54) / 48
		}
		for i, y := range rows {
			if id == "poe2/gem-pick" {
				y = (y*3 + 2) / 4
			}
			if int(in["y"].(int64)) == y {
				r = start + i
			}
		}
		if r < 0 || c < 0 || c >= u.sizes[r] {
			return nil, errors.New("off-grid")
		}
		fields := []string{"other", "通貨", "other", "-"}
		if r == 0 && len(u.moved) == 0 {
			fields = []string{"未切割的技能寶石", "通貨", "未切割的技能寶石（等級 14）", "-"}
		}
		if r == len(u.sizes)-1 && c == 1 {
			fields = []string{"未切割的輔助寶石", "通貨", "未切割的輔助寶石（等級 2）", "-"}
		}
		if u.cut != nil && r == 13 && c < len(u.cut) {
			fields = []string{"輔助寶石", "寶石", u.cut[c], "-"}
			if u.fault == "cut-class" {
				fields[0] = "技能寶石"
			}
			if u.fault == "cut-rarity" {
				fields[1] = "通貨"
			}
			if id == "poe2/stash-copy" && c == 2 {
				u.probes++
				if u.fault == "cut-changed" && u.probes > 1 {
					fields[2] = "元素武裝 I"
				}
			}
		}
		if id == "poe2/stash-copy" {
			if err := u.copyPkg.ValidateInput(in); err != nil {
				return nil, err
			}
			if u.fault == "unread" && c == 3 {
				return json.Marshal(snapshotObject{"status": "NO_UPDATE"})
			}
			return json.Marshal(snapshotObject{"status": "FRESH", "fields": fields})
		}
		binding := u.binding
		if id == "poe2/gem-pick" {
			binding = u.pick
		}
		if err := binding.ValidateInput(in); err != nil {
			return nil, err
		}
		if fields[0] == "other" {
			return nil, errors.New("wrong click")
		}
		if id == "poe2/gem-pick" {
			u.held = fields[:3]
		} else {
			u.moved = append(u.moved, fields[:3])
		}
		if u.fault == "partial" && len(u.moved) == 2 {
			return nil, errors.New("uncertain click")
		}
		if u.cut != nil {
			if r != 13 || c != 2 {
				return nil, errors.New("wrong support")
			}
			u.cut = append(u.cut[:c], u.cut[c+1:]...)
			// Compact the rest of this multi-row group.
			r = len(u.sizes) - 1
		}
		u.sizes[r]--
		if u.sizes[r] == 0 {
			u.sizes = append(u.sizes[:r], u.sizes[r+1:]...)
		}
		u.total, u.end, u.centers = 0, 0, nil
		u.init()
		u.offset = min(u.offset, u.end)
		return json.RawMessage("{}"), nil
	}
	return u.gemScrollUI.Call(ctx, id, in)
}

func TestPoE2PagedWithdrawal(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, _, _ := gemWorkflow(t, "withdraw-gems")
	point := func(id string) *pointeraction.Package {
		p, e := pointeraction.Load(filepath.Join(root, id))
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	for _, tc := range []struct {
		fault, want string
		clicks      int
	}{
		{"cut-preview", "PLANNED", 0},
		{"cut-quick", "VERIFIED", 1},
		{"cut-positioned", "VERIFIED", 1},
		{"cut-changed", "WITHDRAW_SOURCE", 0},
		{"cut-bag", "DESTINATION_MISMATCH", 1},
		{"cut-tier", "LOCATE_MISSING", 0},
		{"cut-class", "LOCATE_MISSING", 0},
		{"cut-rarity", "LOCATE_MISSING", 0},
		{"cut-prefix", "schema", 0},
		{"cut-level", "schema", 0},
		{"cut-legacy", "schema", 0},
		{"positioned", "VERIFIED", 2}, {"preview", "PLANNED", 0}, {"ok", "VERIFIED", 2}, {"unread", "VERIFIED", 2}, {"partial", "uncertain click", 2}, {"wrong-count", "LOCATE_FOOTER", 0}, {"stale", "STALE", 0}, {"bad-thumb", "GEM_SCROLL", 0}, {"reordered", "GROUPS_CHANGED", 0}, {"unapproved", "schema", 0},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			ui := &snapshotUI{panel: "STASH", tab: 4, mode: "KEYBOARD", move: point("stash-move"), fault: tc.fault}
			g := &gemScrollUI{snapshotUI: ui, paged: true, step: 288, wheel: point("gem-scroll"), sizes: []int{1, 4, 4, 7, 1, 3, 1, 5, 4, 2, 5, 8, 2, 12, 12, 12, 2}}
			cut := strings.HasPrefix(tc.fault, "cut-")
			count := 85
			if cut {
				count = 88
				g.sizes[len(g.sizes)-1] = 5
			}
			g.copyPkg, _ = inputaction.Load(filepath.Join(root, "stash-copy"))
			g.init()
			u := &pagedUI{gemScrollUI: g, binding: point("gem-window-click"), pick: point("gem-pick")}
			if u.total != count {
				t.Fatal(u.total)
			}
			in := snapshotObject{"mode": "PREVIEW", "scope": "PAGED", "expectedProcessId": 7, "tabIndex": 4, "tabCount": 4, "method": "QUICK", "expectedCount": count, "modifier": "CTRL", "gems": []any{snapshotObject{"kind": "SKILL", "level": 14}, snapshotObject{"kind": "SUPPORT", "level": 2}}}
			if cut {
				u.cut = []string{"元素武裝 I", "元素武裝 I", "元素武裝 II", "元素武裝 II", "延長持續時間 I"}
				named := snapshotObject{"kind": "CUT_SUPPORT", "name": "元素武裝 II"}
				in["gems"] = []any{named}
				switch tc.fault {
				case "cut-tier":
					named["name"] = "元素武裝 III"
				case "cut-prefix":
					named["name"] = "元素武裝"
				case "cut-level":
					named["level"] = 2
				case "cut-legacy":
					delete(in, "scope")
					delete(in, "tabCount")
					in["expectedCount"] = 70
				}
			}
			if tc.fault != "preview" && tc.fault != "cut-preview" && tc.fault != "cut-legacy" {
				in["mode"] = "APPLY"
				in["reviewedAt"] = "1970-01-01T00:16:39Z"
				in["expectedGroups"] = []any{1, 4, 4, 7, 1, 3, 1, 5, 4, 2, 5, 8, 2, count - 47}
				in["confirmation"] = "WITHDRAW_GEMS_ONLY"
			}
			switch tc.fault {
			case "positioned", "cut-positioned":
				in["method"] = "POSITIONED"
				for i, g := range in["gems"].([]any) {
					g.(snapshotObject)["inventoryRow"] = 1
					g.(snapshotObject)["inventoryColumn"] = i + 1
				}
			case "stale":
				in["reviewedAt"] = "2099-01-01T00:00:00Z"
			case "unapproved":
				delete(in, "confirmation")
			case "reordered":
				in["expectedGroups"] = []any{85}
			}
			rep := &fixtureReporter{}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, u, rep)
			if len(u.moved) != tc.clicks || !strings.Contains(fmt.Sprint(string(out), err), tc.want) {
				t.Fatalf("clicks=%d output=%s err=%v", len(u.moved), out, err)
			}
			if cut && err == nil {
				var result struct {
					Items []struct {
						Name                    string
						SourceRow, SourceColumn int
					}
					Verified int
				}
				if json.Unmarshal(out, &result) != nil || len(result.Items) != 1 || result.Items[0].Name != "元素武裝 II" || result.Items[0].SourceRow != 14 || result.Items[0].SourceColumn != 3 || result.Verified != tc.clicks || strings.Count(strings.Join(u.cut, ","), "元素武裝 II") != 2-tc.clicks {
					t.Fatal(string(out), u.cut)
				}
			}
			if tc.fault == "partial" && !strings.Contains(fmt.Sprintf("%s", rep.payloads), "ITEM_VERIFIED") {
				t.Fatal("lost verified progress")
			}
			if err == nil && (u.offset != 0 || u.total != count-tc.clicks || !strings.Contains(string(out), fmt.Sprintf(`"remainingCount":%d`, u.total))) {
				t.Fatal(string(out))
			}
		})
	}
}
