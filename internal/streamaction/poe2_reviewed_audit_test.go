package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestReviewedBackpackAudit(t *testing.T) {
	pkg := loadPoE2Stream(t, "backpack-audit")
	for _, tc := range []struct{ fault, want string }{
		{"delivered", ""}, {"singleton", ""}, {"edge", ""}, {"all", ""}, {"unknown", "CELLS"}, {"hole", "CELLS"}, {"overlap", "OVERLAP"}, {"outside", "CELLS"}, {"short", "schema"}, {"extra", "schema"}, {"cursor", "CURSOR"}, {"origin", "IDENTITY"}, {"end", "IDENTITY"}, {"stale", "IDENTITY"}, {"adjacent", "NEIGHBOR"}, {"unresolved", "NEIGHBOR"}, {"drift", "AUDIT_CHANGED"}, {"pid", "AUDIT_STALE"}, {"unlisted", "PARTIAL"},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			type rect struct{ r, c, w, h int }
			layout := []rect{{1, 1, 2, 4}, {1, 3, 2, 3}, {1, 5, 2, 3}, {1, 7, 2, 3}, {4, 3, 2, 2}, {4, 5, 2, 2}, {5, 9, 1, 1}, {5, 10, 1, 1}, {5, 11, 1, 1}, {5, 12, 1, 1}}
			idx := 3
			if tc.fault == "singleton" {
				idx = 9
			}
			if tc.fault == "edge" {
				layout = []rect{{1, 12, 1, 4}, {2, 1, 1, 1}}
				idx = 0
			}
			var owners [60]int
			var hints []any
			for j, r := range layout {
				for y := 0; y < r.h; y++ {
					for x := 0; x < r.w; x++ {
						owners[(r.r-1+y)*12+r.c-1+x] = j + 1
					}
				}
				if j == idx || tc.fault == "all" && j < 6 {
					hints = append(hints, snapshotObject{"inventoryRow": r.r, "inventoryColumn": r.c, "width": r.w, "height": r.h, "fingerprint": cleanupHash(j + 1)})
				}
			}
			hint := hints[0].(snapshotObject)
			switch tc.fault {
			case "overlap":
				hints = append(hints, hint)
			case "outside":
				hint["inventoryColumn"] = 12
			case "short":
				hint["fingerprint"] = "abc"
			case "extra":
				hint["other"] = true
			}
			args := snapshotObject{"expectedProcessId": 7, "modifier": "WIN_AS_CTRL", "reviewedItems": hints}
			if tc.fault == "unlisted" {
				delete(args, "reviewedItems")
			}
			ui := vendorUI{}
			grids, copies, probes := 0, 0, 0
			var points []int
			x, y := 0, 0
			caller := CallerFunc(func(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
				switch id {
				case "poe2/inventory-grid":
					grids++
					var cells []string
					for _, v := range owners {
						if v == 0 {
							cells = append(cells, "EMPTY")
						} else {
							cells = append(cells, "OCCUPIED")
						}
					}
					pid := 7
					switch tc.fault {
					case "hole":
						cells[19] = "EMPTY"
					case "unknown":
						cells[19] = "UNKNOWN"
					case "drift":
						if grids == 3 {
							cells[57] = "EMPTY"
						}
					case "pid":
						pid = 8
					}
					return json.Marshal(snapshotObject{"processId": pid, "source": "resident-wgc", "cells": cells, "times": []string{ui.stamp()}})
				case "poe2/inventory-move":
					x, y = int(in["x"].(int64)), int(in["y"].(int64))
					ox := x
					if tc.fault == "cursor" && x == 2152 {
						ox++
					}
					return json.Marshal(snapshotObject{"observedX": ox, "observedY": y})
				case "poe2/stash-footprint":
					probes++
					i := (int(in["row"].(int64))-1)*12 + int(in["column"].(int64)) - 1
					j := owners[i] - 1
					r := layout[j]
					if j == idx || tc.fault == "all" && j < 6 {
						if tc.fault != "unlisted" {
							t.Fatal("measured reviewed item", j)
						}
						r.w, r.h = 0, 0
					}
					if tc.fault == "unresolved" && j == 2 {
						r.w, r.h = 0, 0
					}
					return json.Marshal(snapshotObject{"processId": 7, "capturedAt": ui.stamp(), "width": r.w, "height": r.h})
				case "poe2/gear-copy":
					if int(in["x"].(int64)) != x || int(in["y"].(int64)) != y || in["modifier"] != "WIN_AS_CTRL" {
						t.Fatal(in)
					}
					copies++
					i := (y-823)/70*12 + (x-1731)/70
					j := owners[i] - 1
					if j == idx {
						points = append(points, i)
					}
					hash := cleanupHash(j + 1)
					if tc.fault == "adjacent" && j == 2 {
						hash = cleanupHash(idx + 1)
					}
					if tc.fault == "origin" && i == 6 || tc.fault == "end" && i == 31 {
						hash = cleanupHash(99)
					}
					if tc.fault == "stale" && i == 31 {
						return json.Marshal(snapshotObject{"status": "NO_UPDATE"})
					}
					return json.Marshal(snapshotObject{"status": "FRESH", "fields": []string{"盾牌", "魔法", "測試"}, "fingerprint": hash, "sections": [][]string{{}, {"物品等級: 15"}}})
				default:
					return nil, fmt.Errorf("unexpected action %s", id)
				}
			})
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, args, caller, &fixtureReporter{})
			if tc.want != "" && tc.want != "PARTIAL" {
				if err == nil || !strings.Contains(err.Error(), tc.want) || len(out) > 0 {
					t.Fatal(err, string(out))
				}
				return
			}
			var report struct {
				Result           string
				Items            []snapshotObject
				Cells, Occupancy []string
				Unresolved       []snapshotObject
			}
			if err != nil || json.Unmarshal(out, &report) != nil || grids != 3 {
				t.Fatal(err, string(out))
			}
			if tc.want == "PARTIAL" {
				if report.Result != "PARTIAL" || len(report.Unresolved) != 6 || len(report.Items) != 9 {
					t.Fatal(report.Result, len(report.Unresolved))
				}
				return
			}
			r := layout[idx]
			start := (r.r-1)*12 + r.c - 1
			end := start + (r.h-1)*12 + r.w - 1
			if report.Result != "COMPLETE" || len(report.Items) != len(layout) || len(report.Unresolved) != 0 || len(points) == 0 || points[0] != start || points[len(points)-1] != end || probes != len(layout)-len(hints) {
				t.Fatal(report.Result, points, copies, probes)
			}
			if (tc.fault == "singleton" && copies != 10) || (tc.fault == "delivered" && copies != 11) || (tc.fault == "all" && copies != 16) {
				t.Fatal(copies)
			}
			for i, v := range owners {
				want := "EMPTY"
				if v != 0 {
					want = "OCCUPIED"
				}
				if report.Cells[i] != want || report.Occupancy[i] != want {
					t.Fatal(i)
				}
			}
		})
	}
}
