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

// The simulated UI changes independently of the result of a key or click.
type snapshotUI struct {
	fault, panel                                      string
	tab, section, clock, clicks, checks, scans, moves int
	measurements, jumps                               int
	tabKeys, currencyReads                            int
	firstCurrency                                     string
	scanned                                           []int
	cancel                                            context.CancelFunc
	key                                               *inputaction.Package
	click, sectionClick, move                         *pointeraction.Package
}

type snapshotObject = map[string]any

func (u *snapshotUI) stamp() string {
	u.clock++
	return time.Unix(1000+int64(u.clock), 0).UTC().Format(time.RFC3339)
}

func textBox(x, y, width int, text string) snapshotObject {
	return snapshotObject{"text": text, "recognitionConfidence": .97, "detectionConfidence": .92, "points": []snapshotObject{
		{"x": x, "y": y}, {"x": x + width, "y": y}, {"x": x + width, "y": y + 30}, {"x": x, "y": y + 30},
	}}
}

func (u *snapshotUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	stamp := u.stamp()
	out := snapshotObject{"processId": 7, "capturedAt": stamp}
	switch id {
	case "poe2/snapshot-panel":
		tab, kind, section := 0, "NONE", 0
		if u.panel == "STASH" {
			tab = u.tab
			kind = []string{"", "NORMAL", "FRAGMENTS", "CURRENCY", "GEMS_VISIBLE"}[tab]
			if tab == 2 {
				section = u.section
			}
			if u.fault == "unsupported" && tab == 2 {
				kind = "UNSUPPORTED"
				section = 0
			}
		}
		out["panel"], out["selected"], out["tabCount"], out["layout"], out["section"] = u.panel, tab, 4, kind, section
		if tab == 3 && (u.scans == 1 || u.fault == "late-open") {
			u.currencyReads++
			switch u.currencyReads {
			case 1:
				if strings.HasPrefix(u.fault, "late-") {
					u.firstCurrency = stamp
					out["layout"] = "UNSUPPORTED"
				}
			case 2:
				switch u.fault {
				case "late-pid":
					out["processId"] = 8
				case "late-selection":
					out["selected"] = 2
				case "late-count":
					out["tabCount"] = 5
				case "late-stale":
					out["capturedAt"] = u.firstCurrency
				case "late-child":
					return nil, errors.New("entry observation failed")
				case "changed-known":
					out["layout"] = "UNSUPPORTED"
				}
			}
		}
	case "poe2/snapshot-key":
		if err := u.key.ValidateInput(in); err != nil {
			return nil, err
		}
		switch in["key"] {
		case "ESCAPE":
			if u.panel != "STASH" {
				return nil, errors.New("unexpected Escape")
			}
			if u.fault != "blocked-close" {
				u.panel = "HUD"
			}
		case "C":
			if u.panel == "STASH" {
				return nil, errors.New("still in stash")
			}
			if u.panel == "CHARACTER" {
				u.panel = "HUD"
			} else if u.fault != "ignored" {
				u.panel = "CHARACTER"
			}
		case "LEFT":
			u.tabKeys++
			u.tab--
		case "RIGHT":
			u.tabKeys++
			if u.fault != "stuck" {
				u.tab++
			}
		}
	case "poe2/stash-move":
		if err := u.move.ValidateInput(in); err != nil {
			return nil, err
		}
		u.moves++
	case "poe2/stash-label", "poe2/gem-count":
		provider := "DirectML"
		if u.fault == "provider" {
			provider = "other"
		}
		w, h := 640, 408
		regions := []snapshotObject{textBox(400, 115, 108, "公會倉庫")}
		if id == "poe2/gem-count" {
			w, h = 300, 64
			count := "1/500"
			if u.fault == "missing-gem" {
				count = "2/500"
			}
			regions = []snapshotObject{textBox(99, 12, 90, count)}
		} else if u.fault != "guild" {
			regions = append(regions, textBox(146, 132, 56, "unreliable"))
			if u.fault == "ambiguous" {
				regions = append(regions, textBox(250, 120, 56, "倉庫"))
			}
		}
		out = snapshotObject{"regions": regions,
			"evidence": snapshotObject{"capturedAt": stamp, "frame": snapshotObject{"width": 2560, "height": 1440, "foreground": snapshotObject{"processId": 7, "executableName": "PathOfExileSteam.exe"}}, "image": snapshotObject{"width": w, "height": h}},
			"models":   snapshotObject{"provider": provider, "adapterIndex": 0, "detectionArtifactId": "ppocrv6-small-det-onnx-official", "recognitionArtifactId": "ppocrv6-small-rec-onnx-official-w480"}}
	case "poe2/stash-label-check":
		u.checks++
		out["matched"] = u.fault != "moved" || u.checks == 1
		if u.fault == "lost" {
			out["processId"] = 8
		}
		if u.fault == "stale" {
			out["capturedAt"] = "1970-01-01T00:00:00Z"
		}
		if u.fault == "cancel" {
			u.cancel()
			return nil, ctx.Err()
		}
	case "poe2/snapshot-click":
		if err := u.click.ValidateInput(in); err != nil {
			return nil, err
		}
		if u.panel != "HUD" || u.checks != 2 || fmt.Sprint(in["x"]) != "851" || fmt.Sprint(in["y"]) != "320" {
			return nil, fmt.Errorf("unchecked point %v", in)
		}
		u.clicks++
		if u.fault != "not-opened" {
			u.panel = "STASH"
			u.tab = 3
			if u.fault == "forward" {
				u.tab = 1
			}
		}
	case "poe2/stash-scan":
		u.scans++
		u.scanned = append(u.scanned, u.tab)
		if in["mode"] != "ITEMS" || in["modifier"] != "CTRL" || fmt.Sprint(in["expectedProcessId"]) != "7" {
			return nil, errors.New("invalid scan inputs")
		}
		if u.fault == "broken" {
			return nil, errors.New("broken scan")
		}
		cell := snapshotObject{"copy": "FRESH", "state": "OCCUPIED", "width": 1, "height": 1, "row": 1, "column": 1, "itemClass": "Sample", "name": "Distinct", "rarity": "Normal"}
		out = snapshotObject{"processId": 7, "mode": "ITEMS", "layout": in["layout"], "cells": []snapshotObject{cell}, "result": "COMPLETE"}
		if u.tab == 1 {
			want, ok := in["expectedTab"].(snapshotObject)
			if !ok || fmt.Sprint(want["index"]) != "1" || fmt.Sprint(want["count"]) != "4" {
				return nil, errors.New("missing grid selection precondition")
			}
			out["source"], out["times"], out["verifiedTimes"] = "resident-wgc", []string{stamp}, []string{u.stamp()}
			grid := snapshotObject{"selected": u.tab, "tabCount": 4, "capturedAt": u.stamp()}
			switch u.fault {
			case "grid-selection":
				grid["selected"] = 2
			case "grid-count":
				grid["tabCount"] = 5
			case "grid-stale":
				grid["capturedAt"] = stamp
			case "grid-source":
				out["source"] = "other"
			}
			out["verifiedGrid"] = grid
		} else if _, ok := in["expectedTab"]; ok {
			return nil, errors.New("grid precondition on a special tab")
		}
	case "poe2/stash-section-click":
		if err := u.sectionClick.ValidateInput(in); err != nil {
			return nil, err
		}
		if fmt.Sprint(in["x"]) == "756" {
			if u.tab != 1 || u.panel != "STASH" || fmt.Sprint(in["y"]) != "152" || u.scans != 2 {
				return nil, errors.New("wrong index target")
			}
			u.jumps++
			if u.fault != "missed-tab" {
				u.tab = 3
			}
			break
		}
		if u.tab != 2 || u.panel != "STASH" {
			return nil, errors.New("invalid section page")
		}
		if u.fault != "section" {
			u.section = map[string]int{"164": 1, "333": 2, "503": 3}[fmt.Sprint(in["x"])]
		}
	case "poe2/stash-special":
		u.measurements++
		out["checked"], out["measurement"], out["candidates"] = 2, "COUNTERS", []any{}
		if u.fault == "counter" && u.section == 2 {
			out["candidates"] = []snapshotObject{{"row": 1, "column": 1, "x": 100, "y": 100, "state": "COUNTER"}}
		}
		if u.measurements == 2 {
			switch u.fault {
			case "content-changed":
				out["candidates"] = []snapshotObject{{"row": 1, "column": 1, "x": 364, "y": 348, "state": "UNKNOWN"}}
			case "selection-changed":
				u.section = 2
			}
		}
	case "poe2/currency-scan":
		if u.tab != 3 || u.panel != "STASH" {
			return nil, errors.New("wrong final tab")
		}
		slots := []snapshotObject{}
		for i := 0; i < 37; i++ {
			slots = append(slots, snapshotObject{"row": i/9 + 1, "column": 1 + i%9, "x": 60 + 80*(i%9), "y": 60 + 80*(i/9), "name": fmt.Sprint(i), "nameZh": "示例"})
		}
		out["slots"], out["hud"], out["source"], out["schemaVersion"] = slots, "KEYBOARD", "resident-wgc", 1
		out["crop"] = snapshotObject{"left": 22, "top": 169, "width": 840, "height": 648}
	default:
		return nil, fmt.Errorf("unexpected action %s", id)
	}
	return json.Marshal(out)
}

func TestPoE2Snapshot(t *testing.T) {
	dir, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(dir, "snapshot"))
	if err != nil {
		t.Fatal(err)
	}
	key, err := inputaction.Load(filepath.Join(dir, "snapshot-key"))
	if err != nil {
		t.Fatal(err)
	}
	pointer := func(name string) *pointeraction.Package {
		p, err := pointeraction.Load(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	normal, section, move := pointer("snapshot-click"), pointer("stash-section-click"), pointer("stash-move")
	for row := 0; row < 24; row++ {
		y := ((139+row*63/2)*3 + 2) / 4
		if err := section.ValidateInput(snapshotObject{"expectedProcessId": 7, "x": 756, "y": y}); err != nil {
			t.Fatal(err)
		}
		if section.ValidateInput(snapshotObject{"expectedProcessId": 7, "x": 678, "y": y}) == nil {
			t.Fatal("accepted a click on the selection indicator outside the tab")
		}
		if section.ValidateInput(snapshotObject{"expectedProcessId": 7, "x": 756, "y": y + 1}) == nil {
			t.Fatal("accepted a click away from the row centre")
		}
	}
	failures := map[string]string{
		"late-pid": "PID_CHANGED", "late-selection": "TAB_CHANGED", "late-count": "TAB_CHANGED",
		"late-stale": "STALE_FRAME", "late-child": "entry observation failed", "changed-known": "LAYOUT_CHANGED",
		"blocked-close": "PANEL_MISMATCH",
		"guild":         "NOT_UNIQUE", "ambiguous": "NOT_UNIQUE", "ignored": "PANEL_MISMATCH", "moved": "LABEL_CHANGED", "lost": "PID_CHANGED", "stale": "STALE_FRAME",
		"provider": "OCR_SOURCE", "cancel": "cancel", "stuck": "TAB_CHANGED", "section": "WRONG_SECTION", "not-opened": "PANEL_MISMATCH", "broken": "broken scan", "invalid": "schema",
		"content-changed": "SECTION_CONTENT_CHANGED", "selection-changed": "SECTION_SELECTION_CHANGED", "missed-tab": "TAB_CHANGED",
		"grid-stale": "STALE_FRAME", "grid-selection": "TAB_CHANGED", "grid-count": "TAB_CHANGED", "grid-source": "SCAN_SOURCE",
	}
	for _, test := range []string{
		"success", "forward", "open", "open-stash", "blocked-close", "missing-gem", "unsupported", "counter",
		"invalid", "guild", "ambiguous", "ignored", "moved", "lost", "stale", "provider", "cancel", "stuck",
		"section", "not-opened", "broken", "content-changed", "selection-changed", "missed-tab",
		"late-open", "late-tab", "late-pid", "late-selection", "late-count", "late-stale", "late-child", "changed-known",
		"grid-stale", "grid-selection", "grid-count", "grid-source",
	} {
		t.Run(test, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			u := &snapshotUI{fault: test, panel: "HUD", section: 2, cancel: cancel, key: key, click: normal, sectionClick: section, move: move}
			if test == "open" {
				u.panel = "CHARACTER"
			}
			if test == "open-stash" || test == "blocked-close" {
				u.panel, u.tab = "STASH", 3
			}
			rep := &fixtureReporter{}
			in := snapshotObject{"modifier": "CTRL"}
			if test == "invalid" {
				in["x"] = 123
			}
			data, err := (Runner{Sleep: immediateSleep}).Run(ctx, pkg, in, u, rep)
			settles := 0
			for _, payload := range rep.payloads {
				if strings.Contains(string(payload), `"SETTLE"`) {
					settles++
				}
			}
			wantSettle := 0
			if strings.HasPrefix(test, "late-") || test == "unsupported" {
				wantSettle = 1
			}
			if settles != wantSettle {
				t.Fatalf("settles=%d, want %d", settles, wantSettle)
			}
			if test == "late-tab" && (u.tabKeys != 4 || u.currencyReads != 3) {
				t.Fatalf("expected one observation without extra navigation, keys=%d reads=%d", u.tabKeys, u.currencyReads)
			}
			if want := failures[test]; want != "" {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("want %s, got %v", want, err)
				}
				switch test {
				case "broken", "section", "stuck", "not-opened":
				case "grid-stale", "grid-selection", "grid-count", "grid-source":
					if u.jumps != 0 || u.tab != 1 || u.scans != 2 {
						t.Fatal("navigated after invalid grid verification")
					}
				case "late-pid", "late-selection", "late-count", "late-stale", "late-child", "changed-known":
					if u.tab != 3 || u.tabKeys != 2 || u.currencyReads != 2 || u.scans != 1 || u.jumps != 0 {
						t.Fatal("continued after unverified currency selection")
					}
				case "missed-tab":
					if u.jumps != 1 || u.tab != 1 {
						t.Fatal("repeated unconfirmed click")
					}
				case "content-changed", "selection-changed":
					if u.measurements != 2 || u.tab != 2 {
						t.Fatal("continued after changed section")
					}
				default:
					if u.clicks > 0 || u.scans > 0 {
						t.Fatal("acted before verification")
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				CharacterImage snapshotObject
				Stash          struct {
					Result string
					Tabs   []struct {
						Index          int
						Layout, Result string
						Items          []snapshotObject
					}
				}
			}
			if err = json.Unmarshal(data, &result); err != nil {
				t.Fatal(err)
			}
			want := "COMPLETE"
			if test == "missing-gem" || test == "unsupported" || test == "counter" {
				want = "PARTIAL"
			}
			if result.Stash.Result != want || len(result.Stash.Tabs) != 4 || u.scans != 2 || u.clicks != 1 || u.section != 2 || u.tab != 3 {
				t.Fatalf("wrong coverage %+v", result.Stash)
			}
			for i, tab := range result.Stash.Tabs {
				if tab.Index != i+1 {
					t.Fatal("report order depends on scan direction")
				}
			}
			if test == "forward" && u.scanned[0] != 1 || test != "forward" && u.scanned[0] != 4 {
				t.Fatal("did not start at nearest end")
			}
			if test == "forward" && u.jumps != 0 || test != "forward" && u.jumps != 1 {
				t.Fatal("unexpected index jump count")
			}
			frames := 0
			for i, typ := range rep.types {
				if typ == "action.poe2.character-frame" {
					frames++
				}
				if strings.Contains(string(rep.payloads[i]), "Distinct") {
					t.Fatal("item name exposed in progress")
				}
			}
			if frames != 1 || result.CharacterImage["openedAt"] == nil || result.CharacterImage["crop"] == nil {
				t.Fatal("missing image opportunity")
			}
		})
	}
}

type itemScan struct {
	*stashCaller
	scenario  string
	footprint int
}

func (c *itemScan) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if id == "poe2/stash-footprint" {
		c.footprint++
		wantRows := map[string]string{"1": "3", "2": "2"}[fmt.Sprint(in["row"])]
		if fmt.Sprint(in["scanRows"]) != wantRows {
			return nil, errors.New("must retain UNKNOWN and include the first EMPTY guard")
		}
		width, height, pid := 2, 2, 7
		if c.scenario == "bad-pid" {
			pid = 99
		}
		if c.scenario == "obscured" || (c.scenario == "late" || c.scenario == "stale-hover") && c.footprint == 1 {
			width, height = 0, 0
		}
		if c.scenario == "invalid-shape" {
			height = 3
		}
		stamp := 10 + c.footprint
		if c.scenario == "stale-hover" {
			stamp = 10
		}
		return json.Marshal(snapshotObject{"width": width, "height": height, "processId": pid, "capturedAt": fmt.Sprintf("2026-01-01T00:00:%02dZ", stamp)})
	}
	raw, err := c.stashCaller.Call(ctx, id, in)
	if err != nil || id != "poe2/stash-grid" {
		return raw, err
	}
	var response snapshotObject
	if err = json.Unmarshal(raw, &response); err != nil {
		return nil, err
	}
	for i, slot := range response["cells"].([]any) {
		s := slot.(snapshotObject)
		s["row"], s["column"], s["state"] = i/12+1, i%12+1, "EMPTY"
		if i/12 < 2 && i%12 < 4 && c.scenario != "empty" {
			s["state"] = "OCCUPIED"
			if i == 12 {
				s["state"] = "UNKNOWN"
			}
		}
	}
	return json.Marshal(response)
}

func TestPoE2SnapshotItems(t *testing.T) {
	dir, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(dir, "stash-scan"))
	if err != nil {
		t.Fatal(err)
	}
	move, err := pointeraction.Load(filepath.Join(dir, "stash-move"))
	if err != nil {
		t.Fatal(err)
	}
	cp, err := inputaction.Load(filepath.Join(dir, "stash-copy"))
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"identical", "late", "stale-hover", "empty", "cancel", "budget", "invalid-shape", "bad-pid", "obscured", "no-update", "invalid-input", "wrong-selection", "wrong-count", "wrong-layout"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c := &itemScan{stashCaller: &stashCaller{fault: scenario, move: move, copyPkg: cp}, scenario: scenario}
			if scenario == "cancel" {
				c.cancel = cancel
			}
			in := snapshotObject{"layout": "NORMAL", "mode": "ITEMS", "maxProbes": 8, "modifier": "CTRL", "expectedProcessId": 7}
			switch scenario {
			case "identical":
				in["expectedTab"] = snapshotObject{"index": 1, "count": 4}
			case "wrong-selection":
				in["expectedTab"] = snapshotObject{"index": 2, "count": 4}
			case "wrong-count":
				in["expectedTab"] = snapshotObject{"index": 1, "count": 3}
			case "wrong-layout":
				in["expectedTab"] = snapshotObject{"index": 1, "count": 4}
				in["layout"] = "GEMS_VISIBLE"
			}
			if scenario == "budget" {
				in["maxProbes"] = 1
			}
			if scenario == "invalid-input" {
				in["layout"] = "CURRENCY"
			}
			out, err := (Runner{Sleep: immediateSleep}).Run(ctx, pkg, in, c, &fixtureReporter{})
			if c.moves > 0 && !c.parked {
				t.Fatal("failed to park")
			}
			if fail := map[string]string{"invalid-input": "schema", "budget": "budget", "bad-pid": "PID", "invalid-shape": "conflicts", "cancel": "cancel", "stale-hover": "Stale",
				"wrong-selection": "Unexpected stash selection", "wrong-count": "Unexpected stash selection", "wrong-layout": "schema"}[scenario]; fail != "" {
				if err == nil || !strings.Contains(err.Error(), fail) {
					t.Fatalf("want %s, got %v", fail, err)
				}
				if scenario == "budget" && c.copies != 1 || scenario == "invalid-input" && c.sweeps != 0 {
					t.Fatal("guard failed")
				}
				if strings.HasPrefix(scenario, "wrong-") && (c.sweeps != 0 || c.moves != 0 || c.copies != 0) {
					t.Fatal("started scanning before verifying page")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				Result       string
				Copied       int
				VerifiedGrid struct {
					Selected, TabCount int
					CapturedAt         string
				}
				Cells []struct {
					Row, Column, Width, Height int
					Name, Copy                 string
				}
			}
			if err = json.Unmarshal(out, &result); err != nil {
				t.Fatal(err)
			}
			if g := result.VerifiedGrid; g.Selected != 1 || g.TabCount != 4 || g.CapturedAt != "2026-01-01T00:00:06Z" {
				t.Fatal("missing final grid evidence", g)
			}
			switch scenario {
			case "late":
				if result.Result != "COMPLETE" || c.footprint != 3 || c.copies != 2 || c.moves != 3 {
					t.Fatal("settling a late highlight must not repeat input")
				}
			case "identical":
				if result.Result != "COMPLETE" || result.Copied != 2 || c.footprint != 2 || c.sweeps != 2 || result.Cells[0].Name != result.Cells[2].Name || result.Cells[0].Width != 2 || result.Cells[2].Height != 2 {
					t.Fatal("two identical adjacent items must remain distinct")
				}
			case "empty":
				if c.moves != 0 || c.sweeps != 2 || result.Copied != 0 {
					t.Fatal("empty page should be read-only and verified")
				}
			default:
				if result.Result != "PARTIAL" {
					t.Fatal("lost incomplete evidence")
				}
			}
		})
	}
}
