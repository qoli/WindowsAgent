package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/inputaction"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
)

type guildSnapshot struct {
	snapshotUI
	missed   string
	count    int
	complete bool
	loading  int
}

func (g *guildSnapshot) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	switch id {
	case "poe2/stash-move":
		return json.Marshal(snapshotObject{})
	case "poe2/snapshot-key":
		if in["key"] == "LEFT" {
			g.tab--
		} else if in["key"] != "RIGHT" {
			return nil, fmt.Errorf("unexpected input %v", in)
		} else {
			g.tab++
		}
		g.commands = append(g.commands, in["key"].(string))
		return json.Marshal(snapshotObject{})
	case "poe2/select-stash-tab":
		if in["stashKind"] != "GUILD" {
			return nil, fmt.Errorf("lost kind")
		}
		return g.snapshotUI.Call(ctx, id, in)
	case "poe2/snapshot-panel":
		if in["stashKind"] != "GUILD" {
			return nil, fmt.Errorf("lost panel kind")
		}
		layout := "NORMAL"
		if g.tab == 5 {
			layout = "QUAD"
		}
		if g.loading > 0 {
			g.loading--
			layout = "UNSUPPORTED"
		} else if !g.complete && g.tab > 1 {
			layout = "UNSUPPORTED"
		}
		v := snapshotObject{"panel": "STASH", "inputMode": "KEYBOARD", "processId": 7, "selected": g.tab, "tabCount": g.count, "section": 0, "layout": layout, "capturedAt": g.stamp()}
		if g.missed != "entry" && !(g.missed == "navigation" && g.tab == 2) {
			v["stashKind"] = "GUILD"
		}
		return json.Marshal(v)
	case "poe2/stash-scan":
		if in["stashKind"] != "GUILD" || (!g.complete && g.tab != 1) {
			return nil, fmt.Errorf("lost grid kind")
		}
		tab := g.tab
		if g.complete {
			expected := in["expectedTab"].(snapshotObject)
			if fmt.Sprint(expected["index"]) != fmt.Sprint(tab) || fmt.Sprint(expected["count"]) != fmt.Sprint(g.count) {
				return nil, fmt.Errorf("wrong tab")
			}
			// Reuse the personal fixture's example grid and substitute its selection.
			g.tab = 1
			in["expectedTab"] = snapshotObject{"index": 1, "count": 4}
		}
		raw, e := g.snapshotUI.Call(ctx, id, in)
		g.tab = tab
		if e != nil {
			return nil, e
		}
		var v snapshotObject
		if e = json.Unmarshal(raw, &v); e != nil {
			return nil, e
		}
		grid := v["verifiedGrid"].(snapshotObject)
		grid["tabCount"] = g.count
		grid["selected"] = tab
		if g.missed != "grid" {
			grid["stashKind"] = "GUILD"
		}
		if g.missed == "changed" {
			if tab == 5 {
				delete(v, "landingPlan")
				delete(v, "extentPolicy")
				delete(v, "cells")
				v["result"], v["reason"], v["probes"] = "PARTIAL", "OCCUPANCY_CHANGED", 17
			} else if tab == 4 && fmt.Sprint(in["maxProbes"]) != "1007" {
				return nil, fmt.Errorf("lost probe budget")
			}
		}
		return json.Marshal(v)
	}
	return nil, fmt.Errorf("unexpected child %s", id)
}
func TestGuildSnapshot(t *testing.T) {
	pkg := loadPoE2Stream(t, "snapshot")
	for _, fault := range []string{"", "entry", "navigation", "grid", "gemTab", "endgame"} {
		t.Run(fault, func(t *testing.T) {
			g := &guildSnapshot{snapshotUI: snapshotUI{tab: 1, panel: "STASH"}, missed: fault, count: 4}
			g.nested = g
			in := snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "stashKind": "GUILD"}
			if fault == "gemTab" {
				in["gemTab"] = 1
			}
			if fault == "endgame" {
				in["endgame"] = snapshotObject{"layout": "WAYSTONES", "tab": 1, "tabCount": 4, "groups": []any{}, "maxProbes": 1}
			}
			rep := &fixtureReporter{}
			raw, e := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, g, rep)
			if fault != "" {
				if e == nil || (!strings.Contains(e.Error(), "STASH_KIND_CHANGED") && !strings.Contains(e.Error(), "schema")) {
					t.Fatal(e)
				}
				return
			}
			var out struct {
				Stash struct {
					StashKind, Result string
					Tabs              []snapshotObject
				}
			}
			if e != nil || json.Unmarshal(raw, &out) != nil || out.Stash.StashKind != "GUILD" || out.Stash.Result != "PARTIAL" || len(out.Stash.Tabs) != 4 || g.scans != 1 || strings.Contains(string(raw), "characterImage") {
				t.Fatal(string(raw), e)
			}
			for _, ev := range rep.payloads {
				if strings.Contains(string(ev), "CHARACTER") {
					t.Fatal(string(ev))
				}
			}
		})
	}
}

func TestGuildArrowWalk(t *testing.T) {
	pkg := loadPoE2Stream(t, "snapshot")
	for start, keys := range map[int]string{1: "RIGHT RIGHT RIGHT RIGHT", 3: "LEFT LEFT RIGHT RIGHT RIGHT RIGHT", 4: "RIGHT LEFT LEFT LEFT LEFT", 5: "LEFT LEFT LEFT LEFT"} {
		g := &guildSnapshot{snapshotUI: snapshotUI{tab: start, panel: "STASH"}, count: 5, complete: true, loading: 4}
		g.nested = g
		raw, e := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "stashKind": "GUILD"}, g, &fixtureReporter{})
		var out struct {
			Stash struct {
				Result string
				Tabs   []struct {
					Index  int
					Layout string
				}
			}
		}
		if e != nil || json.Unmarshal(raw, &out) != nil || out.Stash.Result != "COMPLETE" || len(out.Stash.Tabs) != 5 || g.scans != 5 || strings.Join(g.commands, " ") != keys {
			t.Fatal(start, g.commands, e, string(raw))
		}
		for i, tab := range out.Stash.Tabs {
			if tab.Index != i+1 || (tab.Layout == "QUAD") != (i == 4) {
				t.Fatal(tab)
			}
		}
	}
}

type guildItems struct {
	*itemScan
	fault  string
	panels int
}

func (g *guildItems) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if id != "poe2/snapshot-panel" {
		return g.itemScan.Call(ctx, id, in)
	}
	g.panels++
	if in["stashKind"] != "GUILD" || (g.panels > 2 && !g.parked) {
		return nil, fmt.Errorf("missing guild guard or tooltip clearance")
	}
	stamp := []string{"01", "02.500", "03.500", "06"}[g.panels-1]
	p := snapshotObject{"panel": "STASH", "inputMode": "KEYBOARD", "processId": 7, "selected": 1, "tabCount": 4, "layout": "NORMAL", "stashKind": "GUILD", "capturedAt": "2026-01-01T00:00:" + stamp + "Z"}
	if g.panels == 3 {
		switch g.fault {
		case "personal":
			delete(p, "stashKind")
		case "stale":
			p["capturedAt"] = "2026-01-01T00:00:02Z"
		case "tab":
			p["selected"] = 2
		}
	}
	if g.panels == 4 && (g.fault == "final" || g.fault == "change-source") {
		delete(p, "stashKind")
	}
	if g.panels == 4 && g.fault == "change-tab" {
		p["selected"] = 2
	}
	return json.Marshal(p)
}

func TestGuildItemSource(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	move, e := pointeraction.Load(filepath.Join(root, "stash-move"))
	if e != nil {
		t.Fatal(e)
	}
	cp, e := inputaction.Load(filepath.Join(root, "stash-copy"))
	if e != nil {
		t.Fatal(e)
	}
	pkg := loadPoE2Stream(t, "stash-scan")
	for _, fault := range []string{"", "personal", "stale", "tab", "final", "changed", "change-source", "change-tab"} {
		g := &guildItems{itemScan: &itemScan{stashCaller: &stashCaller{move: move, copyPkg: cp, fault: "class-repeated"}, scenario: "class-repeated"}, fault: fault}
		in := snapshotObject{"expectedProcessId": 7, "expectedTab": snapshotObject{"index": 1, "count": 4}, "modifier": "CTRL", "stashKind": "GUILD", "mode": "ITEMS", "layout": "NORMAL", "extentPolicy": "CLASS_GRID", "itemDetails": true, "maxProbes": 8}
		if strings.HasPrefix(fault, "change") {
			g.scenario = "class-changed"
		}
		raw, e := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, g, &fixtureReporter{})
		if fault == "changed" {
			var result snapshotObject
			if e != nil || json.Unmarshal(raw, &result) != nil || result["reason"] != "OCCUPANCY_CHANGED" || result["result"] != "PARTIAL" || result["cells"] != nil || result["landingPlan"] != nil || fmt.Sprint(result["probes"]) != "2" || g.panels != 4 || g.sweeps != 2 || g.copies != 2 {
				t.Fatal(e, string(raw))
			}
			continue
		}
		if fault == "" {
			if e != nil || g.copies != 2 || !strings.Contains(string(raw), `"stashKind":"GUILD"`) {
				t.Fatal(e, g.copies, string(raw))
			}
			continue
		}
		want := 1
		if fault == "final" || strings.HasPrefix(fault, "change") {
			want = 2
		}
		if e == nil || g.copies != want {
			t.Fatal(fault, g.copies, e)
		}
	}
}

func TestGuildDiscardAndContinue(t *testing.T) {
	pkg := loadPoE2Stream(t, "snapshot")
	g := &guildSnapshot{snapshotUI: snapshotUI{tab: 5, panel: "STASH"}, count: 5, complete: true, missed: "changed"}
	g.nested = g
	rep := &fixtureReporter{}
	raw, e := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "stashKind": "GUILD"}, g, rep)
	var out struct {
		Stash struct {
			Result string
			Tabs   []snapshotObject
		}
	}
	if e != nil || json.Unmarshal(raw, &out) != nil || out.Stash.Result != "PARTIAL" || len(out.Stash.Tabs) != 5 || g.scans != 5 || strings.Join(g.commands, " ") != "LEFT LEFT LEFT LEFT" {
		t.Fatal(e, string(raw))
	}
	for i, p := range out.Stash.Tabs {
		if i < 4 {
			if p["result"] != "COMPLETE" || p["items"] == nil {
				t.Fatal(p)
			}
		} else if p["result"] != "PARTIAL" || p["reason"] != "OCCUPANCY_CHANGED" || p["items"] != nil || len(p) != 7 {
			t.Fatal(p)
		}
	}
	for _, ev := range rep.payloads {
		if strings.Contains(string(ev), "OCCUPANCY_CHANGED") {
			return
		}
	}
	t.Fatal("missing change event")
}
