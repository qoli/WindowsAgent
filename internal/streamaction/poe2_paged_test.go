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
}

func (u *pagedUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	u.nested = u
	switch id {
	case "poe2/place-held-gem", "poe2/gem-window", "poe2/locate-gems":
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
		{"positioned", "VERIFIED", 2}, {"preview", "PLANNED", 0}, {"ok", "VERIFIED", 2}, {"unread", "VERIFIED", 2}, {"partial", "uncertain click", 2}, {"wrong-count", "LOCATE_FOOTER", 0}, {"stale", "STALE", 0}, {"bad-thumb", "GEM_SCROLL", 0}, {"reordered", "GROUPS_CHANGED", 0}, {"unapproved", "schema", 0},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			ui := &snapshotUI{panel: "STASH", tab: 4, mode: "KEYBOARD", move: point("stash-move"), fault: tc.fault}
			g := &gemScrollUI{snapshotUI: ui, paged: true, step: 288, wheel: point("gem-scroll"), sizes: []int{1, 4, 4, 7, 1, 3, 1, 5, 4, 2, 5, 8, 2, 12, 12, 12, 2}}
			g.copyPkg, _ = inputaction.Load(filepath.Join(root, "stash-copy"))
			g.init()
			u := &pagedUI{gemScrollUI: g, binding: point("gem-window-click"), pick: point("gem-pick")}
			if u.total != 85 {
				t.Fatal(u.total)
			}
			in := snapshotObject{"mode": "PREVIEW", "scope": "PAGED", "expectedProcessId": 7, "tabIndex": 4, "tabCount": 4, "method": "QUICK", "expectedCount": 85, "modifier": "CTRL", "gems": []any{snapshotObject{"kind": "SKILL", "level": 14}, snapshotObject{"kind": "SUPPORT", "level": 2}}}
			if tc.fault != "preview" {
				in["mode"] = "APPLY"
				in["reviewedAt"] = "1970-01-01T00:16:39Z"
				in["expectedGroups"] = []any{1, 4, 4, 7, 1, 3, 1, 5, 4, 2, 5, 8, 2, 38}
				in["confirmation"] = "WITHDRAW_GEMS_ONLY"
			}
			switch tc.fault {
			case "positioned":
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
			if tc.fault == "partial" && !strings.Contains(fmt.Sprintf("%s", rep.payloads), "ITEM_VERIFIED") {
				t.Fatal("lost verified progress")
			}
			if err == nil && (u.offset != 0 || u.total != 85-tc.clicks || !strings.Contains(string(out), fmt.Sprintf(`"remainingCount":%d`, u.total))) {
				t.Fatal(string(out))
			}
		})
	}
}
