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
	"github.com/qoli/WindowsAgent/internal/ocrregionsaction"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
)

func snapshotDetail(kind, rarity, name, property string) snapshotObject {
	return snapshotObject{"status": "FRESH", "fields": []string{kind, rarity, name},
		"sections": [][]string{{"基底"}, {property}, {}, {"+12 to Strength"}}, "fingerprint": strings.Repeat("b", 64)}
}

func checkSnapshotDetails(t *testing.T, item snapshotObject) {
	t.Helper()
	if item["fingerprint"] != strings.Repeat("b", 64) || !strings.Contains(fmt.Sprint(item["sections"]), "] [] [+12 to Strength]]") {
		t.Fatal("lost copy data", item)
	}
}

// The simulated UI changes independently of the result of a key or click.
type snapshotUI struct {
	probeUsage, probeLimits                           []int
	labelAt, glyphAt                                  string
	nested                                            Caller
	navigation                                        fixtureReporter
	rail                                              string
	fault, panel                                      string
	mode                                              string
	commands, children                                []string
	sleep                                             func(context.Context, time.Duration) error
	tab, section, clock, clicks, checks, scans, moves int
	measurements, jumps, fixedCopies                  int
	switchReads, detections                           int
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

func wideLabel(x, y int) snapshotObject {
	box := textBox(x, y, 42, "unreliable")
	points := box["points"].([]snapshotObject)
	points[2]["y"], points[3]["y"] = y+24, y+24
	return box
}

func (u *snapshotUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	stamp := u.stamp()
	out := snapshotObject{"processId": 7, "capturedAt": stamp}
	switch id {
	case "poe2/inventory-grid":
		if in["layout"] != "PROBE" {
			return nil, errors.New("unexpected cell scan")
		}
		out["source"], out["rail"] = "resident-wgc", "NONE"
		if u.rail != "" {
			out["rail"] = u.rail
		}
	case "poe2/settled-backpack", "poe2/place-held-gem", "poe2/gem-window", "poe2/locate-gems", "poe2/ensure-keyboard-ui", "poe2/open-stash", "poe2/open-character", "poe2/close-panel", "poe2/open-inventory", "poe2/observe-ui", "poe2/select-stash-tab", "poe2/select-stash-section":
		u.children = append(u.children, id)
		path, err := filepath.Abs(filepath.Join("../../Rules/PathOfExileSteam.exe/Actions", strings.TrimPrefix(id, "poe2/")))
		if err != nil {
			return nil, err
		}
		pkg, err := Load(path)
		if err != nil {
			return nil, err
		}
		sleep := u.sleep
		if sleep == nil {
			sleep = immediateSleep
		}
		caller := u.nested
		if caller == nil {
			caller = u
		}
		return (Runner{Sleep: sleep}).Run(ctx, pkg, in, caller, &u.navigation)
	case "poe2/snapshot-panel":
		out["inputMode"] = "KEYBOARD"
		if u.mode != "" {
			out["inputMode"] = u.mode
		}
		if u.fault == "lost-switch" && len(u.commands) != 0 {
			out["processId"] = 8
		}
		if u.fault == "old-switch" && len(u.commands) != 0 {
			out["capturedAt"] = "1970-01-01T00:00:00Z"
		}
		if u.fault == "mode-changed" && u.checks == 1 {
			out["inputMode"] = "CONTROLLER"
		}
		if strings.HasPrefix(u.fault, "transition-") && len(u.commands) == 1 && u.panel == "CHARACTER" {
			u.switchReads++
			// During the controller transition the game can hide all UI.
			// A strict verifyPanel request would terminate the child here.
			if u.switchReads <= 5 {
				if in["verifyPanel"] != nil {
					return nil, errors.New("SNAPSHOT_PANEL_MISMATCH")
				}
				out["panel"], out["inputMode"] = "UNKNOWN", "UNKNOWN"
				switch u.switchReads {
				case 1:
					out["panel"], out["inputMode"] = "HUD", "CONTROLLER"
				case 3:
					switch u.fault {
					case "transition-stale":
						out["capturedAt"] = time.Unix(999+int64(u.clock), 0).UTC().Format(time.RFC3339)
					case "transition-failure":
						return nil, errors.New("panel observer failed")
					case "transition-stash":
						out["panel"], out["inputMode"] = "STASH", "KEYBOARD"
					}
				case 5:
					out["panel"], out["inputMode"] = "HUD", "KEYBOARD"
				}
				return json.Marshal(out)
			}
		}
		tab, kind, section := 0, "NONE", 0
		if u.panel == "STASH" {
			tab = u.tab
			kind = []string{"", "NORMAL", "FRAGMENTS", "CURRENCY", "GEMS_VISIBLE"}[tab]
			if tab == 2 {
				section = u.section
			}
			if u.probeUsage != nil && tab != 3 {
				kind, section = "QUAD", 0
			}
			if u.fault == "unsupported" && tab == 2 {
				kind = "UNSUPPORTED"
				section = 0
			}
		}
		out["panel"], out["selected"], out["tabCount"], out["layout"], out["section"] = u.panel, tab, 4, kind, section
		if u.fault == "slow-open" && u.clicks == 1 && u.switchReads == 0 {
			u.switchReads++
			out["panel"], out["selected"], out["layout"] = "HUD", 0, "NONE"
		}
		if tab == 4 && in["gemViewport"] == true {
			out["gemRows"] = []int{322}
		}
		if u.fault == "stale-section" && u.measurements == 2 {
			out["capturedAt"] = time.Unix(999+int64(u.clock), 0).UTC().Format(time.RFC3339)
		}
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
		u.commands = append(u.commands, in["key"].(string))
		switch in["key"] {
		case "I":
			if u.fault != "ignored" {
				u.rail = "KEYBOARD"
			}
		case "ESCAPE":
			if u.rail != "" {
				u.rail = ""
				u.panel = "HUD"
				break
			}
			if u.panel != "STASH" {
				return nil, errors.New("unexpected Escape")
			}
			if u.fault != "blocked-close" {
				u.panel = "HUD"
			}
		case "C":
			if u.fault != "stuck-controller" && u.fault != "ignored" {
				u.mode = "KEYBOARD"
			}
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
	case "poe2/stash-label", "poe2/stash-label-wide", "poe2/stash-label-low", "poe2/gem-count":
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
		} else {
			u.detections++
			u.labelAt = stamp
			want := "poe2/stash-label"
			if u.detections > 1 {
				want = "poe2/stash-label-wide"
			}
			if u.detections == 3 && u.fault != "settling-label" {
				want = "poe2/stash-label-low"
			}
			if id != want {
				return nil, fmt.Errorf("unexpected search order %s %d", id, u.detections)
			}
			if id == "poe2/stash-label-low" {
				w, h = 660, 396
				if strings.HasPrefix(u.fault, "wide-low") {
					regions = append(regions, wideLabel(437, 279), textBox(555, 287, 80, "公會倉庫"))
					if u.fault == "wide-low-duplicate" {
						regions = append(regions, wideLabel(290, 270))
					}
					if u.fault == "wide-low-stale" {
						stamp = "1970-01-01T00:00:00Z"
					}
				}
			} else if id == "poe2/stash-label-wide" {
				w, h = 660, 396
				if u.fault == "wide-provider" {
					provider = "other"
				}
				if u.fault == "wide-stale" {
					stamp = "1970-01-01T00:00:00Z"
				}
				if strings.HasPrefix(u.fault, "wide-low") {
					if u.fault != "wide-low-miss" {
						regions = append(regions, wideLabel(437, 372))
					}
				} else if u.fault != "guild" {
					// At 4/3 scale the reference centre (90,116) is native (880,291).
					if u.fault == "wide-upper" || u.fault == "wide-upper-drift" {
						regions = append(regions, wideLabel(122, 23), textBox(203, 29, 80, "公會倉庫"))
					} else {
						regions = append(regions, wideLabel(69, 104))
					}
					if u.fault == "wide-ambiguous" {
						regions = append(regions, wideLabel(289, 194))
					}
				}
			} else if strings.HasPrefix(u.fault, "wide-") {
				regions = append(regions, textBox(0, 2, 56, "倉庫"))
			} else if u.fault != "guild" && u.fault != "settling-label" {
				regions = append(regions, textBox(146, 132, 56, "unreliable"))
				if u.fault == "ambiguous" {
					regions = append(regions, textBox(250, 120, 56, "倉庫"))
				}
			}
		}
		out = snapshotObject{"regions": regions,
			"evidence": snapshotObject{"capturedAt": stamp, "frame": snapshotObject{"width": 2560, "height": 1440, "foreground": snapshotObject{"processId": 7, "executableName": "PathOfExileSteam.exe"}}, "image": snapshotObject{"width": w, "height": h}},
			"models":   snapshotObject{"provider": provider, "adapterIndex": 0, "detectionArtifactId": "ppocrv6-small-det-onnx-official", "recognitionArtifactId": "ppocrv6-small-rec-onnx-official-w480"}}
	case "poe2/stash-label-check":
		if strings.HasPrefix(u.fault, "wide-low") {
			if u.fault != "wide-low-duplicate" && (in["x"] != int64(1371) || in["y"] != int64(708)) {
				return nil, fmt.Errorf("bad lower centre %v", in)
			}
		} else if strings.HasPrefix(u.fault, "wide-upper") {
			if in["x"] != int64(951) || in["y"] != int64(183) {
				return nil, fmt.Errorf("wrong upper point %v", in)
			}
		} else if u.detections > 1 && u.fault != "wide-ambiguous" && (in["x"] != int64(880) || in["y"] != int64(291)) {
			return nil, fmt.Errorf("wrong native point %v", in)
		}
		u.glyphAt = stamp
		u.checks++
		out["matched"] = (u.fault != "moved" && u.fault != "wide-moved" && u.fault != "wide-upper-drift") || u.checks == 1
		if u.fault == "wide-low-guild" || (u.fault == "wide-low-drift" && u.checks > 1) || u.fault == "settling-label" && u.detections == 2 {
			out["matched"] = false
		}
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
		wantChecks := 2
		if u.fault == "settling-label" {
			wantChecks++
		}
		wantX, wantY := int64(851), int64(320)
		if u.detections > 1 {
			wantX, wantY = 660, 218
			if u.fault == "wide-upper" {
				wantX, wantY = 713, 137
			}
			if u.detections == 3 && strings.HasPrefix(u.fault, "wide-low") {
				wantX, wantY = 1028, 531
			}
		}
		if u.panel != "HUD" || u.checks != wantChecks || in["x"] != wantX || in["y"] != wantY {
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
	case "poe2/stash-grid":
		if u.tab != 4 || in["layout"] != "GEMS_VISIBLE" || fmt.Sprint(in["gemViewport"]) != "[322]" {
			return nil, errors.New("unexpected viewport")
		}
		if len(u.scanned) == 0 || u.scanned[len(u.scanned)-1] != 4 {
			u.scans++
			u.scanned = append(u.scanned, u.tab)
		}
		cells := make([]snapshotObject, 12)
		for i := range cells {
			cells[i] = snapshotObject{"row": 1, "column": i + 1, "x": 72 + 64*i, "y": 322, "state": "EMPTY"}
		}
		cells[0]["state"] = "OCCUPIED"
		out = snapshotObject{"processId": 7, "times": []string{stamp}, "source": "resident-wgc", "cells": cells, "gemScroll": "OTHER", "gemThumb": []int{}}
	case "poe2/stash-scan":
		u.scans++
		u.scanned = append(u.scanned, u.tab)
		if in["itemDetails"] != true || in["mode"] != "ITEMS" || in["modifier"] != "CTRL" || fmt.Sprint(in["expectedProcessId"]) != "7" {
			return nil, errors.New("invalid scan inputs")
		}
		if u.fault == "broken" {
			return nil, errors.New("broken scan")
		}
		cell := snapshotObject{"copy": "FRESH", "state": "OCCUPIED", "width": 1, "height": 1, "row": 1, "column": 1, "itemClass": "Sample", "name": "Distinct", "rarity": "Normal"}
		detail := snapshotDetail("Sample", "Normal", "Distinct", "Sockets: S")
		cell["sections"], cell["fingerprint"] = detail["sections"], detail["fingerprint"]
		out = snapshotObject{"processId": 7, "mode": "ITEMS", "layout": in["layout"], "cells": []snapshotObject{cell}, "result": "COMPLETE"}
		if u.tab == 4 && u.probeUsage == nil {
			return nil, errors.New("used the single-page reader for a scrolling tab")
		}
		if u.tab == 1 || u.probeUsage != nil {
			policy := "DATA_GRID"
			if u.fault == "legacy-ml" {
				policy = "ML_GRID"
			}
			want, ok := in["expectedTab"].(snapshotObject)
			if !ok || fmt.Sprint(want["index"]) != fmt.Sprint(u.tab) || fmt.Sprint(want["count"]) != "4" || in["extentPolicy"] != policy || fmt.Sprint(in["maxInteriorProbes"]) != "4" {
				return nil, errors.New("missing grid selection precondition")
			}
			if policy == "ML_GRID" {
				out["extentPolicy"] = "ML_GRID"
				cell["mlExtent"], cell["itemClass"] = true, "戒指"
				out["landingPlan"] = snapshotObject{"model": "poe2-cross-knn-v3", "sampling": "CROSS", "profileTimes": []string{u.stamp()}, "inferenceMs": 2, "readyMs": 8,
					"points": []snapshotObject{{"row": 1, "column": 1, "x": 58, "y": 203, "width": 1, "height": 1, "predictedClass": "戒指", "similarity": 960, "classGap": 100, "sizeGap": 1000}}}
			} else {
				out["extentPolicy"], out["probes"] = "DATA_GRID", 1
				cell["dataExtent"], cell["itemClass"] = true, "戒指"
			}
			out["source"], out["times"], out["verifiedTimes"] = "resident-wgc", []string{stamp}, []string{u.stamp()}
			grid := snapshotObject{"selected": u.tab, "tabCount": 4, "capturedAt": u.stamp()}
			switch u.fault {
			case "grid-stack":
				cell["unresolved"], cell["stackIssue"], out["result"] = true, "INVALID_STACK", "PARTIAL"
			case "grid-unresolved":
				delete(cell, "width")
				delete(cell, "height")
				delete(cell, "dataExtent")
				cell["state"], cell["unresolved"] = "UNKNOWN", true
				out["result"] = "PARTIAL"
			case "grid-conflict":
				delete(cell, "dataExtent")
				cell["width"], cell["state"], cell["unresolved"] = 2, "UNKNOWN", true
				cell["extentConflict"] = snapshotObject{"source": "MEASURE", "measuredRow": 1, "measuredColumn": 1, "measuredAt": stamp, "measuredWidth": 2, "measuredHeight": 1, "expectedWidth": 1, "expectedHeight": 1}
				out["result"] = "PARTIAL"
			case "grid-selection":
				grid["selected"] = 2
			case "grid-count":
				grid["tabCount"] = 5
			case "grid-stale":
				grid["capturedAt"] = stamp
			case "grid-source":
				out["source"] = "other"
			case "grid-policy":
				delete(out, "extentPolicy")
			case "grid-plan":
				out["landingPlan"] = snapshotObject{}
			}
			if u.probeUsage != nil {
				u.probeLimits = append(u.probeLimits, int(in["maxProbes"].(int64)))
				out["probes"] = u.probeUsage[u.scans-1]
			}
			out["verifiedGrid"] = grid
		} else if _, ok := in["expectedTab"]; ok || in["extentPolicy"] != nil || in["maxInteriorProbes"] != nil {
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
		if u.section == 3 {
			out["checked"], out["measurement"] = 96, "TRIAL_GRID"
			out["trialGroup"], out["trialPage"], out["trialCounts"] = 1, 1, []int{0, 0}
		}
		if strings.HasPrefix(u.fault, "fixed-") && u.section == 1 {
			out["measurement"] = "FIXED_SLOTS"
			out["candidates"] = []snapshotObject{{"row": 1, "column": 1, "x": 364, "y": 348, "state": "OCCUPIED"}}
		}
		if u.section == 1 && (u.fault == "fixed-unknown" || u.fault == "fixed-no-update") {
			out["candidates"].([]snapshotObject)[0]["state"] = "UNKNOWN"
		}
		if u.fault == "counter" && u.section == 2 {
			out["checked"], out["counts"] = 9, []int{1, 0, 0, 0, 0, 0, 0, 0, 0}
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
	case "poe2/snapshot-copy":
		if u.tab == 4 && in["x"] == int64(72) && in["y"] == int64(322) && in["modifier"] == "CTRL" {
			out = snapshotDetail("Sample", "Normal", "Gem", "Level: 4")
			break
		}
		u.fixedCopies++
		if !strings.HasPrefix(u.fault, "fixed-") || u.fixedCopies != 1 || u.measurements != 1 || u.section != 1 || fmt.Sprint(in["x"]) != "364" || fmt.Sprint(in["y"]) != "348" || in["modifier"] != "CTRL" {
			return nil, errors.New("unexpected special copy")
		}
		if u.fault == "fixed-no-update" {
			out = snapshotObject{"status": "NO_UPDATE"}
			break
		}
		out = snapshotDetail("Sample", "Normal", "Example", "堆疊數量: 3 / 1,000")
		if u.fault == "fixed-invalid" {
			out = snapshotDetail("Sample", "Normal", "Example", "堆疊數量: 3 / 1,00")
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

func TestPoE2SnapshotEntryActions(t *testing.T) {
	dir, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	key, err := inputaction.Load(filepath.Join(dir, "snapshot-key"))
	if err != nil {
		t.Fatal(err)
	}
	click, err := pointeraction.Load(filepath.Join(dir, "snapshot-click"))
	if err != nil {
		t.Fatal(err)
	}
	move, err := pointeraction.Load(filepath.Join(dir, "stash-move"))
	if err != nil {
		t.Fatal(err)
	}
	const keyboard, open = "poe2/ensure-keyboard-ui", "poe2/open-stash"
	for _, tc := range []struct {
		name, action, panel, mode, keys, wantPanel, failure string
		clicks                                              int
	}{
		{"keyboard", keyboard, "HUD", "KEYBOARD", "", "HUD", "", 0},
		{"sheet", keyboard, "CHARACTER", "KEYBOARD", "", "CHARACTER", "", 0},
		{"stash", keyboard, "STASH", "KEYBOARD", "", "STASH", "", 0},
		{"controller", keyboard, "HUD", "CONTROLLER", "C C", "HUD", "", 0},
		{"capture", keyboard, "HUD", "CONTROLLER", "C", "CHARACTER", "", 0},
		{"unknown", keyboard, "HUD", "UNKNOWN", "", "", "UNVERIFIED", 0},
		{"dialog", keyboard, "UNKNOWN", "UNKNOWN", "", "", "PANEL_MISMATCH", 0},
		{"wrong-pid", keyboard, "HUD", "CONTROLLER", "", "", "PID_CHANGED", 0},
		{"lost-switch", keyboard, "HUD", "CONTROLLER", "C", "", "PID_CHANGED", 0},
		{"old-switch", keyboard, "HUD", "CONTROLLER", "C", "", "STALE_FRAME", 0},
		{"stuck-controller", keyboard, "HUD", "CONTROLLER", "C", "", "UNVERIFIED", 0},
		{"ignored", keyboard, "HUD", "CONTROLLER", "C", "", "PANEL_MISMATCH", 0},
		{"already", open, "STASH", "KEYBOARD", "", "STASH", "", 0},
		{"open", open, "HUD", "KEYBOARD", "", "STASH", "", 1},
		{"switch-open", open, "HUD", "CONTROLLER", "C C", "STASH", "", 1},
		{"character", open, "CHARACTER", "KEYBOARD", "", "", "PANEL_MISMATCH", 0},
		{"mode-changed", open, "HUD", "KEYBOARD", "", "", "PANEL_MISMATCH", 0},
		{"wide-low", open, "HUD", "KEYBOARD", "", "STASH", "", 1},
		{"wide-low-miss", open, "HUD", "KEYBOARD", "", "STASH", "", 1},
		{"wide-low-duplicate", open, "HUD", "KEYBOARD", "", "", "NOT_UNIQUE", 0},
		{"wide-low-stale", open, "HUD", "KEYBOARD", "", "", "STALE_FRAME", 0},
		{"wide-low-guild", open, "HUD", "KEYBOARD", "", "", "NOT_FOUND", 0},
		{"wide-low-drift", open, "HUD", "KEYBOARD", "", "", "LABEL_CHANGED", 0},
		{"wide-edge", open, "HUD", "KEYBOARD", "", "STASH", "", 1},
		{"wide-stale", open, "HUD", "KEYBOARD", "", "", "STALE_FRAME", 0},
		{"wide-provider", open, "HUD", "KEYBOARD", "", "", "OCR_SOURCE", 0},
		{"wide-upper", open, "HUD", "KEYBOARD", "", "STASH", "", 1},
		{"wide-upper-drift", open, "HUD", "KEYBOARD", "", "", "LABEL_CHANGED", 0},
		{"wide-ambiguous", open, "HUD", "KEYBOARD", "", "", "NOT_UNIQUE", 0},
		{"wide-moved", open, "HUD", "KEYBOARD", "", "", "LABEL_CHANGED", 0},
		{"guild", open, "HUD", "KEYBOARD", "", "", "NOT_FOUND", 0},
		{"slow-open", open, "HUD", "KEYBOARD", "", "STASH", "", 1},
		{"not-opened", open, "HUD", "KEYBOARD", "", "", "PANEL_MISMATCH", 1},
		{"point", open, "HUD", "KEYBOARD", "", "", "schema", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &snapshotUI{fault: tc.name, panel: tc.panel, mode: tc.mode, tab: 1, key: key, click: click, move: move}
			in := snapshotObject{"expectedProcessId": 7}
			switch tc.name {
			case "capture":
				in["openCharacter"] = true
			case "point":
				in["x"] = 851
			case "wrong-pid":
				in["expectedProcessId"] = 8
			}
			raw, err := u.Call(context.Background(), tc.action, in)
			if strings.Join(u.commands, " ") != tc.keys || u.clicks != tc.clicks || u.moves != tc.clicks || u.scans != 0 {
				t.Fatalf("keys=%v clicks=%d moves=%d scans=%d err=%v", u.commands, u.clicks, u.moves, u.scans, err)
			}
			if tc.failure != "" {
				if err == nil || !strings.Contains(err.Error(), tc.failure) {
					t.Fatal(err, tc.failure)
				}
				return
			}
			var out snapshotObject
			if err != nil || json.Unmarshal(raw, &out) != nil {
				t.Fatal(err, string(raw))
			}
			if tc.name == "wide-low" {
				trace := fmt.Sprint(u.navigation.payloads)
				for _, e := range u.navigation.payloads {
					trace += string(e)
				}
				for _, key := range []string{"BOTTOM", "[760,320,880,528]", "VERIFIED"} {
					if !strings.Contains(trace, key) {
						t.Fatal(key, trace)
					}
				}
			}
			if tc.name == "wide-upper" {
				root, err := filepath.Abs("../../Rules/PathOfExileSteam.exe")
				if err != nil {
					t.Fatal(err)
				}
				cfg, err := ocrregionsaction.LoadForRule(filepath.Join(root, "Actions", "stash-label-wide"), root)
				if err != nil {
					t.Fatal(err)
				}
				r := cfg.ReferenceRegion
				if r.X+122+21 != 713 || r.Y+23+12 != 137 || r.Width != 660 || r.Height != 396 {
					t.Fatalf("detector and verified click diverge: %+v", r)
				}
			}
			if tc.name == "wide-edge" {
				trace := fmt.Sprint(u.navigation.types)
				for _, e := range u.navigation.payloads {
					trace += string(e)
				}
				for _, part := range []string{"CLIPPED", "[960,280,640,408]", "[760,136,880,528]", "VERIFIED"} {
					if !strings.Contains(trace, part) {
						t.Fatal(trace)
					}
				}
			}
			if tc.action == open {
				if (out["label"] == nil) != (tc.clicks == 0) || u.checks != 2*tc.clicks {
					t.Fatal("wrong label evidence", out)
				}
				if label, ok := out["label"].(snapshotObject); ok && (label["capturedAt"] != u.labelAt || label["verifiedAt"] != u.glyphAt) {
					t.Fatalf("label provenance %v, expected OCR=%s glyph=%s", label, u.labelAt, u.glyphAt)
				}
				out = out["opened"].(snapshotObject)
			}
			if out["panel"] != tc.wantPanel || out["inputMode"] != "KEYBOARD" || out["processId"] != 7.0 {
				t.Fatal(out)
			}
		})
	}
}

func TestPoE2SnapshotTransitionEvidence(t *testing.T) {
	dir, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	key, err := inputaction.Load(filepath.Join(dir, "snapshot-key"))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(filepath.Join(dir, "ensure-keyboard-ui"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		fault, failure string
	}{
		{"transition-delay", ""},
		{"transition-stale", "STALE_FRAME"},
		{"transition-failure", "panel observer failed"},
		{"transition-stash", "PANEL_MISMATCH"},
		{"transition-cancel", "cancel"},
		{"ignored", "timed out"},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			u := &snapshotUI{panel: "HUD", mode: "CONTROLLER", fault: tc.fault, key: key}
			report := &fixtureReporter{}
			var elapsed time.Duration
			r := Runner{Now: func() time.Time { return time.Unix(0, int64(elapsed)) }, Sleep: func(ctx context.Context, d time.Duration) error {
				elapsed += d
				if tc.fault == "transition-cancel" && u.switchReads == 2 {
					cancel()
				}
				return ctx.Err()
			}}
			out, err := r.Run(ctx, pkg, snapshotObject{"expectedProcessId": 7, "openCharacter": true}, u, report)
			if strings.Join(u.commands, " ") != "C" || u.clicks != 0 || elapsed > 15500*time.Millisecond {
				t.Fatalf("unexpected input or wait: %v %d %s", u.commands, u.clicks, elapsed)
			}
			if tc.failure != "" {
				if err == nil || !strings.Contains(err.Error(), tc.failure) {
					t.Fatalf("got %v, want %s", err, tc.failure)
				}
				if tc.fault == "ignored" && elapsed < 15*time.Second {
					t.Fatalf("ended early after %s", elapsed)
				}
				return
			}
			if err != nil || !strings.Contains(string(out), `"panel":"CHARACTER"`) || u.switchReads != 6 || len(report.payloads) != 7 {
				t.Fatalf("out=%s reads=%d events=%d err=%v", out, u.switchReads, len(report.payloads), err)
			}
			for i, raw := range report.payloads {
				var event snapshotObject
				if json.Unmarshal(raw, &event) != nil || event["waitingForCharacter"] != (i > 0 && i < 6) ||
					(i > 0 && event["command"] != "NONE") || (i == 3 && event["panel"] != "UNKNOWN") {
					t.Fatal(i, string(raw))
				}
			}
		})
	}
}

// Simulate a missing entry tree, override stash layout and section, and supply
// memory page reads. Reject legacy scans and copies while exercising navigation.
type memorySnapshotUI struct {
	*snapshotUI
	reads   []int
	missing bool
}

func (u *memorySnapshotUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	switch id {
	case "poe2/stash-page-memory":
		if in["entryTree"] != true || u.panel != "HUD" {
			return nil, fmt.Errorf("unexpected tree query %v", in)
		}
		return json.Marshal(snapshotObject{"processId": 7, "status": "TREE_MISSING"})
	case "poe2/stash-scan", "poe2/snapshot-copy", "poe2/gear-copy", "poe2/currency-scan":
		return nil, fmt.Errorf("unexpected legacy action %s", id)
	case "poe2/stash-page-read":
		if in["mode"] != "MEMORY_THEN_GRID" || in["surface"] != "STASH" || in["details"] != true || u.panel != "STASH" {
			return nil, fmt.Errorf("wrong source %v", in)
		}
		u.reads = append(u.reads, u.tab)
		if u.missing {
			return nil, errors.New("memory unavailable")
		}
		return json.Marshal(snapshotObject{"processId": 7, "surface": "STASH", "source": "process-memory", "status": "PARTIAL_ITEMS", "geometry": "12x12", "attempts": []any{snapshotObject{"source": "process-memory", "status": "PARTIAL_ITEMS"}}, "missing": []string{"fingerprint"}, "items": []any{snapshotObject{"row": 1, "column": 1, "width": 2, "height": 4, "metadataKey": "Example", "identification": "UNKNOWN"}}})
	}
	raw, err := u.snapshotUI.Call(ctx, id, in)
	if err == nil && id == "poe2/snapshot-panel" && u.panel == "STASH" {
		var obs snapshotObject
		if err = json.Unmarshal(raw, &obs); err != nil {
			return nil, err
		}
		obs["layout"], obs["section"] = "NORMAL", 0
		return json.Marshal(obs)
	}
	return raw, err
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
	for _, bad := range []snapshotObject{
		{"expectedProcessId": 7, "modifier": "CTRL", "checkpoint": snapshotObject{}},
		{"expectedProcessId": 7, "modifier": "CTRL", "tiers": []any{11}},
		{"expectedProcessId": 7, "visibleContent": true, "clipboard": true, "modifier": "CTRL"},
		{"expectedProcessId": 7, "includeCharacter": true, "modifier": "CTRL", "checkpoint": snapshotObject{}, "clipboard": true},
	} {
		if pkg.ValidateInput(bad) == nil {
			t.Fatal("accepted implicit or mixed clipboard mode", bad)
		}
	}
	for _, start := range []string{"KEYBOARD", "CONTROLLER", "modifier-only", "missing"} {
		t.Run("memory-"+start, func(t *testing.T) {
			u := &memorySnapshotUI{snapshotUI: &snapshotUI{panel: "HUD", fault: "forward", key: key, click: normal, sectionClick: section, move: move, sleep: immediateSleep}, missing: start == "missing"}
			u.nested = u
			in := snapshotObject{"expectedProcessId": 7}
			if start == "CONTROLLER" {
				u.mode = start
				in["visibleContent"] = true
				in["includeCharacter"] = true
			}
			if start == "modifier-only" {
				in["modifier"] = "CTRL"
			}
			rep := &fixtureReporter{}
			raw, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, u, rep)
			if u.missing {
				if err == nil || !strings.Contains(err.Error(), "memory unavailable") || len(u.reads) != 1 {
					t.Fatal(err, u.reads)
				}
				return
			}
			if err != nil || fmt.Sprint(u.reads) != "[1 2 3 4]" || !strings.Contains(string(raw), `"characterImage"`) || !strings.Contains(string(raw), `"VISIBLE_CONTENT"`) {
				t.Fatal(err, u.reads, string(raw))
			}
			commits := 0
			for _, payload := range rep.payloads {
				if strings.Contains(string(payload), `"field":"commit"`) {
					commits++
				}
			}
			if commits != 4 || u.clicks != 1 || u.fixedCopies != 0 {
				t.Fatal(commits, u.clicks, u.fixedCopies)
			}
		})
	}
	for _, tc := range []struct {
		name             string
		usage            []int
		limits           string
		checkpoint, fail bool
	}{
		{"full", []int{900, 800, 348}, "[1024 1024 348]", false, false},
		{"checkpoint", []int{900, 800, 348}, "[1024 1024 348]", true, false},
		{"over", []int{900, 800, 349}, "[1024 1024 348]", true, true},
		{"exhausted", []int{1024, 1024, 1}, "[1024 1024]", false, true},
	} {
		t.Run("probes-"+tc.name, func(t *testing.T) {
			u := &snapshotUI{fault: "forward", panel: "HUD", probeUsage: tc.usage, key: key, click: normal, sectionClick: section, move: move, sleep: immediateSleep}
			in := snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "clipboard": true}
			if tc.checkpoint {
				in["checkpoint"] = snapshotObject{}
			}
			rep := &fixtureReporter{}
			_, err := (Runner{Sleep: u.sleep}).Run(context.Background(), pkg, in, u, rep)
			if fmt.Sprint(u.probeLimits) != tc.limits || tc.fail != (err != nil) || err != nil && !strings.Contains(err.Error(), "SNAPSHOT_ITEM_LIMIT") {
				t.Fatalf("limits=%v err=%v", u.probeLimits, err)
			}
			if tc.fail {
				return
			}
			var end struct {
				Phase string
				Count int
			}
			if err := json.Unmarshal(rep.payloads[len(rep.payloads)-1], &end); err != nil || end.Phase != "END" || end.Count != 2048 {
				t.Fatal(end, err)
			}
		})
	}

	for _, tc := range []struct {
		name  string
		cp    snapshotObject
		count int
	}{
		{"all", snapshotObject{}, 4},
		{"subset", snapshotObject{"pages": []any{1, 2}, "tabCount": 4}, 2},
		{"resume", snapshotObject{"pages": []any{3, 4}}, 2},
		{"changed", snapshotObject{"tabCount": 3}, -1},
		{"duplicate", snapshotObject{"pages": []any{1, 1}}, -1},
		{"range", snapshotObject{"pages": []any{5}}, -1},
	} {
		t.Run("checkpoint-"+tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			u := &snapshotUI{fault: "success", panel: "HUD", section: 2, cancel: cancel, key: key, click: normal, sectionClick: section, move: move, sleep: immediateSleep}
			rep := &fixtureReporter{}
			data, err := (Runner{Sleep: u.sleep}).Run(ctx, pkg, snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "clipboard": true, "checkpoint": tc.cp}, u, rep)
			if tc.count < 0 {
				if err == nil {
					t.Fatal("accepted invalid scope")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var result struct{ Checkpoint struct{ Delivered []int } }
			if err := json.Unmarshal(data, &result); err != nil {
				t.Fatal(err)
			}
			parts := map[int]int{}
			sealed := map[int]bool{}
			for i, typ := range rep.types {
				if typ != "action.poe2.snapshot-page" {
					continue
				}
				var ev struct {
					Index, Part int
					Field       string
				}
				if err := json.Unmarshal(rep.payloads[i], &ev); err != nil {
					t.Fatal(err)
				}
				if sealed[ev.Index] || ev.Part != parts[ev.Index] || (ev.Part == 0) != (ev.Field == "header") {
					t.Fatal(ev)
				}
				parts[ev.Index]++
				if ev.Field == "commit" {
					sealed[ev.Index] = true
				}
			}
			if len(sealed) != tc.count || len(result.Checkpoint.Delivered) != tc.count {
				t.Fatal(sealed, result)
			}
			for _, n := range result.Checkpoint.Delivered {
				if !sealed[n] || tc.name == "subset" && n > 2 || tc.name == "resume" && n < 3 {
					t.Fatal(n)
				}
			}
		})
	}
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
		"guild":         "NOT_FOUND", "ambiguous": "NOT_UNIQUE", "ignored": "PANEL_MISMATCH", "moved": "LABEL_CHANGED", "lost": "PID_CHANGED", "stale": "STALE_FRAME",
		"provider": "OCR_SOURCE", "cancel": "cancel", "stuck": "TAB_CHANGED", "section": "WRONG_SECTION", "not-opened": "PANEL_MISMATCH", "broken": "broken scan", "invalid": "schema",
		"content-changed": "SECTION_CONTENT_CHANGED", "selection-changed": "SECTION_SELECTION_CHANGED", "missed-tab": "TAB_CHANGED",
		"stale-section": "STALE_FRAME",
		"grid-stale":    "STALE_FRAME", "grid-selection": "TAB_CHANGED", "grid-count": "TAB_CHANGED", "grid-source": "SCAN_SOURCE", "grid-policy": "SCAN_SOURCE", "grid-plan": "SCAN_SOURCE",
	}
	for _, test := range []string{
		"success", "legacy-ml", "grid-conflict", "grid-unresolved", "grid-stack", "controller", "transition-delay", "settling-label", "forward", "open", "open-stash", "blocked-close", "missing-gem", "unsupported", "counter", "fixed-slot", "fixed-unknown", "fixed-invalid", "fixed-no-update",
		"invalid", "guild", "ambiguous", "ignored", "moved", "lost", "stale", "provider", "cancel", "stuck",
		"section", "not-opened", "broken", "content-changed", "selection-changed", "missed-tab", "stale-section",
		"late-open", "late-tab", "late-pid", "late-selection", "late-count", "late-stale", "late-child", "changed-known",
		"grid-stale", "grid-selection", "grid-count", "grid-source", "grid-policy", "grid-plan",
	} {
		t.Run(test, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			u := &snapshotUI{fault: test, panel: "HUD", section: 2, cancel: cancel, key: key, click: normal, sectionClick: section, move: move}
			if test == "open" {
				u.panel = "CHARACTER"
			}
			if test == "controller" || test == "transition-delay" {
				u.mode = "CONTROLLER"
			}
			if test == "open-stash" || test == "blocked-close" {
				u.panel, u.tab = "STASH", 3
			}
			rep := &fixtureReporter{}
			in := snapshotObject{"modifier": "CTRL", "expectedProcessId": 7, "clipboard": true}
			if test == "legacy-ml" {
				in["extentPolicy"] = "ML_GRID"
			}
			if test == "invalid" {
				in["x"] = 123
			}
			delays := map[time.Duration]int{}
			u.sleep = func(ctx context.Context, d time.Duration) error {
				delays[d]++
				return immediateSleep(ctx, d)
			}
			data, err := (Runner{Sleep: u.sleep}).Run(ctx, pkg, in, u, rep)
			if test == "guild" || test == "settling-label" {
				if u.detections != 3 || delays[300*time.Millisecond] != 2 {
					t.Fatalf("detections=%d waits=%v", u.detections, delays)
				}
			}
			if (test == "ambiguous" || test == "moved" || test == "provider") && u.detections != 1 {
				t.Fatalf("repeated detection after a terminal failure: %d", u.detections)
			}
			if test == "success" && (delays[260*time.Millisecond] != u.tabKeys || delays[100*time.Millisecond] != u.jumps+4 ||
				delays[90*time.Millisecond] != 1 || delays[150*time.Millisecond] != 1 || delays[190*time.Millisecond] != 0 ||
				delays[4*time.Second] != 1) {
				t.Fatalf("navigation waits or character hold changed: %v", delays)
			}
			settles := 0
			for _, payload := range append(rep.payloads, u.navigation.payloads...) {
				if strings.Contains(string(payload), `"SETTLE"`) {
					settles++
				}
			}
			wantSettle := 0
			if test == "unsupported" {
				wantSettle = 4
			} else if strings.HasPrefix(test, "late-") {
				wantSettle = 1
			}
			if test == "stuck" || test == "section" || test == "missed-tab" {
				wantSettle = 2
			}
			if settles != wantSettle {
				t.Fatalf("settles=%d, want %d", settles, wantSettle)
			}
			if test == "late-tab" && (u.tabKeys != 4 || u.currencyReads != 4 || delays[260*time.Millisecond] != u.tabKeys || delays[160*time.Millisecond] != 1) {
				t.Fatalf("expected one observation without extra navigation, keys=%d reads=%d", u.tabKeys, u.currencyReads)
			}
			if want := failures[test]; want != "" {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("want %s, got %v", want, err)
				}
				switch test {
				case "broken", "section", "stuck", "not-opened":
				case "grid-stale", "grid-selection", "grid-count", "grid-source", "grid-policy", "grid-plan":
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
				case "content-changed", "selection-changed", "stale-section":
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
			if calls := strings.Join(u.children, " "); !strings.HasPrefix(calls, "poe2/open-character poe2/ensure-keyboard-ui") || strings.Count(calls, "poe2/open-stash") != 1 || !strings.Contains(calls, "poe2/close-panel") || !strings.Contains(calls, "poe2/select-stash-tab") {
				t.Fatal("missing shared UI Actions", u.children)
			}
			if (test == "controller" || test == "transition-delay") && (strings.Count(strings.Join(u.commands, " "), "C") != 2 || delays[750*time.Millisecond] != 1) {
				t.Fatal("controller switch did not reuse the character sheet", u.commands, delays)
			}
			var result struct {
				CharacterImage snapshotObject
				Stash          struct {
					Result string
					Tabs   []struct {
						Index          int
						Sections       []snapshotObject
						Layout, Result string
						Items          []snapshotObject
						Unresolved     []snapshotObject
					}
				}
			}
			if err = json.Unmarshal(data, &result); err != nil {
				t.Fatal(err)
			}
			want := "COMPLETE"
			if test == "counter" {
				tab := result.Stash.Tabs[1]
				if fmt.Sprint(tab.Sections[1]["counts"]) != "[1 0 0 0 0 0 0 0 0]" || len(tab.Items) != 0 || len(tab.Unresolved) != 1 {
					t.Fatal("counter promoted or dropped", tab)
				}
			}
			if test == "grid-stack" {
				want = "PARTIAL"
				tab := result.Stash.Tabs[0]
				if len(tab.Items) != 0 || len(tab.Unresolved) != 1 || tab.Unresolved[0]["reason"] != "INVALID_STACK" {
					t.Fatal(tab)
				}
				checkSnapshotDetails(t, tab.Unresolved[0]["evidence"].(snapshotObject))
			}
			if test == "grid-unresolved" {
				want = "PARTIAL"
				tab := result.Stash.Tabs[0]
				if len(tab.Items) != 0 || len(tab.Unresolved) != 1 || tab.Unresolved[0]["reason"] != "UNVERIFIED_EXTENT" {
					t.Fatal(tab)
				}
				checkSnapshotDetails(t, tab.Unresolved[0]["evidence"].(snapshotObject))
			}
			if test == "grid-conflict" {
				want = "PARTIAL"
				tab := result.Stash.Tabs[0]
				if tab.Result != "PARTIAL" || len(tab.Items) != 0 || len(tab.Unresolved) != 1 || len(result.Stash.Tabs[3].Items) != 1 {
					t.Fatal("lost other tabs or promoted conflicting evidence", tab)
				}
				gap := tab.Unresolved[0]
				if gap["state"] != "UNKNOWN" || gap["reason"] != "CLASS_EXTENT_MISMATCH" || gap["width"] != nil || gap["extentConflict"] == nil {
					t.Fatal(gap)
				}
				checkSnapshotDetails(t, gap["evidence"].(snapshotObject))
			}
			if test == "missing-gem" || test == "unsupported" || test == "counter" || test == "fixed-no-update" || test == "fixed-invalid" {
				want = "PARTIAL"
			}
			for _, page := range result.Stash.Tabs {
				for _, item := range page.Items {
					checkSnapshotDetails(t, item)
				}
			}
			for _, payload := range rep.payloads {
				if strings.Contains(string(payload), "Strength") {
					t.Fatal("copy leaked to event")
				}
			}
			if result.Stash.Result != want || len(result.Stash.Tabs) != 4 || u.scans != 2 || u.clicks != 1 || u.section != 2 || u.tab != 3 {
				t.Fatalf("wrong coverage %+v", result.Stash)
			}
			if strings.HasPrefix(test, "fixed-") {
				if delays[90*time.Millisecond] != 1 || delays[140*time.Millisecond] != 1 || delays[180*time.Millisecond] != 4 || u.measurements != 6 || u.fixedCopies != 1 {
					t.Fatalf("fixed slot copy or verification changed: %v", delays)
				}
				page := result.Stash.Tabs[1]
				if test == "fixed-invalid" {
					if len(page.Items) != 0 || len(page.Unresolved) != 1 || page.Unresolved[0]["reason"] != "INVALID_STACK" {
						t.Fatal(page)
					}
					checkSnapshotDetails(t, page.Unresolved[0]["evidence"].(snapshotObject))
				} else if test == "fixed-no-update" {
					if page.Result != "PARTIAL" || len(page.Items) != 0 || len(page.Unresolved) != 1 || page.Unresolved[0]["reason"] != "NO_UPDATE" {
						t.Fatalf("missing fixed slot header not reported: %+v", page)
					}
				} else if len(page.Items) != 1 || fmt.Sprint(page.Items[0]["stackSize"]) != "3" || page.Items[0]["stackLimit"] != 1000. {
					t.Fatalf("wrong fixed slot contents: %+v", page)
				}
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

// Trial pages share coordinates but not contents. Selection, badge counts
// and fresh clipboard replies are independent observations.
type trialUI struct {
	*snapshotUI
	copyPkg                      *inputaction.Package
	group, views, clicks, copies int
	pages                        [2]int
}

func (u *trialUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if u.tab != 2 || u.section != 3 {
		return u.snapshotUI.Call(ctx, id, in)
	}
	page := u.pages[u.group-1]
	switch id {
	case "poe2/stash-section-click":
		if in["y"] == int64(163) {
			break
		}
		if err := u.sectionClick.ValidateInput(in); err != nil {
			return nil, err
		}
		u.clicks++
		if u.fault == "cancel-page" {
			u.cancel()
			return nil, ctx.Err()
		}
		if u.fault != "missed-page" {
			x := int(in["x"].(int64))
			switch in["y"] {
			case int64(239):
				u.group = map[int]int{302: 1, 364: 2}[x]
			case int64(302):
				u.pages[u.group-1] = 1 + (x-185)/60
			default:
				return nil, errors.New("unexpected trial click")
			}
		}
		return json.Marshal(snapshotObject{})
	case "poe2/stash-special":
		u.views++
		counts := []any{1, 0}
		var cells []snapshotObject
		if u.group == 1 && page == 1 || u.group == 2 && page == 2 {
			cells = append(cells, snapshotObject{"row": 8, "column": 12, "x": 803, "y": 915, "state": "OCCUPIED"})
		}
		switch u.fault {
		case "groups":
			counts[1] = 1
		case "unreadable":
			counts[0] = nil
		case "short":
			counts[0] = 2
		case "extra":
			counts[0] = 0
		case "changed-total":
			if u.views == 2 {
				counts[0] = 2
			}
		case "changed-items":
			if u.views == 2 {
				cells = nil
			}
		case "uncertain":
			if len(cells) > 0 {
				cells[0]["state"] = "UNKNOWN"
			}
		}
		if cells == nil {
			cells = []snapshotObject{}
		}
		stamp := u.stamp()
		if u.fault == "stale-view" && u.views == 2 {
			stamp = "1970-01-01T00:00:01Z"
		}
		return json.Marshal(snapshotObject{"processId": 7, "capturedAt": stamp, "measurement": "TRIAL_GRID", "checked": 96,
			"trialCounts": counts, "trialGroup": u.group, "trialPage": page, "candidates": cells})
	case "poe2/snapshot-copy":
		if err := u.copyPkg.ValidateInput(in); err != nil {
			return nil, err
		}
		if in["x"] != int64(803) || in["y"] != int64(915) || in["modifier"] != "CTRL" || page != u.group {
			return nil, errors.New("copy outside measured page")
		}
		u.copies++
		if u.fault == "no-update" {
			return json.Marshal(snapshotObject{"status": "NO_UPDATE"})
		}
		return json.Marshal(snapshotDetail("Trial", "Normal", "Distinct", "Item Level: 23"))
	}
	return u.snapshotUI.Call(ctx, id, in)
}

func TestPoE2TrialPages(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(root, "snapshot"))
	if err != nil {
		t.Fatal(err)
	}
	key := func(name string) *inputaction.Package {
		p, err := inputaction.Load(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	point := func(name string) *pointeraction.Package {
		p, err := pointeraction.Load(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	base := snapshotUI{panel: "HUD", section: 2, key: key("snapshot-key"), click: point("snapshot-click"), sectionClick: point("stash-section-click"), move: point("stash-move")}
	copyPkg := key("snapshot-copy")
	for _, p := range [][2]int{{302, 238}, {364, 240}, {185, 303}, {545, 302}, {284, 221}, {68, 346}} {
		if base.sectionClick.ValidateInput(snapshotObject{"expectedProcessId": 7, "x": p[0], "y": p[1]}) == nil {
			t.Fatal("unsafe trial click", p)
		}
	}
	for _, tc := range []struct {
		fault                       string
		group, page, clicks, copies int
		want                        string
	}{
		{"current", 1, 1, 0, 1, "COMPLETE"}, {"other-page", 1, 6, 2, 1, "COMPLETE"}, {"other-group", 2, 1, 2, 1, "COMPLETE"},
		{"groups", 1, 1, 4, 2, "COMPLETE"}, {"no-update", 1, 1, 0, 1, "PARTIAL"}, {"unreadable", 1, 1, 0, 0, "PARTIAL"},
		{"short", 1, 1, 6, 1, "PARTIAL"}, {"extra", 1, 1, 0, 0, "PARTIAL"}, {"uncertain", 1, 1, 6, 0, "PARTIAL"},
		{"missed-page", 1, 6, 1, 0, "TRIAL_SELECTION"}, {"cancel-page", 1, 6, 1, 0, "cancel"},
		{"changed-total", 1, 1, 0, 1, "TRIAL_COUNTS_CHANGED"}, {"changed-items", 1, 1, 0, 1, "CONTENT_CHANGED"},
		{"stale-view", 1, 1, 0, 1, "STALE_FRAME"},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := base
			s.cancel, s.fault = cancel, tc.fault
			start := [2]int{tc.page, 1}
			u := &trialUI{snapshotUI: &s, copyPkg: copyPkg, group: tc.group, pages: start}
			raw, err := (Runner{Sleep: immediateSleep}).Run(ctx, pkg, snapshotObject{"modifier": "CTRL", "expectedProcessId": 7, "clipboard": true}, u, &fixtureReporter{})
			if u.clicks != tc.clicks || u.copies != tc.copies {
				t.Fatalf("clicks=%d copies=%d err=%v", u.clicks, u.copies, err)
			}
			if tc.want != "COMPLETE" && tc.want != "PARTIAL" {
				if err == nil || !strings.Contains(err.Error(), tc.want) || u.tab != 2 {
					t.Fatal(tc.want, err, u.tab)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var out struct {
				Stash struct {
					Result string
					Tabs   []struct {
						Result                      string
						Items, Unresolved, Sections []snapshotObject
					}
				}
			}
			if err = json.Unmarshal(raw, &out); err != nil {
				t.Fatal(err)
			}
			tab := out.Stash.Tabs[1]
			section := tab.Sections[2]
			if u.pages != start || u.group != tc.group || u.tab != 3 || out.Stash.Result != tc.want || tab.Result != tc.want || (len(tab.Unresolved) == 0) != (tc.want == "COMPLETE") {
				t.Fatal("bad coverage or restoration", tab, u.pages, u.group)
			}
			if tc.want == "COMPLETE" && len(tab.Items) != tc.copies || tc.fault == "no-update" && (len(tab.Items) != 0 || tab.Unresolved[0]["reason"] != "NO_UPDATE") {
				t.Fatal("unverified items", tab)
			}
			for i, item := range tab.Items {
				checkSnapshotDetails(t, item)
				if item["trialGroup"] != float64(i+1) || item["trialPage"] != float64(i+1) || item["row"] != 8. || item["column"] != 12. || item["section"] != 3. {
					t.Fatal("lost physical address", item)
				}
			}
			if tc.fault == "groups" && (section["checked"] != 288. || fmt.Sprint(section["trialPages"]) != "[[1] [1 2]]") {
				t.Fatal(section)
			}
		})
	}
}

type itemScan struct {
	*stashCaller
	scenario  string
	footprint int
	x, y      string
}

func (c *itemScan) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if id == "poe2/stash-move" {
		c.x, c.y = fmt.Sprint(in["x"]), fmt.Sprint(in["y"])
	}
	if id == "poe2/stash-footprint" {
		c.footprint++
		if in["checkOrigin"] == true {
			wantCol, wantX := "3", "268"
			if c.scenario == "class-interior-cap" {
				wantCol, wantX = "1", "128"
			}
			if !strings.HasPrefix(c.scenario, "class-interior-") || fmt.Sprint(in["row"]) != "1" || fmt.Sprint(in["column"]) != wantCol ||
				in["scanRows"] != nil || c.x != wantX || c.y != "273" {
				return nil, errors.New("must measure original rectangle from the interior position")
			}
			w, h := 2, 2
			stamp := fmt.Sprintf("2026-01-01T00:00:03.%03dZ", c.footprint)
			switch c.scenario {
			case "class-interior-changed":
				w = 1
			case "class-interior-dark":
				w, h = 0, 0
			case "class-interior-stale":
				stamp = "2026-01-01T00:00:03.002Z"
			}
			return json.Marshal(snapshotObject{"width": w, "height": h, "processId": 7, "capturedAt": stamp})
		}
		if c.scenario == "class-quad" {
			if c.copies != c.footprint-1 || fmt.Sprint(in["scanRows"]) != "2" {
				return nil, errors.New("quad neighbour was copied before measuring its own highlight")
			}
			return json.Marshal(snapshotObject{"width": 1, "height": 1, "processId": 7,
				"capturedAt": fmt.Sprintf("2026-01-01T00:00:05.%03dZ", c.footprint)})
		}
		wantRows := map[string]string{"1": "3", "2": "2"}[fmt.Sprint(in["row"])]
		if fmt.Sprint(in["scanRows"]) != wantRows {
			return nil, errors.New("must retain UNKNOWN and include the first EMPTY guard")
		}
		width, height, pid := 2, 2, 7
		if c.scenario == "bad-pid" {
			pid = 99
		}
		if c.scenario == "obscured" || c.scenario == "class-obscured" || (c.scenario == "late" || c.scenario == "stale-hover" || c.scenario == "class-late") && c.footprint == 1 {
			width, height = 0, 0
		}
		if c.scenario == "invalid-shape" {
			height = 3
		}
		stamp := fmt.Sprintf("2026-01-01T00:00:03.%03dZ", c.footprint)
		switch c.scenario {
		case "stale-hover", "reused-hover":
			stamp = "2026-01-01T00:00:03Z"
		case "stale-initial":
			stamp = "2026-01-01T00:00:02Z"
		case "stale-final":
			stamp = fmt.Sprintf("2026-01-01T00:00:04.%03dZ", c.footprint)
		}
		return json.Marshal(snapshotObject{"width": width, "height": height, "processId": pid, "capturedAt": stamp})
	}
	detail := id == "poe2/snapshot-copy"
	if detail {
		id = "poe2/stash-copy"
	} // reuse the pointer, ownership and invocation counters
	raw, err := c.stashCaller.Call(ctx, id, in)
	if id == "poe2/stash-move" && c.scenario == "class-drift" && c.moves == 2 {
		return nil, errors.New("move-screen cursor or button readback mismatch")
	}
	if id == "poe2/stash-copy" && err == nil && strings.HasPrefix(c.scenario, "class-") {
		if fmt.Sprint(in["x"]) != c.x || fmt.Sprint(in["y"]) != c.y || in["modifier"] != "CTRL" {
			return nil, errors.New("different cursor or binding")
		}
		if strings.HasPrefix(c.scenario, "class-interior-") {
			if c.scenario == "class-interior-cap" {
				if c.copies != 2 {
					return json.RawMessage(`{"status":"NO_UPDATE"}`), nil
				}
			} else if c.copies == 2 || c.copies == 3 && c.scenario == "class-interior-missing" {
				return json.RawMessage(`{"status":"NO_UPDATE"}`), nil
			} else if c.copies == 3 && c.scenario == "class-interior-error" {
				return nil, errors.New("foreign clipboard")
			}
		}
		kind := "頭部"
		switch c.scenario {
		case "class-quad":
			kind = "戒指"
		case "class-conflict":
			kind = "胸甲"
		case "class-unknown-kind":
			kind = "法杖"
		case "class-different":
			if c.copies == 2 {
				kind = "手套"
			}
		case "class-missing":
			if c.copies == 2 {
				return json.RawMessage(`{"status":"NO_UPDATE"}`), nil
			}
		}
		if detail {
			return json.Marshal(snapshotDetail(kind, "普通", "Sample", "Stack Size: 4 / 40"))
		}
		return json.Marshal(snapshotObject{"status": "FRESH", "fields": []string{kind, "普通", "Sample", "-"}})
	}
	if err != nil || id != "poe2/stash-grid" {
		return raw, err
	}
	var response snapshotObject
	if err = json.Unmarshal(raw, &response); err != nil {
		return nil, err
	}
	for i, slot := range response["cells"].([]any) {
		s := slot.(snapshotObject)
		if c.scenario == "class-quad" {
			s["state"] = "EMPTY"
			if in["layout"] == "QUAD_TOP" && (i == 0 || i == 1 || i == 3) {
				s["state"], s["x"], s["y"] = "OCCUPIED", 40+35*i, 186
			}
			continue
		}
		s["row"], s["column"], s["state"] = i/12+1, i%12+1, "EMPTY"
		if c.scenario == "class-changed" && c.sweeps == 2 && i == 90 {
			s["state"] = "OCCUPIED"
		}
		if i/12 < 2 && i%12 < 4 && c.scenario != "empty" && c.scenario != "class-empty" && c.scenario != "class-empty-stale" {
			s["state"] = "OCCUPIED"
			if i == 12 && c.scenario != "class-interior-cap" || i == 15 && (c.scenario == "class-uncertain" || c.scenario == "class-interior-unknown") {
				s["state"] = "UNKNOWN"
			}
			if i == 15 && c.scenario == "class-gap" {
				s["state"] = "EMPTY"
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
	for _, scenario := range []string{
		"identical", "late", "stale-hover", "reused-hover", "stale-initial", "stale-final", "empty",
		"cancel", "budget", "invalid-shape", "bad-pid", "obscured", "no-update", "invalid-input",
		"wrong-selection", "wrong-count", "wrong-layout",
		"class-repeated", "class-uncertain", "class-unknown-kind", "class-different", "class-missing",
		"class-obscured", "class-late", "class-drift", "class-budget", "class-quad",
		"class-conflict", "class-gap", "class-no-tab", "class-empty", "class-empty-stale", "class-changed",
		"class-interior-ok", "class-interior-dark", "class-interior-changed", "class-interior-stale", "class-interior-error",
		"class-interior-budget", "class-interior-missing", "class-interior-unknown", "class-interior-cap", "class-interior-invalid",
	} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c := &itemScan{stashCaller: &stashCaller{fault: scenario, move: move, copyPkg: cp}, scenario: scenario}
			if scenario == "cancel" {
				c.cancel = cancel
			}
			if scenario == "class-empty-stale" {
				c.fault = "stale"
			}
			in := snapshotObject{"layout": "NORMAL", "mode": "ITEMS", "maxProbes": 8, "modifier": "CTRL", "expectedProcessId": 7}
			if strings.HasPrefix(scenario, "class-") {
				in["extentPolicy"] = "CLASS_GRID"
				if scenario != "class-no-tab" {
					in["expectedTab"] = snapshotObject{"index": 1, "count": 4}
				}
			}
			if scenario == "class-quad" || scenario == "class-interior-ok" || scenario == "class-repeated" {
				in["itemDetails"] = true
			}
			switch scenario {
			case "class-quad":
				in["layout"] = "QUAD"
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
			if strings.HasPrefix(scenario, "class-interior-") {
				in["maxInteriorProbes"] = 1
				if scenario == "class-interior-budget" {
					in["maxProbes"] = 2
				}
				if scenario == "class-interior-invalid" {
					in["maxInteriorProbes"] = 5
				}
			}
			if scenario == "budget" || scenario == "class-budget" {
				in["maxProbes"] = 1
			}
			if scenario == "invalid-input" {
				in["layout"] = "CURRENCY"
			}
			var sleeps []time.Duration
			rep := &fixtureReporter{}
			out, err := (Runner{Sleep: func(ctx context.Context, d time.Duration) error {
				sleeps = append(sleeps, d)
				return ctx.Err()
			}}).Run(ctx, pkg, in, c, rep)
			if scenario == "identical" && fmt.Sprint(sleeps) != "[180ms]" || scenario == "late" && fmt.Sprint(sleeps) != "[120ms 180ms]" {
				t.Fatal("unexpected hover delays", sleeps)
			}
			if c.moves > 0 && !c.parked {
				t.Fatal("failed to park")
			}
			if fail := map[string]string{"invalid-input": "schema", "budget": "budget", "bad-pid": "PID", "invalid-shape": "conflicts", "cancel": "cancel", "stale-hover": "Stale",
				"class-conflict": "class extent mismatch", "class-gap": "conflicts", "class-no-tab": "schema",
				"class-interior-changed": "interior footprint changed", "class-interior-stale": "Stale stash hover", "class-interior-error": "foreign clipboard", "class-interior-invalid": "schema",
				"class-drift": "readback mismatch", "class-budget": "budget",
				"class-empty-stale": "Stale stash sweep", "class-changed": "occupancy changed",
				"stale-initial": "Stale stash hover", "reused-hover": "Stale stash hover", "stale-final": "Stale stash verification",
				"wrong-selection": "Unexpected stash selection", "wrong-count": "Unexpected stash selection", "wrong-layout": "schema"}[scenario]; fail != "" {
				if err == nil || !strings.Contains(err.Error(), fail) {
					t.Fatalf("want %s, got %v", fail, err)
				}
				if strings.HasPrefix(scenario, "class-interior-") {
					want := map[string]int{"class-interior-changed": 2, "class-interior-stale": 2, "class-interior-error": 3, "class-interior-invalid": 0}[scenario]
					if c.copies != want {
						t.Fatal("unexpected copy after interior failure", c.copies)
					}
				}
				if scenario == "budget" && c.copies != 1 || scenario == "invalid-input" && c.sweeps != 0 {
					t.Fatal("guard failed")
				}
				if strings.HasPrefix(scenario, "wrong-") && (c.sweeps != 0 || c.moves != 0 || c.copies != 0) {
					t.Fatal("started scanning before verifying page")
				}
				if scenario == "stale-initial" && c.copies != 0 || scenario == "reused-hover" && c.copies != 1 {
					t.Fatal("copied from stale highlight")
				}
				if scenario == "class-drift" && (c.moves != 3 || c.copies != 1 || !c.parked) || scenario == "class-budget" && (c.copies != 1 || c.moves != 2) {
					t.Fatal("replayed input or skipped compensation")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var result struct {
				Result       string
				ExtentPolicy string
				Copied       int
				VerifiedGrid struct {
					Selected, TabCount int
					CapturedAt         string
				}
				Cells []struct {
					Row, Column, Width, Height int
					Name, Copy                 string
					ClassWitness               int
					InteriorProbe              *struct {
						Index                                    int
						OriginCopy, Status, OriginAt, CapturedAt string
					}
				}
			}
			if err = json.Unmarshal(out, &result); err != nil {
				t.Fatal(err)
			}
			if in["itemDetails"] == true {
				var report struct{ Cells []snapshotObject }
				if err := json.Unmarshal(out, &report); err != nil {
					t.Fatal(err)
				}
				checked := 0
				for _, cell := range report.Cells {
					if cell["copy"] == "FRESH" {
						checkSnapshotDetails(t, cell)
						if cell["stackSize"] != 4. || cell["stackLimit"] != 40. {
							t.Fatal("stack lost", cell)
						}
						checked++
					}
				}
				if checked == 0 {
					t.Fatal("no fresh detailed cells")
				}
			}
			wantTime := "2026-01-01T00:00:06Z"
			if scenario == "class-quad" {
				wantTime = "2026-01-01T00:00:10Z"
			}
			if g := result.VerifiedGrid; g.Selected != 1 || g.TabCount != 4 || g.CapturedAt != wantTime {
				t.Fatal("missing final grid evidence", g)
			}
			switch scenario {
			case "class-interior-ok", "class-interior-dark", "class-interior-missing", "class-interior-budget", "class-interior-unknown", "class-interior-cap":
				want, additional, copies := "PARTIAL", 1, 3
				origin, position, status := 2, 16, "FRESH"
				switch scenario {
				case "class-interior-ok":
					want = "COMPLETE"
				case "class-interior-budget", "class-interior-unknown":
					additional, copies = 0, 2
				case "class-interior-dark":
					status, copies = "UNRESOLVED", 2
				case "class-interior-missing":
					status = "NO_UPDATE"
				case "class-interior-cap":
					origin, position = 0, 14
				}
				if result.Result != want || c.moves != 3+additional || c.copies != copies || c.sweeps != 2 {
					t.Fatalf("wrong interior handling %s moves=%d copies=%d sweeps=%d", result.Result, c.moves, c.copies, c.sweeps)
				}
				nh, nc := 0, 0
				for _, e := range rep.payloads {
					if strings.Contains(string(e), "INTERIOR_HOVER") {
						nh++
					}
					if strings.Contains(string(e), "INTERIOR_COPY") {
						nc++
					}
				}
				p := result.Cells[origin].InteriorProbe
				if nh != additional || nc != copies-2 || additional == 0 && p != nil || additional == 1 &&
					(p == nil || p.Index != position || p.OriginCopy != "NO_UPDATE" || p.Status != status || p.CapturedAt <= p.OriginAt) {
					t.Fatal("missing or inconsistent evidence", p, nh, nc)
				}
			case "class-quad":
				if result.Result != "COMPLETE" || c.sweeps != 4 || c.footprint != 2 || c.copies != 3 ||
					result.Cells[1].ClassWitness != 0 || result.Cells[3].ClassWitness != 2 || fmt.Sprint(sleeps) != "[60ms 180ms]" {
					t.Fatal("quad adjacent and spaced items did not follow their declared verification order", sleeps)
				}
			case "class-repeated", "class-uncertain", "class-unknown-kind", "class-different", "class-missing":
				wantWitness, wantResult := 0, "COMPLETE"
				if scenario == "class-repeated" {
					wantWitness = 1
				}
				if scenario == "class-missing" {
					wantResult = "PARTIAL"
				}
				if result.ExtentPolicy != "CLASS_GRID" || result.Result != wantResult || c.copies != 2 || c.sweeps != 2 || c.footprint != 2-wantWitness ||
					result.Cells[0].ClassWitness != 0 || result.Cells[2].ClassWitness != wantWitness || result.Cells[2].Width != 2 || result.Cells[2].Height != 2 {
					t.Fatalf("invalid class evidence %+v, measurements %d, copies %d", result.Cells[2], c.footprint, c.copies)
				}
				wantDelays := "[60ms 180ms]"
				if scenario == "class-unknown-kind" {
					wantDelays = "[180ms]"
				}
				if fmt.Sprint(sleeps) != wantDelays {
					t.Fatal("unexpected class delays", sleeps)
				}
			case "late":
				if result.Result != "COMPLETE" || c.footprint != 3 || c.copies != 2 || c.moves != 3 {
					t.Fatal("settling a late highlight must not repeat input")
				}
			case "class-late":
				if result.Result != "COMPLETE" || c.footprint != 2 || c.copies != 2 || c.moves != 3 || result.Cells[2].ClassWitness != 1 {
					t.Fatal("settling a witness must not repeat the copy")
				}
			case "class-obscured":
				if result.Result != "PARTIAL" || c.footprint != 16 || c.copies != 0 || result.Copied != 0 || result.Cells[0].Name != "" {
					t.Fatal("unverified copy was used as class evidence")
				}
			case "identical":
				if result.Result != "COMPLETE" || result.Copied != 2 || c.footprint != 2 || c.sweeps != 2 || result.Cells[0].Name != result.Cells[2].Name || result.Cells[0].Width != 2 || result.Cells[2].Height != 2 {
					t.Fatal("two identical adjacent items must remain distinct")
				}
			case "empty", "class-empty":
				if fmt.Sprint(sleeps) != "[100ms]" {
					t.Fatal("unexpected empty-page delay", sleeps)
				}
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

func TestPoE2IndependentUI(t *testing.T) {
	dir, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	key, err := inputaction.Load(filepath.Join(dir, "snapshot-key"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, id, panel, mode, rail string
		args                        snapshotObject
		keys, result, failure       string
	}{
		{"controller-bag", "observe-ui", "UNKNOWN", "UNKNOWN", "CONTROLLER", nil, "", "INVENTORY", ""},
		{"conflict", "observe-ui", "HUD", "KEYBOARD", "CONTROLLER", nil, "", "UNKNOWN", ""},
		{"close-controller", "close-panel", "HUD", "CONTROLLER", "CONTROLLER", snapshotObject{"panel": "INVENTORY"}, "ESCAPE", "HUD", ""},
		{"wrong-panel", "close-panel", "HUD", "KEYBOARD", "", snapshotObject{"panel": "INVENTORY"}, "", "", "MISMATCH"},
		{"ambiguous", "close-panel", "HUD", "KEYBOARD", "AMBIGUOUS", snapshotObject{"panel": "INVENTORY"}, "", "", "MISMATCH"},
		{"open", "open-inventory", "HUD", "KEYBOARD", "", nil, "I", "INVENTORY", ""},
		{"ignored", "open-inventory", "HUD", "KEYBOARD", "", nil, "I", "", "NOT_VERIFIED"},
		{"already", "open-inventory", "HUD", "KEYBOARD", "KEYBOARD", nil, "", "INVENTORY", ""},
		{"blocked", "open-character", "HUD", "KEYBOARD", "KEYBOARD", nil, "", "", "MISMATCH"},
		{"tab", "select-stash-tab", "STASH", "KEYBOARD", "", snapshotObject{"tabCount": 4, "expectedTab": 1, "tabIndex": 2}, "RIGHT", "STASH", ""},
		{"same", "select-stash-tab", "STASH", "KEYBOARD", "", snapshotObject{"tabCount": 4, "expectedTab": 1, "tabIndex": 1}, "", "STASH", ""},
		{"wrong-tab", "select-stash-tab", "STASH", "KEYBOARD", "", snapshotObject{"tabCount": 4, "expectedTab": 2, "tabIndex": 3}, "", "", "TAB_CHANGED"},
		{"wrong-count", "select-stash-tab", "STASH", "KEYBOARD", "", snapshotObject{"tabCount": 3, "expectedTab": 1, "tabIndex": 2}, "", "", "TAB_CHANGED"},
		{"bad-section", "select-stash-section", "STASH", "KEYBOARD", "", snapshotObject{"tabCount": 4, "expectedTab": 1, "section": 4, "layout": "FRAGMENTS"}, "", "", "SECTION_RANGE"},
		{"bad-layout", "select-stash-section", "STASH", "KEYBOARD", "", snapshotObject{"tabCount": 4, "expectedTab": 1, "section": 1, "layout": "FRAGMENTS"}, "", "", "MISSING_SECTION"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &snapshotUI{fault: tc.name, panel: tc.panel, mode: tc.mode, rail: tc.rail, key: key, tab: 1, section: 1}
			in := snapshotObject{"expectedProcessId": 7}
			for k, v := range tc.args {
				in[k] = v
			}
			out, err := u.Call(context.Background(), "poe2/"+tc.id, in)
			if strings.Join(u.commands, " ") != tc.keys || u.scans != 0 {
				t.Fatal(u.commands, u.scans)
			}
			if tc.failure != "" {
				if err == nil || !strings.Contains(err.Error(), tc.failure) {
					t.Fatal(err)
				}
				return
			}
			var got snapshotObject
			if err != nil || json.Unmarshal(out, &got) != nil || got["panel"] != tc.result {
				t.Fatal(err, string(out))
			}
		})
	}
}

func TestPoE2SnapshotCopyContract(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	loadKey := func(name string) *inputaction.Package {
		p, err := inputaction.Load(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	cp := loadKey("snapshot-copy")
	if cp.ValidateExposure(false) == nil || cp.ValidateExposure(true) != nil || cp.Manifest.Gesture != loadKey("gear-copy").Manifest.Gesture {
		t.Fatal("require internal REVIEW-compatible projection")
	}
	for _, point := range [][2]int{{58, 203}, {40, 186}, {364, 348}, {803, 915}, {72, 322}} {
		in := snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "x": point[0], "y": point[1]}
		if point[0] == 72 {
			in["gemViewport"] = true
		}
		if err := cp.ValidateInput(in); err != nil {
			t.Fatal(point, err)
		}
	}
	if cp.ValidateInput(snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "x": 440, "y": 1136}) == nil {
		t.Fatal("copy on footer")
	}
	fresh := snapshotObject{"status": "FRESH", "fields": []any{"手套", "稀有", "測試"}, "sections": []any{[]any{"基底"}, []any{"需求: 35"}, []any{}, []any{"+12 to Strength"}}, "fingerprint": strings.Repeat("a", 64)}
	if err := cp.ValidateOutput(fresh); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"fingerprint", "sections"} {
		v := fresh[key]
		delete(fresh, key)
		if cp.ValidateOutput(fresh) == nil {
			t.Fatal("accepted missing", key)
		}
		fresh[key] = v
	}
	fresh["sections"] = []any{[]any{}, []any{strings.Repeat("字", 129)}}
	if cp.ValidateOutput(fresh) == nil || cp.ValidateOutput(snapshotObject{"status": "NO_UPDATE", "fingerprint": fresh["fingerprint"]}) == nil {
		t.Fatal("oversized or stale details accepted")
	}
	scan, err := Load(filepath.Join(root, "stash-scan"))
	if err != nil {
		t.Fatal(err)
	}
	if scan.ValidateInput(snapshotObject{"mode": "ITEMS", "layout": "NORMAL", "modifier": "CTRL", "expectedProcessId": 7, "maxProbes": 1, "itemDetails": true}) == nil {
		t.Fatal("accepted unpinned detailed scan")
	}
}

// The second adjacent QUAD hover spans two columns despite a fresh ring
// header. The last ring has an independent measurement after the conflict.
type conflictQuad struct {
	*stashCaller
	measured int
}

func (c *conflictQuad) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	switch id {
	case "poe2/stash-plan":
		var origins []snapshotObject
		for _, i := range []int{1, 2, 3, 5} {
			origins = append(origins, snapshotObject{"index": i, "width": 1, "height": 1, "predictedClass": "戒指", "similarity": 960, "classGap": 100, "sizeGap": 1000})
		}
		return json.Marshal(snapshotObject{"model": "poe2-cross-knn-v3", "sampling": "CROSS", "origins": origins})
	case "poe2/stash-footprint":
		c.measured++
		width := 1
		if in["column"] == int64(2) {
			width = 2
		}
		return json.Marshal(snapshotObject{"width": width, "height": 1, "processId": 7, "capturedAt": fmt.Sprintf("2026-01-01T00:00:05.%03dZ", c.measured)})
	case "poe2/snapshot-copy":
		if _, err := c.stashCaller.Call(ctx, "poe2/stash-copy", in); err != nil {
			return nil, err
		}
		return json.Marshal(snapshotDetail("戒指", "普通", "Sample", "Level: 4"))
	case "poe2/stash-grid":
		data, err := c.stashCaller.Call(ctx, id, in)
		if err != nil {
			return nil, err
		}
		var grid snapshotObject
		if err = json.Unmarshal(data, &grid); err != nil {
			return nil, err
		}
		top := in["layout"] == "QUAD_TOP"
		codes := make([]int, 288)
		for i, v := range grid["cells"].([]any) {
			cell := v.(snapshotObject)
			cell["state"], codes[i] = "EMPTY", -1
			if top && (i < 3 || i == 4) {
				cell["state"], cell["x"], cell["y"], codes[i] = "OCCUPIED", 40+35*i, 186, 1
			}
		}
		if in["profiles"] == true {
			grid["profiles"], grid["profileTimes"] = codes, []string{}
			if top {
				grid["profileTimes"] = []string{"2026-01-01T00:00:02.1Z", "2026-01-01T00:00:02.2Z"}
			}
		}
		return json.Marshal(grid)
	}
	return c.stashCaller.Call(ctx, id, in)
}

func TestPoE2SnapshotQuadConflict(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(root, "stash-scan"))
	if err != nil {
		t.Fatal(err)
	}
	move, err := pointeraction.Load(filepath.Join(root, "stash-move"))
	if err != nil {
		t.Fatal(err)
	}
	cp, err := inputaction.Load(filepath.Join(root, "snapshot-copy"))
	if err != nil {
		t.Fatal(err)
	}
	for _, fault := range []string{"", "new-tab"} {
		c := &conflictQuad{stashCaller: &stashCaller{move: move, copyPkg: cp, fault: fault}}
		in := snapshotObject{"mode": "ITEMS", "layout": "QUAD", "expectedProcessId": 7, "modifier": "CTRL", "maxProbes": 3, "extentPolicy": "ML_GRID", "itemDetails": true, "expectedTab": snapshotObject{"index": 1, "count": 4}}
		raw, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, c, &fixtureReporter{})
		if c.sweeps != 4 || c.copies != 3 || c.measured != 2 || !c.parked || c.moves != 4 {
			t.Fatal("unexpected input or verification", c.sweeps, c.copies, c.measured, c.moves, err)
		}
		if fault == "new-tab" {
			if err == nil || !strings.Contains(err.Error(), "selection changed") {
				t.Fatal(err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		var report struct {
			Result string
			Copied int
			Cells  []snapshotObject
		}
		if err = json.Unmarshal(raw, &report); err != nil {
			t.Fatal(err)
		}
		if report.Result != "PARTIAL" || report.Copied != 3 || report.Cells[2]["copy"] != nil || report.Cells[4]["unresolved"] != nil || report.Cells[4]["mlExtent"] != nil || report.Cells[4]["width"] != 1. {
			t.Fatal("bad coverage", report.Cells[:5])
		}
		for i, source := range []string{"ML_GRID", "MEASURE"} {
			cell := report.Cells[i]
			checkSnapshotDetails(t, cell)
			x, ok := cell["extentConflict"].(snapshotObject)
			if !ok || cell["unresolved"] != true || x["source"] != source || x["measuredColumn"] != 2. || x["measuredWidth"] != 2. || x["expectedWidth"] != 1. {
				t.Fatal("missing contradiction", cell)
			}
		}
	}
}

// The first frame bleeds into the EMPTY guard below a 2x2 item.
type settlingFootprint struct {
	*itemScan
	second string
	reads  int
}

func (c *settlingFootprint) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if id != "poe2/stash-footprint" || in["column"] != int64(1) {
		return c.itemScan.Call(ctx, id, in)
	}
	c.reads++
	if c.moves != 1 || c.copies != 0 || c.reads > 2 {
		return nil, errors.New("replayed input or observation")
	}
	w, h, pid, stamp := 2, 3, 7, "2026-01-01T00:00:03.001Z"
	if c.reads == 1 {
		if in["scanRows"] != int64(3) || in["checkOrigin"] != nil {
			return nil, errors.New("missing empty guard")
		}
	} else {
		if in["scanRows"] != nil || in["checkOrigin"] != true {
			return nil, errors.New("missing full origin guard")
		}
		h, stamp = 2, "2026-01-01T00:00:03.002Z"
		switch c.second {
		case "persistent":
			h = 3
		case "zero":
			w, h = 0, 0
		case "stale":
			stamp = "2026-01-01T00:00:03.001Z"
		case "pid":
			pid = 8
		}
	}
	return json.Marshal(snapshotObject{"width": w, "height": h, "processId": pid, "capturedAt": stamp})
}

func TestPoE2SnapshotFootprintGuard(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(root, "stash-scan"))
	if err != nil {
		t.Fatal(err)
	}
	move, err := pointeraction.Load(filepath.Join(root, "stash-move"))
	if err != nil {
		t.Fatal(err)
	}
	cp, err := inputaction.Load(filepath.Join(root, "snapshot-copy"))
	if err != nil {
		t.Fatal(err)
	}
	for mode, want := range map[string]string{"clear": "", "persistent": "reason=EMPTY cell=R3C1", "zero": "recheck=0x0", "stale": "Stale stash hover", "pid": "PID changed", "strict": "origin=R1C1 size=2x3"} {
		t.Run(mode, func(t *testing.T) {
			c := &settlingFootprint{itemScan: &itemScan{stashCaller: &stashCaller{move: move, copyPkg: cp}, scenario: "class-repeated"}, second: mode}
			in := snapshotObject{"mode": "ITEMS", "layout": "NORMAL", "expectedProcessId": 7, "modifier": "CTRL", "maxProbes": 2, "extentPolicy": "CLASS_GRID", "expectedTab": snapshotObject{"index": 1, "count": 4}}
			if mode != "strict" {
				in["itemDetails"] = true
			}
			rep := &fixtureReporter{}
			raw, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, c, rep)
			events, _ := json.Marshal(rep.payloads)
			if mode == "strict" {
				if c.reads != 1 || strings.Contains(string(events), "SETTLE") {
					t.Fatal("strict scan retried")
				}
			} else if c.reads != 2 || strings.Count(string(events), "SETTLE") != 1 || !strings.Contains(string(events), `"conflictRow":3`) {
				t.Fatal("missing conflict evidence", string(events), err)
			}
			if want != "" {
				if err == nil || !strings.Contains(err.Error(), want) || c.copies != 0 || !c.parked {
					t.Fatal("unsafe conflict", err, c.copies, c.parked)
				}
				return
			}
			if err != nil || c.copies != 2 || c.moves != 3 || c.sweeps != 2 || !c.parked || !strings.Contains(string(raw), `"result":"COMPLETE"`) {
				t.Fatal("coverage", err, c.copies, c.moves, c.sweeps)
			}
		})
	}
}

type endgameUI struct {
	snapshotUI
	group, page, copies int
}

func (u *endgameUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	out := snapshotObject{"processId": 7, "capturedAt": u.stamp()}
	switch id {
	case "poe2/snapshot-panel":
		out["layout"], out["panel"], out["inputMode"] = "WAYSTONES", "STASH", "KEYBOARD"
		out["section"], out["selected"], out["tabCount"] = 1, 3, 4
	case "poe2/stash-special":
		if in["grid"] == true {
			cells := []snapshotObject{}
			if u.group == 2 && u.page == 1 {
				cells = append(cells, snapshotObject{"row": 1, "column": 1, "x": 89, "y": 489, "state": "OCCUPIED"})
			}
			out["group"], out["page"], out["candidates"], out["measurement"] = u.group, u.page, cells, "ENDGAME_GRID"
		} else {
			counts := make([]any, 16)
			for i := range counts {
				counts[i] = 0
			}
			counts[1] = 1
			if u.fault == "changed" && u.clicks > 0 {
				counts[1] = 2
			}
			if u.fault == "budget" {
				counts[1] = 2
			}
			if u.fault == "unknown" {
				counts[1] = nil
			}
			out["counts"] = counts
		}
	case "poe2/stash-section-click":
		if err := u.sectionClick.ValidateInput(in); err != nil {
			return nil, err
		}
		u.clicks++
		if u.fault == "missed" {
			break
		}
		switch in["y"] {
		case int64(181):
			u.group = 1 + (int(in["x"].(int64))-88)/70
		case int64(322):
			u.page = 1 + (int(in["x"].(int64))-185)/60
		default:
			return nil, errors.New("wrong header")
		}
	case "poe2/stash-move":
		if err := u.move.ValidateInput(in); err != nil {
			return nil, err
		}
		u.moves++
	case "poe2/snapshot-copy":
		if err := u.key.ValidateInput(in); err != nil {
			return nil, err
		}
		if u.group != 2 || u.page != 1 {
			return nil, errors.New("wrong page")
		}
		u.copies++
		if u.fault == "empty" {
			return json.Marshal(snapshotObject{"status": "NO_UPDATE"})
		}
		return json.Marshal(snapshotDetail("Waystones", "Magic", "Example", "Waystone Tier: 2"))
	default:
		return nil, errors.New("unexpected action " + id)
	}
	return json.Marshal(out)
}

func TestPoE2Endgame(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(root, "snapshot"))
	if err != nil {
		t.Fatal(err)
	}
	base := snapshotUI{}
	base.sectionClick, err = pointeraction.Load(filepath.Join(root, "stash-section-click"))
	if err != nil {
		t.Fatal(err)
	}
	base.move, err = pointeraction.Load(filepath.Join(root, "stash-move"))
	if err != nil {
		t.Fatal(err)
	}
	base.key, err = inputaction.Load(filepath.Join(root, "snapshot-copy"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		fault, want    string
		clicks, copies int
	}{
		{"overview", "COMPLETE", 0, 0}, {"success", "COMPLETE", 4, 1}, {"unknown", "PARTIAL", 0, 0}, {"budget", "PARTIAL", 0, 0}, {"empty", "PARTIAL", 4, 1}, {"missed", "ENDGAME_SELECTION", 1, 0}, {"changed", "COUNTS_CHANGED", 1, 0}, {"tab", "ENDGAME_ENTRY", 0, 0},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			u := &endgameUI{snapshotUI: base, group: 1, page: 6}
			u.fault = tc.fault
			scope := snapshotObject{"layout": "WAYSTONES", "tab": 3, "tabCount": 4, "groups": []any{2}, "maxProbes": 1}
			if tc.fault == "overview" {
				scope["groups"] = []any{}
			}
			if tc.fault == "tab" {
				scope["tab"] = 1
			}
			raw, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, snapshotObject{"modifier": "CTRL", "expectedProcessId": 7, "endgame": scope}, u, &fixtureReporter{})
			if u.clicks != tc.clicks || u.copies != tc.copies || tc.clicks == 0 && u.moves != 0 {
				t.Fatal(u.clicks, u.copies, u.moves, err)
			}
			if tc.want != "COMPLETE" && tc.want != "PARTIAL" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var data struct {
				Endgame struct {
					Result string
					Items  []snapshotObject
				}
			}
			if err = json.Unmarshal(raw, &data); err != nil || data.Endgame.Result != tc.want || u.group != 1 || u.page != 6 {
				t.Fatal(err, string(raw))
			}
			if tc.fault == "success" {
				item := data.Endgame.Items[0]
				checkSnapshotDetails(t, item)
				if item["group"] != 2. || item["page"] != 1. {
					t.Fatal(item)
				}
			}
		})
	}
}

// A full character stream enters the tier tab from the pinned list.
// The grid can start on page two, and identical copies are separate slots.
type tierSnapshotUI struct {
	*snapshotUI
	copyPkg             *inputaction.Package
	group, page, copies int
}

func (u *tierSnapshotUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if u.tab != 2 || u.panel != "STASH" {
		return u.snapshotUI.Call(ctx, id, in)
	}
	out := snapshotObject{"processId": 7, "capturedAt": u.stamp()}
	switch id {
	case "poe2/snapshot-panel":
		out["panel"], out["inputMode"], out["layout"], out["selected"], out["section"], out["tabCount"] = "STASH", "KEYBOARD", "WAYSTONES", 2, 1, 4
	case "poe2/stash-section-click":
		if in["x"] == int64(756) {
			return u.snapshotUI.Call(ctx, id, in)
		}
		if err := u.sectionClick.ValidateInput(in); err != nil {
			return nil, err
		}
		x := int(in["x"].(int64))
		switch in["y"] {
		case int64(246):
			u.group = 9 + (x-88)/70
		case int64(322):
			u.page = 1 + (x-185)/60
		default:
			return nil, errors.New("unexpected category")
		}
	case "poe2/stash-special":
		counts := []any{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 8, 3, 0, 15, 1, 0}
		if u.fault == "unreadable-tier" {
			counts[10] = nil
		}
		if in["grid"] != true {
			out["counts"] = counts
			break
		}
		cells := []snapshotObject{}
		if u.page == 1 && counts[u.group-1] != nil {
			for i := 0; i < counts[u.group-1].(int); i++ {
				cells = append(cells, snapshotObject{"row": i/12 + 1, "column": i%12 + 1, "state": "OCCUPIED", "x": []int{89, 153, 218, 283, 348, 413, 477, 542, 607, 672, 737, 801}[i%12], "y": 489 + 65*(i/12)})
			}
		}
		out["group"], out["page"], out["candidates"], out["measurement"] = u.group, u.page, cells, "ENDGAME_GRID"
	case "poe2/snapshot-copy":
		if err := u.copyPkg.ValidateInput(in); err != nil {
			return nil, err
		}
		if u.page != 1 {
			return nil, errors.New("copy on empty page")
		}
		u.copies++
		if u.fault == "tier-miss" && u.copies == 1 {
			return json.Marshal(snapshotObject{"status": "NO_UPDATE"})
		}
		return json.Marshal(snapshotDetail("換界石", "普通", fmt.Sprintf("換界石（階級 %d）", u.group), "品質: 10%"))
	default:
		return u.snapshotUI.Call(ctx, id, in)
	}
	return json.Marshal(out)
}

func TestPoE2DailyTiers(t *testing.T) {
	pkg := loadPoE2Stream(t, "snapshot")
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	key := func(n string) *inputaction.Package {
		p, e := inputaction.Load(filepath.Join(root, n))
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	point := func(n string) *pointeraction.Package {
		p, e := pointeraction.Load(filepath.Join(root, n))
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	for _, tc := range []struct {
		name           string
		tiers          []any
		budget, copies int
		status, tab    string
	}{
		{"all", []any{11, 12, 13, 14, 15}, 128, 27, "COMPLETE", "COMPLETE"},
		{"noncontiguous", []any{15, 11}, 9, 9, "COMPLETE", "PARTIAL"},
		{"unreadable-tier", []any{11, 13}, 5, 0, "UNREADABLE", "PARTIAL"},
		{"budget", []any{14, 12}, 3, 3, "BUDGET", "PARTIAL"},
		{"tier-miss", []any{15}, 1, 1, "PARTIAL", "PARTIAL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := &snapshotUI{panel: "HUD", fault: tc.name, key: key("snapshot-key"), click: point("snapshot-click"), sectionClick: point("stash-section-click"), move: point("stash-move")}
			u := &tierSnapshotUI{snapshotUI: base, group: 16, page: 2, copyPkg: key("snapshot-copy")}
			base.nested = u
			raw, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "clipboard": true, "tiers": tc.tiers, "maxProbes": tc.budget}, u, &fixtureReporter{})
			if err != nil {
				t.Fatal(err)
			}
			var report struct {
				Stash struct {
					Tabs []struct {
						Result                        string
						TierGroups, Items, Unresolved []snapshotObject
					}
				}
			}
			if err = json.Unmarshal(raw, &report); err != nil {
				t.Fatal(err)
			}
			tab := report.Stash.Tabs[1]
			if tab.Result != tc.tab || len(tab.TierGroups) != len(tc.tiers) || tab.TierGroups[0]["status"] != tc.status || u.copies != tc.copies || u.group != 16 || u.page != 2 {
				t.Fatal(tab.Result, tab.TierGroups, u.copies, u.group, u.page)
			}
			if tc.name == "all" && (len(tab.Items) != 27 || tab.TierGroups[2]["identified"] != 0. || len(tab.Unresolved) != 0) {
				t.Fatal(tab.TierGroups)
			}
			if tc.name == "tier-miss" && (len(tab.Items) != 0 || tab.Unresolved[0]["reason"] != "NO_UPDATE") {
				t.Fatal(tab.Unresolved)
			}
		})
	}
}

func TestPoE2TierSchema(t *testing.T) {
	pkg := loadPoE2Stream(t, "snapshot")
	for _, args := range []snapshotObject{
		{"tiers": []any{}}, {"tiers": []any{11, 11}}, {"tiers": []any{0}}, {"tiers": []any{17}},
		{"tiers": []any{true}}, {"tiers": []any{1.5}}, {"tiers": []any{"11"}},
		{"tiers": []any{11}, "stashKind": "GUILD"}, {"tiers": []any{11}, "gemTab": 1},
		{"tiers": []any{11}, "maxProbes": 129}, {"maxProbes": 1},
		{"tiers": []any{11}, "endgame": snapshotObject{"tab": 1, "tabCount": 3, "layout": "FRAGMENTS", "groups": []any{1}, "maxProbes": 2}},
	} {
		args["expectedProcessId"], args["modifier"], args["clipboard"] = 7, "CTRL", true
		if pkg.ValidateInput(args) == nil {
			t.Fatalf("accepted invalid scope %v", args)
		}
	}
}
