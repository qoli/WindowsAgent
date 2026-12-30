package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func loadPoE2Stream(t *testing.T, name string) *Package {
	t.Helper()
	path, err := filepath.Abs(filepath.Join("../../Rules/PathOfExileSteam.exe/Actions", name))
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func TestPoE2DelayedTransitions(t *testing.T) {
	for _, name := range []string{"open-inventory", "select-stash-tab", "select-stash-section"} {
		pkg := loadPoE2Stream(t, name)
		for _, tc := range []struct {
			fault string
			reads int
			ok    bool
		}{
			{"delayed", 4, true}, {"stuck", 4, false}, {"unexpected", 2, false}, {"pid", 2, false}, {"stale", 2, false}, {"child", 2, false}, {"cancel", 2, false},
		} {
			t.Run(name+"/"+tc.fault, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				a := snapshotObject{"expectedProcessId": 7}
				if name != "open-inventory" {
					a["expectedTab"], a["tabCount"] = 1, 3
				}
				if name == "select-stash-tab" {
					a["tabIndex"] = 2
				}
				if name == "select-stash-section" {
					a["layout"], a["section"] = "FRAGMENTS", 2
				}
				reads, commands := 0, 0
				caller := CallerFunc(func(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
					switch id {
					case "poe2/snapshot-key", "poe2/stash-section-click":
						commands++
						return json.Marshal(snapshotObject{})
					case "poe2/stash-move":
						return json.Marshal(snapshotObject{})
					case "poe2/snapshot-panel", "poe2/observe-ui":
					default:
						return nil, fmt.Errorf("unexpected child %s", id)
					}
					reads++
					stamp := time.Unix(int64(reads), 0).UTC().Format(time.RFC3339)
					o := snapshotObject{"panel": "STASH", "layout": "FRAGMENTS", "section": 1, "selected": 1, "tabCount": 3,
						"inputMode": "KEYBOARD", "processId": 7, "capturedAt": stamp}
					if name == "open-inventory" {
						o["panel"], o["layout"], o["section"], o["selected"], o["tabCount"], o["source"], o["titleAt"] = "HUD", "NONE", 0, 0, 0, "resident-wgc", stamp
					}
					if reads > 1 {
						switch tc.fault {
						case "child":
							return nil, fmt.Errorf("observation failed")
						case "stale":
							o["capturedAt"], o["titleAt"] = "1970-01-01T00:00:01Z", "1970-01-01T00:00:01Z"
						case "pid":
							o["processId"] = 8
						case "cancel":
							cancel()
						case "unexpected":
							switch name {
							case "open-inventory":
								o["panel"] = "CHARACTER"
								delete(o, "titleAt")
							case "select-stash-tab":
								o["selected"] = 3
							case "select-stash-section":
								o["section"] = 3
							}
						case "delayed":
							if reads == 4 {
								switch name {
								case "open-inventory":
									o["panel"] = "INVENTORY"
								case "select-stash-tab":
									o["selected"] = 2
								case "select-stash-section":
									o["section"] = 2
								}
							}
						}
					}
					if pin := in["expectedTab"]; pin != nil && pin.(snapshotObject)["index"] != int64(o["selected"].(int)) {
						return nil, fmt.Errorf("SNAPSHOT_TAB_CHANGED")
					}
					return json.Marshal(o)
				})
				rep := &fixtureReporter{}
				raw, err := (Runner{Sleep: immediateSleep}).Run(ctx, pkg, a, caller, rep)
				if (err == nil) != tc.ok || reads != tc.reads || commands != 1 || tc.ok && len(rep.payloads) != 3 {
					t.Fatalf("reads=%d commands=%d events=%d result=%s err=%v", reads, commands, len(rep.payloads), raw, err)
				}
			})
		}
	}
}

func TestPoE2LocateDeadlineDuringProbe(t *testing.T) {
	pkg := loadPoE2Stream(t, "locate-gems")
	for _, edge := range []string{"hover", "copy"} {
		t.Run(edge, func(t *testing.T) {
			now := time.Unix(0, 0)
			copies, hovers, parks := 0, 0, 0
			ui := snapshotUI{}
			caller := CallerFunc(func(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
				switch id {
				case "poe2/snapshot-panel":
					return json.Marshal(snapshotObject{"panel": "STASH", "layout": "GEMS_VISIBLE", "selected": 1, "tabCount": 1, "inputMode": "KEYBOARD", "processId": 7, "capturedAt": ui.stamp()})
				case "poe2/stash-move":
					if in["x"] == int64(440) {
						parks++
					} else {
						hovers++
					}
				case "poe2/gem-window":
					if in["mode"] == "COUNT" {
						return json.Marshal(snapshotObject{"count": 3, "at": ui.stamp()})
					}
					return json.Marshal(snapshotObject{"rows": []int{322}, "states": [][]string{{"OCCUPIED", "OCCUPIED", "OCCUPIED"}}, "thumb": []int{}, "stop": "OTHER", "unknown": false, "at": ui.stamp()})
				case "poe2/stash-copy":
					copies++
					if edge == "copy" {
						now = now.Add(600 * time.Second)
					}
					return json.Marshal(snapshotObject{"status": "NO_UPDATE"})
				default:
					return nil, fmt.Errorf("unexpected %s", id)
				}
				return json.Marshal(snapshotObject{})
			})
			runner := Runner{Now: func() time.Time { return now }, Sleep: func(ctx context.Context, d time.Duration) error {
				if edge == "hover" && d == 140*time.Millisecond {
					now = now.Add(600 * time.Second)
				}
				return immediateSleep(ctx, d)
			}}
			_, err := runner.Run(context.Background(), pkg, snapshotObject{"mode": "SEARCH", "expectedProcessId": 7, "tabIndex": 1, "tabCount": 1, "expectedCount": 3, "modifier": "CTRL", "gems": []any{snapshotObject{"kind": "SKILL", "level": 1}}}, caller, &fixtureReporter{})
			if err == nil || !strings.Contains(err.Error(), "LOCATE_DEADLINE") || copies != map[string]int{"copy": 1, "hover": 0}[edge] || hovers != 1 || parks != 2 {
				t.Fatalf("err=%v copies=%d hovers=%d parks=%d", err, copies, hovers, parks)
			}
		})
	}
}

func TestPoE2SettledBackpack(t *testing.T) {
	pkg := loadPoE2Stream(t, "settled-backpack")
	for _, tc := range []struct {
		fault, reason string
		reads         int
	}{
		{"resolved", "", 3}, {"persistent", "", 3}, {"known-lost", "BACKPACK_CHANGED", 2},
		{"pid", "BACKPACK_PID_CHANGED", 2}, {"equal", "BACKPACK_STALE_SWEEP", 1},
		{"stale", "BACKPACK_STALE_SWEEP", 2}, {"child", "unavailable", 2},
		{"wrong-source", "BACKPACK_SOURCE", 2}, {"extra-frame", "BACKPACK_SOURCE", 2},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			reads := 0
			ui := snapshotUI{}
			after := ui.stamp()
			if tc.fault == "equal" {
				after = "1970-01-01T00:16:42.1Z"
			}
			caller := CallerFunc(func(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
				if id != "poe2/inventory-grid" || in["layout"] != "KEYBOARD_FRAME" {
					return nil, fmt.Errorf("unexpected action %s", id)
				}
				reads++
				cells := make([]string, 60)
				for i := range cells {
					cells[i] = "EMPTY"
				}
				if reads < 3 || tc.fault == "persistent" {
					cells[8] = "UNKNOWN"
				}
				if reads == 1 {
					cells[12] = "UNKNOWN"
				}
				stamps := []string{ui.stamp()}
				o := snapshotObject{"cells": cells, "times": stamps, "source": "resident-wgc", "processId": 7}
				if tc.fault == "equal" {
					stamps[0] = "1970-01-01T00:16:42.100Z"
				}
				if reads == 2 {
					switch tc.fault {
					case "known-lost":
						cells[59] = "UNKNOWN"
					case "pid":
						o["processId"] = 8
					case "stale":
						stamps[0] = after
					case "extra-frame":
						o["times"] = append(stamps, ui.stamp())
					case "wrong-source":
						o["source"] = "other"
					case "child":
						return nil, fmt.Errorf("unavailable")
					}
				}
				return json.Marshal(o)
			})
			rep := &fixtureReporter{}
			raw, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": 7, "after": after}, caller, rep)
			if reads != tc.reads {
				t.Fatalf("reads=%d, err=%v", reads, err)
			}
			if tc.reason != "" {
				if err == nil || !strings.Contains(err.Error(), tc.reason) {
					t.Fatalf("want %s, got %v", tc.reason, err)
				}
				return
			}
			uncertain := tc.fault == "persistent"
			if err != nil || strings.Contains(string(raw), "UNKNOWN") != uncertain || len(rep.payloads) != map[bool]int{true: 3, false: 2}[uncertain] {
				t.Fatalf("unexpected last sweep %s events=%v err=%v", raw, rep.payloads, err)
			}
		})
	}
}

func TestPoE2StashDestinationLoading(t *testing.T) {
	pkg := loadPoE2Stream(t, "select-stash-tab")
	for _, fault := range []string{"delayed", "stuck", "changed", "stale", "pid"} {
		t.Run(fault, func(t *testing.T) {
			reads, keys := 0, 0
			caller := CallerFunc(func(_ context.Context, id string, in snapshotObject) (json.RawMessage, error) {
				switch id {
				case "poe2/snapshot-key":
					keys++
					return json.Marshal(snapshotObject{})
				case "poe2/snapshot-panel":
				default:
					t.Fatal(id)
				}
				reads++
				stamp := time.Unix(int64(reads), 0).UTC().Format(time.RFC3339)
				o := snapshotObject{"panel": "STASH", "layout": "NORMAL", "selected": 1, "tabCount": 3, "section": 0, "inputMode": "KEYBOARD", "processId": 7, "capturedAt": stamp}
				if reads > 1 {
					o["layout"] = "UNSUPPORTED"
					o["selected"] = 2
				}
				if reads > 2 {
					if in["expectedTab"].(snapshotObject)["index"] != int64(2) {
						t.Fatal("unpinned settle")
					}
					switch fault {
					case "delayed":
						if reads == 5 {
							o["layout"] = "QUAD"
						}
					case "changed":
						o["selected"] = 3
					case "pid":
						o["processId"] = 8
					case "stale":
						o["capturedAt"] = time.Unix(2, 0).UTC().Format(time.RFC3339)
					}
				}
				return json.Marshal(o)
			})
			raw, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": 7, "expectedTab": 1, "tabIndex": 2, "tabCount": 3}, caller, &fixtureReporter{})
			if keys != 1 {
				t.Fatal(keys)
			}
			switch fault {
			case "delayed", "stuck":
				var got struct{ Layout string }
				if err != nil || json.Unmarshal(raw, &got) != nil || fault == "delayed" && (reads != 5 || got.Layout != "QUAD") || fault == "stuck" && (reads != 6 || got.Layout != "UNSUPPORTED") {
					t.Fatal(reads, string(raw), err)
				}
			default:
				if err == nil || reads != 3 {
					t.Fatal(reads, err)
				}
			}
		})
	}
}
