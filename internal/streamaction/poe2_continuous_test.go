package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The terminal grid is the only response to a burst. A lost gesture, a
// foreign cell or even a late frame must never produce a partial receipt.
func TestPoE2DirectBatch(t *testing.T) {
	pkg := loadPoE2Stream(t, "vendor-sale")
	path, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/vendor-quick-click")
	ptr, err := pointeraction.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		fault, want  string
		sends, posts int
	}{
		{"", "", 7, 1}, {"maximum", "", 12, 1},
		{"transient-row", "", 6, 1}, {"persistent-row", "R1C9:E>O,R1C10:E>O,R1C11:E>U", 6, 1},
		{"late-frame", "", 7, 1}, {"persistent", "R4C7:E>O,R4C8:E>O", 7, 1},
		{"mixed", "R4C7:E>U,R4C8:E>O", 6, 1}, {"lost", "lost contact", 3, 0},
		{"miss", "R1C5:E>O", 7, 1}, {"other", "R5C11:O>E", 7, 1}, {"fade", "R1C3:E>U", 7, 1},
		{"reviewed", "", 6, 1}, {"missing-interior", "VENDOR_ITEM_MISSING R3C4", 0, 0},
		{"uncertain-target", "", 7, 1}, {"stale-copy", "reason=COPY", 0, 0}, {"cursor", "VENDOR_CURSOR_CHANGED", 0, 0},
		{"bad-shape", "VENDOR_FINGERPRINT_SHAPE", 0, 0}, {"wrong-last", "VENDOR_ITEM_CHANGED", 0, 0}, {"shape", "VENDOR_FOOTPRINT_CHANGED", 0, 0},
		{"tab", "VENDOR_NOT_STOCK", 0, 0}, {"overlap", "VENDOR_ITEM_OVERLAP", 0, 0},
		{"bounds", "VENDOR_RECTANGLE", 0, 0}, {"auth", "schema", 0, 0}, {"too-many", "schema", 0, 0},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			ui := vendorUI{state: "SHOP"}
			type rect struct{ row, col, w, h int }
			layout := []rect{{1, 3, 2, 3}, {1, 5, 2, 3}, {1, 7, 2, 3}, {4, 1, 2, 2}, {4, 3, 2, 2}, {4, 5, 2, 2}, {4, 7, 2, 2}}
			if tc.fault == "mixed" {
				layout = []rect{{1, 1, 2, 3}, {1, 3, 2, 3}, {1, 5, 2, 3}, {1, 7, 2, 3}, {1, 9, 2, 3}, {4, 7, 2, 2}}
			}
			if strings.HasSuffix(tc.fault, "-row") {
				layout = []rect{{1, 1, 2, 4}, {1, 3, 2, 4}, {1, 5, 2, 4}, {1, 7, 2, 2}, {3, 7, 2, 2}, {1, 9, 2, 2}}
			}
			if tc.fault == "reviewed" || tc.fault == "missing-interior" {
				layout = []rect{{1, 1, 2, 4}, {1, 3, 2, 3}, {1, 5, 2, 3}, {1, 7, 2, 3}, {4, 3, 2, 2}, {4, 5, 2, 2}}
			}
			if tc.fault == "maximum" || tc.fault == "too-many" {
				layout = nil
				for i := 0; i < 12; i++ {
					layout = append(layout, rect{1, i + 1, 1, 1})
				}
			}
			cells := make([]string, 60)
			for i := range cells {
				cells[i] = "EMPTY"
			}
			cells[58], cells[59] = "OCCUPIED", "OCCUPIED"
			if strings.HasSuffix(tc.fault, "-row") || tc.fault == "reviewed" {
				cells[56], cells[57] = "OCCUPIED", "OCCUPIED"
			}
			fill := func(r rect, v string) {
				for y := r.row - 1; y < r.row-1+r.h; y++ {
					for x := r.col - 1; x < r.col-1+r.w; x++ {
						cells[y*12+x] = v
					}
				}
			}
			var items []any
			for i, r := range layout {
				fill(r, "OCCUPIED")
				items = append(items, snapshotObject{"inventoryRow": r.row, "inventoryColumn": r.col, "width": r.w, "height": r.h, "fingerprint": cleanupHash(i + 1)})
			}
			args := snapshotObject{"expectedProcessId": 7, "mode": "DIRECT_BATCH", "modifier": "WIN_AS_CTRL", "confirmation": "SELL_SELECTED_FOR_GOLD", "openInvocationId": "act_open", "auditInvocationId": "act_audit", "items": items, "reviewedAt": "1970-01-01T00:00:00Z"}
			switch tc.fault {
			case "bad-shape":
				items[3].(snapshotObject)["fingerprint"] = cleanupHash(1)
			case "missing-interior":
				cells[27] = "EMPTY"
			case "shape", "uncertain-target":
				cells[55] = "UNKNOWN"
			case "overlap":
				items[1].(snapshotObject)["inventoryColumn"] = 4
			case "bounds":
				items[1].(snapshotObject)["inventoryColumn"] = 12
			case "auth":
				args["confirmation"] = "SELL_ONE_FOR_GOLD"
			case "too-many":
				args["items"] = append(items, items[0])
			}
			xs := []int64{1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503}
			var n, posts, pre, copies, probes int
			var settled time.Duration
			sleep := func(_ context.Context, d time.Duration) error {
				if n == len(layout) {
					settled += d
				}
				return nil
			}
			var x, y int64
			caller := CallerFunc(func(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
				if n > 0 && n < len(layout) && id != "poe2/inventory-move" && id != "poe2/vendor-quick-click" {
					t.Fatalf("interleaved %s", id)
				}
				switch id {
				case "poe2/inventory-grid":
					ref, diagnosing := in["diagnoseAgainst"].(string)
					if diagnosing != (n > 0) || diagnosing && len(ref) != 60 {
						t.Fatal("unexpected diagnostic request", in)
					}
					if n > 0 {
						posts++
						if strings.HasSuffix(tc.fault, "-row") {
							if x != 2170 || y != 1170 {
								t.Fatal("terminal sample before park")
							}
							// Synthetic timing, not a measurement of the overlay lifetime.
							if tc.fault == "persistent-row" || settled <= 450*time.Millisecond {
								cells[8], cells[9], cells[10] = "OCCUPIED", "OCCUPIED", "UNKNOWN"
							}
						}
						// Synthetic final animation frame: only the upper row
						// of the last 2x2 remains until the UI settles.
						if tc.fault == "persistent" || tc.fault == "late-frame" && settled < 450*time.Millisecond {
							cells[42], cells[43] = "OCCUPIED", "OCCUPIED"
						}
						if tc.fault == "mixed" {
							cells[42], cells[43] = "UNKNOWN", "OCCUPIED"
						}
						if tc.fault == "other" {
							cells[58] = "EMPTY"
						}
						if tc.fault == "fade" {
							cells[2] = "UNKNOWN"
						}
					} else {
						pre++
					}
					frame := snapshotObject{"processId": 7, "source": "resident-wgc", "cells": cells, "times": []string{ui.stamp()}}
					if tc.fault == "persistent-row" && n > 0 {
						if ref != strings.Repeat("E", 56)+"OOOO" {
							t.Fatal(ref)
						}
						frame["diagnostics"] = []string{"R1C9@2293,816:COLOUR:0/180/0/180", "R1C10@2363,816:COLOUR:0/180/0/180", "R1C11@2433,816:UNKNOWN:0/180/180/0"}
					}
					return json.Marshal(frame)
				case "poe2/observe-vendor":
					if n > 0 {
						t.Fatal("unexpected post-sale shop observation")
					}
					if tc.fault == "tab" && copies > 0 {
						ui.state = "BUYBACK"
					}
				case "poe2/inventory-move":
					x, y = in["x"].(int64), in["y"].(int64)
					if tc.fault == "cursor" && x != 2170 {
						return json.Marshal(snapshotObject{"observedX": x + 1, "observedY": y})
					}
					if n > 0 && n < len(layout) && x == 2170 {
						t.Fatal("parked inside burst")
					}
				case "poe2/stash-footprint":
					probes++
					if (tc.fault != "shape" && tc.fault != "uncertain-target") || copies != len(layout)-1 {
						t.Fatal("unexpected highlight measurement", in)
					}
					r := layout[copies]
					if in["checkOrigin"] != true || int64(r.col) != in["column"] || int64(r.row) != in["row"] {
						t.Fatal(in)
					}
					if tc.fault == "shape" && copies == len(layout)-1 {
						r.w = 1
					}
					return json.Marshal(snapshotObject{"width": r.w, "height": r.h, "capturedAt": ui.stamp(), "processId": 7})
				case "poe2/gear-copy":
					r := layout[copies]
					if x != xs[r.col-1] || y != int64(823+70*(r.row-1)) || in["x"] != x || in["y"] != y || in["modifier"] != "WIN_AS_CTRL" {
						t.Fatal(in)
					}
					if tc.fault == "stale-copy" && copies == len(layout)-1 {
						return json.Marshal(snapshotObject{"status": "NO_UPDATE"})
					}
					copies++
					digest := cleanupHash(copies)
					if tc.fault == "wrong-last" && copies == len(layout) {
						digest = vendorDigest
					}
					return json.Marshal(snapshotObject{"status": "FRESH", "fingerprint": digest, "fields": []string{"胸甲", "魔法", "同名測試"}})
				case "poe2/vendor-quick-click":
					if err := ptr.ValidateInput(in); err != nil {
						t.Fatal(err)
					}
					r := layout[n]
					if n >= len(layout) || copies != len(layout) || x != in["x"] || x != xs[r.col-1] || y != in["y"] || y != int64(823+70*(r.row-1)) || in["modifier"] != "WIN_AS_CTRL" {
						t.Fatal(n, copies, in, x, y)
					}
					n++
					if tc.fault != "miss" || n != 2 {
						fill(r, "EMPTY")
					}
					if tc.fault == "lost" && n == 3 {
						return nil, fmt.Errorf("lost contact")
					}
					return json.Marshal(snapshotObject{})
				default:
					t.Fatal("unexpected", id)
				}
				return ui.Call(ctx, id, in)
			})
			rep := &fixtureReporter{}
			out, e := (Runner{Sleep: sleep}).Run(context.Background(), pkg, args, caller, rep)
			if (tc.fault == "shape" || tc.fault == "uncertain-target") && probes != 1 {
				t.Fatal(probes, e)
			}
			if (e == nil) != (tc.want == "") || !strings.Contains(fmt.Sprint(e), tc.want) || n != tc.sends || posts != tc.posts || n > 0 && pre != 1 {
				t.Fatalf("sent=%d pre=%d post=%d err=%v", n, pre, posts, e)
			}
			if strings.HasSuffix(tc.fault, "-row") && settled != 750*time.Millisecond {
				t.Fatal(settled)
			}
			if tc.fault == "persistent-row" {
				for _, field := range []string{"releaseToReadMs=", "readMs=", "last=R1C9:2x2", " samples=R1C9@2293,816:COLOUR:0/180/0/180;R1C10@2363,816:COLOUR:0/180/0/180;R1C11@2433,816:UNKNOWN:0/180/180/0"} {
					if !strings.Contains(e.Error(), field) {
						t.Fatal(e)
					}
				}
			}
			if tc.fault == "mixed" && (!strings.Contains(e.Error(), "capturedAt=") || !strings.Contains(e.Error(), "releaseToCheckMs=")) {
				t.Fatal(e)
			}
			pending, sold := 0, 0
			at := ""
			for _, p := range rep.payloads {
				var ev struct {
					Phase, CapturedAt string
					SelectionIndex    int
				}
				if err := json.Unmarshal(p, &ev); err != nil {
					t.Fatal(err)
				}
				switch ev.Phase {
				case "SALE_PENDING":
					pending++
					if sold > 0 || ev.SelectionIndex != pending {
						t.Fatal(string(p))
					}
				case "SOLD":
					sold++
					if at == "" {
						at = ev.CapturedAt
					}
					if pending != len(layout) || ev.SelectionIndex != sold || at != ev.CapturedAt {
						t.Fatal(string(p))
					}
				default:
					t.Fatal(string(p))
				}
			}
			if pending != n || e != nil && (sold != 0 || len(out) > 0) || e == nil && (sold != n || !strings.Contains(string(out), at)) {
				t.Fatal(n, pending, sold, string(out))
			}
		})
	}
}

func TestPoE2StashBurstOrder(t *testing.T) {
	parts := loadCleanup(t)
	for _, layout := range []string{"NORMAL", "QUAD"} {
		u := cleanupFixture(parts, layout, "ok", nil)
		calls := 0
		var settled time.Duration
		sleep := func(_ context.Context, d time.Duration) error {
			if u.clicks == 2 && calls == 0 {
				settled += d
			}
			return nil
		}
		caller := CallerFunc(func(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
			if u.clicks == 1 && id != "poe2/stash-move" && id != "poe2/withdraw-item" {
				t.Fatal("operation between shortcuts", id)
			}
			if u.clicks == 1 && id == "poe2/stash-move" && in["x"] == int64(440) {
				t.Fatal("parking")
			}
			if u.clicks == 2 && calls == 0 && (id == "poe2/snapshot-panel" || id == "poe2/stash-grid" || id == "poe2/inventory-grid") && settled < 450*time.Millisecond {
				t.Fatalf("post-burst %s before settlement at %s", id, settled)
			}
			if u.clicks > 0 && id == "poe2/inventory-grid" {
				calls++
			}
			return u.Call(ctx, id, in)
		})
		rep := &fixtureReporter{}
		_, e := (Runner{Sleep: sleep}).Run(context.Background(), u.main, u.inputs(true), caller, rep)
		if e != nil || calls != 1 || u.clicks != 2 {
			t.Fatal(e, calls, u.clicks)
		}
		var got []string
		for _, p := range rep.payloads {
			var ev struct{ Phase string }
			if e := json.Unmarshal(p, &ev); e != nil {
				t.Fatal(e)
			}
			if ev.Phase == "QUICK_CLICK" || ev.Phase == "ITEM_VERIFIED" {
				got = append(got, ev.Phase)
			}
		}
		if strings.Join(got, ",") != "QUICK_CLICK,QUICK_CLICK,ITEM_VERIFIED,ITEM_VERIFIED" {
			t.Fatal(got)
		}
	}
}
