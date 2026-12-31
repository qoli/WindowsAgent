package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/scriptpackage"
)

type organizeUI struct {
	transition                               []int
	probes                                   int
	lastAt                                   string
	items                                    []any
	fault                                    string
	tab, reads, clicks, steps, switches, esc int
}

func (u *organizeUI) Call(_ context.Context, id string, q pageMap) (json.RawMessage, error) {
	u.steps++
	if u.fault == "plan" && (id != "poe2/stash-page-read" || q["mode"] != "MEMORY_ONLY") {
		return nil, fmt.Errorf("unexpected PLAN action %s", id)
	}
	ts := fmt.Sprintf("2026-01-01T00:00:%02dZ", u.steps)
	out := pageMap{"processId": 42, "capturedAt": ts}
	switch id {
	case "poe2/stash-page-memory":
		out["status"] = "SURFACE_VISIBLE"
		if u.fault == "side" || u.fault == "wrongSide" {
			out["sideBag"] = true
		}
	case "poe2/stash-side-entry":
		out["votes"] = []int{28, 32, 30, 33, 31}
		if u.fault == "wrongSide" {
			out["votes"] = []int{20, 32, 30, 33, 31}
		}
	case "poe2/snapshot-key":
		if q["key"] != "ESCAPE" {
			return nil, fmt.Errorf("bad key")
		}
		u.esc++
	case "poe2/observe-ui":
		out["panel"] = "HUD"
	case "poe2/ensure-keyboard-ui":
		out["panel"], out["inputMode"] = "STASH", "KEYBOARD"
		if u.fault == "side" {
			out["panel"] = "HUD"
		}
	case "poe2/open-stash":
		out["opened"] = true
	case "poe2/snapshot-panel", "poe2/select-stash-tab":
		if id == "poe2/snapshot-panel" && u.clicks == 1 && len(u.transition) > 0 && u.switches == 0 {
			if u.probes >= len(u.transition) {
				return nil, fmt.Errorf("excess read")
			}
			u.tab = u.transition[u.probes]
			u.probes++
			if u.fault == "stale" && u.probes == 2 {
				out["capturedAt"] = u.lastAt
			}
			if u.fault == "wrongPID" {
				out["processId"] = 43
			}
			u.lastAt = ts
			if u.tab == 0 {
				u.tab = 11
				out["loading"] = true
			}
		}
		if id == "poe2/select-stash-tab" {
			if len(u.transition) > 0 && (u.probes != len(u.transition) || q["after"] != u.lastAt) {
				return nil, fmt.Errorf("premature selection")
			}
			if q["expectedTab"] != int64(u.tab) {
				return nil, fmt.Errorf("stale tab")
			}
			u.tab = int(q["tabIndex"].(int64))
			u.switches++
		}
		out["tabCount"], out["selected"], out["panel"], out["inputMode"], out["layout"] = 18, u.tab, "STASH", "KEYBOARD", "NORMAL"
		if u.tab == 1 {
			out["layout"] = "QUAD"
		}
		if out["loading"] == true {
			delete(out, "loading")
			out["layout"] = "UNSUPPORTED"
		}
	case "poe2/stash-page-read":
		if q["surface"] != "BACKPACK" {
			return nil, fmt.Errorf("unexpected surface")
		}
		u.reads++
		out["surface"], out["source"], out["status"], out["items"] = "BACKPACK", "process-memory", "PARTIAL_ITEMS", u.items
		if u.reads > 1 && u.fault == "full" {
			out["items"] = u.items[:2]
		} else if u.reads > 1 && u.fault != "delta" {
			out["items"] = u.items[:1]
		}
	case "poe2/inventory-move":
		out["observedX"], out["observedY"] = q["x"], q["y"]
	case "poe2/return-item-quick-click":
		u.clicks++
		out["released"], out["ctrlVerified"], out["screenX"], out["screenY"], out["modifier"] = u.fault != "release", true, q["x"], q["y"], q["modifier"]
		if u.clicks == 1 {
			u.tab = 8
		}
	default:
		return nil, fmt.Errorf("unexpected %s", id)
	}
	return json.Marshal(out)
}

func organizeRun(t *testing.T, u *organizeUI, q pageMap) (json.RawMessage, error) {
	t.Helper()
	dir, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/stash-organize")
	p, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return (Runner{Sleep: immediateSleep}).Run(context.Background(), p, q, u, &fixtureReporter{})
}
func TestOrganize(t *testing.T) {
	for _, fault := range []string{"ok", "plan", "side", "wrongSide", "full", "release", "delta", "overlap", "disabled", "ambiguous", "auth"} {
		t.Run(fault, func(t *testing.T) {
			first := strings.Repeat("O", 576)
			last := "EE" + strings.Repeat("O", 10) + "EE" + strings.Repeat("O", 130)
			if fault == "full" {
				last = strings.Repeat("O", 144)
			}
			if fault == "disabled" || fault == "ambiguous" {
				last = strings.Repeat("E", 144)
			}
			u := &organizeUI{tab: 1, fault: fault, items: []any{
				pageMap{"row": 5, "column": 12, "width": 1, "height": 1, "metadataKey": "QuestItems/Test"},
				pageMap{"row": 1, "column": 1, "width": 2, "height": 2, "metadataKey": "Equipment/Unknown", "rarity": "UNIQUE"},
				pageMap{"row": 1, "column": 3, "width": 1, "height": 1, "metadataKey": "Currency/Test", "stackCount": 9},
			}}
			if fault == "overlap" {
				u.items[2].(pageMap)["column"] = 2
			}
			q := pageMap{"expectedProcessId": 42, "mode": "APPLY", "confirmation": "STORE_NON_QUEST", "modifier": "CTRL", "tabCount": 18, "enabled": fault != "disabled", "autoNavigate": true,
				"routes":  []any{pageMap{"category": "Currency", "tab": 8}},
				"matches": []any{pageMap{"category": "Currency", "metadataKey": "Currency/Test", "rarity": "ANY"}},
				"pages":   []any{pageMap{"tab": 1, "layout": "QUAD", "mask": first}, pageMap{"tab": 2, "layout": "NORMAL", "mask": last}}}
			if fault == "ambiguous" {
				q["routes"] = append(q["routes"].([]any), pageMap{"category": "Abyss", "tab": 14})
				q["matches"] = append(q["matches"].([]any), pageMap{"category": "Abyss", "metadataKey": "Currency/Test", "rarity": "ANY"})
			}
			if fault == "auth" || fault == "plan" {
				delete(q, "confirmation")
			}
			if fault == "plan" {
				q["mode"] = "PLAN"
			}
			out, err := organizeRun(t, u, q)
			want := map[string]int{"full": 1, "ok": 2, "side": 2, "disabled": 2, "ambiguous": 2, "delta": 2, "release": 1}[fault]
			ok := fault == "full" || fault == "ok" || fault == "side" || fault == "disabled" || fault == "ambiguous" || fault == "plan"
			if ok != (err == nil) || u.clicks != want || u.reads > 2 || u.esc != map[string]int{"side": 1}[fault] {
				t.Fatal(string(out), err, u)
			}
			if fault == "full" {
				if err != nil || !strings.Contains(string(out), `"retained":2`) || !strings.Contains(string(out), `"noSpace":[{`) || u.reads != 2 {
					t.Fatal(string(out), err)
				}
				return
			}
			if ok && (!strings.Contains(string(out), `"retained":1`) || strings.Contains(string(out), `"affinity":true`) != (fault != "disabled")) {
				t.Fatal(string(out))
			}
			if ok && fault != "plan" && (u.reads != 2 || u.switches != 1) {
				t.Fatal(u)
			}
			if fault == "delta" && !strings.Contains(err.Error(), "ORGANIZE_BAG_DELTA") {
				t.Fatal(err)
			}
		})
	}
}

func TestOrganizeBagSurface(t *testing.T) {
	path, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/stash-page-memory")
	pkg, e := scriptpackage.Load(path, "poe2/stash-page-memory")
	if e != nil {
		t.Fatal(e)
	}
	for _, side := range []bool{false, true} {
		m := syntheticBag(!side, side)
		delete(m.fields, 0x500008)
		c := &pageCaller{memory: m, pkg: pkg}
		out, err := c.Call(context.Background(), "poe2/stash-page-memory", pageMap{"surfaceOnly": true, "surface": "BACKPACK", "visibleBag": true, "expectedProcessId": 42})
		if err != nil || strings.Contains(string(out), "items") || strings.Contains(string(out), "sideBag") != side {
			t.Fatal(string(out), err)
		}
	}
}

func TestOrganizeFamilies(t *testing.T) {
	names := []string{"Currency", "Delirium", "Essence", "Fragment", "Waystone", "Breach", "Flask", "Gem", "Augment", "Abyss"}
	keys := []string{"Currency/Orb", "Currency/DistilledEmotion3", "Currency/CurrencyGreaterEssenceAttack", "TowerAugment/BreachAugment", "Maps/MapKeyTier15", "Currency/CurrencyBreachShard", "Flasks/FourCharm1", "Gem/SkillGemExample", "SoulCores/RuneCold", "Currency/OmenOnAbyssRerollOptions"}
	routes := []any{}
	u := &organizeUI{tab: 1}
	for i, k := range keys {
		routes = append(routes, pageMap{"category": names[i], "tab": i + 2})
		u.items = append(u.items, pageMap{"row": 1, "column": i + 1, "metadataKey": k, "width": 1, "height": 1})
	}
	u.items = append(u.items, pageMap{"row": 2, "column": 1, "width": 1, "height": 1, "metadataKey": "Currency/OmenOnChanceAncientOrb"})
	q := pageMap{"expectedProcessId": 42, "mode": "PLAN", "modifier": "CTRL", "tabCount": 18, "enabled": true, "autoNavigate": true, "routes": routes,
		"matches": []any{pageMap{"metadataKey": keys[0], "rarity": "ANY", "category": "Currency"}},
		"pages":   []any{pageMap{"tab": 1, "layout": "QUAD", "mask": strings.Repeat("E", 576)}}}
	out, e := organizeRun(t, u, q)
	var r struct {
		Moves []struct {
			Tab      int
			Affinity bool
		}
	}
	if e != nil || json.Unmarshal(out, &r) != nil || len(r.Moves) != 11 {
		t.Fatal(string(out), e)
	}
	for i, m := range r.Moves {
		if i < 10 && (!m.Affinity || m.Tab != i+2) || i == 10 && (m.Affinity || m.Tab != 1) {
			t.Fatal(i, m)
		}
	}
}

func TestOrganizeHabits(t *testing.T) {
	item := func(c, w int, key string) pageMap {
		return pageMap{"row": 1, "column": c, "width": w, "height": 1, "metadataKey": key}
	}
	omen := item(3, 1, "Currency/OmenExample")
	omen["stackCount"] = 2
	u := &organizeUI{tab: 1, items: []any{item(1, 2, "Belts/Test"), omen, item(4, 1, "Rings/A"), item(5, 1, "Amulets/B"), item(6, 1, "Gloves/A")}}
	page := func(tab int, key string, count int, mask string) pageMap {
		keys := make([]any, count)
		for i := range keys {
			keys[i] = key
		}
		return pageMap{"tab": tab, "layout": "NORMAL", "mask": mask, "keys": keys}
	}
	free := strings.Repeat("O", 140) + "EEEE"
	history := []any{
		page(2, "Belts/B", 70, strings.Repeat("OE", 72)),
		page(3, "Belts/B", 60, free),
		page(4, "Currency/OmenOther", 12, free),
		page(5, "Currency/OmenExample", 8, free),
		page(6, "Rings/A", 30, strings.Repeat("O", 143)+"E"),
		page(7, "Amulets/B", 28, free),
		page(8, "Gloves/A", 1, free),
	}
	q := pageMap{"expectedProcessId": 42, "mode": "PLAN", "modifier": "CTRL", "tabCount": 18, "enabled": true, "autoNavigate": true, "routes": []any{}, "matches": []any{}, "pages": []any{pageMap{"tab": 1, "layout": "QUAD", "mask": strings.Repeat("E", 576)}}, "history": history}
	out, err := organizeRun(t, u, q)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Moves []struct {
			Tab, Column int
			Route       string
			Evidence    struct{ StackCandidate bool }
		}
	}
	if json.Unmarshal(out, &got) != nil || len(got.Moves) != 5 || u.clicks != 0 || u.reads != 1 {
		t.Fatal(string(out))
	}
	for _, m := range got.Moves {
		if m.Tab != map[int]int{1: 3, 3: 5, 4: 6, 5: 7, 6: 1}[m.Column] || m.Evidence.StackCandidate != (m.Column == 3) || (m.Route == "OVERFLOW") != (m.Column == 6) {
			t.Fatal(string(out))
		}
	}
	history[1].(pageMap)["mask"] = strings.Repeat("O", 144)
	out, err = organizeRun(t, &organizeUI{tab: 1, items: u.items[:1]}, q)
	if err != nil || json.Unmarshal(out, &got) != nil || len(got.Moves) != 1 || got.Moves[0].Tab != 1 {
		t.Fatal(err, string(out))
	}
	history[1].(pageMap)["tab"] = 2
	if _, err := organizeRun(t, &organizeUI{tab: 1, items: u.items}, q); err == nil || !strings.Contains(err.Error(), "HISTORY_TAB") {
		t.Fatal(err)
	}
}

func TestOrganizeAutoNavigation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tabs    []int
		failure string
	}{
		{"lag", []int{12, 11, 11}, ""},
		{"older pair", []int{12, 12, 11, 11}, ""},
		{"loading", []int{11, 0, 11, 11}, ""},
		{"game redirects", []int{12, 10, 10, 10}, ""},
		{"unstable", []int{12, 11, 12, 11, 12, 11}, "ORGANIZE_TAB_UNSTABLE"},
		{"no layout", []int{0, 0, 0, 0, 0, 0}, "ORGANIZE_TAB_UNSTABLE"},
		{"stale", []int{11, 11}, "ORGANIZE_STALE"},
		{"wrongPID", []int{11}, "ORGANIZE_PANEL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &organizeUI{tab: 1, fault: tc.name, transition: tc.tabs, items: []any{
				pageMap{"row": 5, "column": 12, "width": 1, "height": 1, "metadataKey": "QuestItems/Test"},
				pageMap{"row": 1, "column": 1, "width": 1, "height": 1, "metadataKey": "Flasks/Test"},
				pageMap{"row": 1, "column": 2, "width": 1, "height": 1, "metadataKey": "Other/Test"},
			}}
			q := pageMap{"expectedProcessId": 42, "mode": "APPLY", "confirmation": "STORE_NON_QUEST", "modifier": "CTRL", "tabCount": 18, "enabled": true, "autoNavigate": true, "routes": []any{pageMap{"category": "Flask", "tab": 11}}, "matches": []any{}, "pages": []any{pageMap{"tab": 14, "layout": "NORMAL", "mask": strings.Repeat("E", 144)}}}
			_, err := organizeRun(t, u, q)
			if u.probes != len(tc.tabs) {
				t.Fatal(err, u)
			}
			if tc.failure != "" {
				if err == nil || !strings.Contains(err.Error(), tc.failure) || u.clicks != 1 || u.reads != 1 || u.switches != 0 {
					t.Fatal(err, u)
				}
			} else if err != nil || u.clicks != 2 || u.reads != 2 || u.switches != 1 || u.tab != 14 {
				t.Fatal(err, u)
			}
		})
	}
}
