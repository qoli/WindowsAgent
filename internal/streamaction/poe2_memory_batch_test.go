package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// Only navigation, page-level evidence and exact Ctrl-clicks are available.
// A clipboard read, hover review, vendor or recovery call fails the fixture.
type memoryBatchWorld struct {
	pages                            map[int][]snapshotObject
	bag                              []snapshotObject
	tab, ticks, clicks, reads, moves int
	fault                            string
}

func (w *memoryBatchWorld) Call(_ context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	w.ticks++
	layout, pitch := "NORMAL", 70
	if id == "poe2/select-stash-tab" {
		w.tab = int(in["tabIndex"].(int64))
	}
	if w.tab == 1 {
		layout, pitch = "QUAD", 35
	}
	p := snapshotObject{"processId": 7, "panel": "STASH", "inputMode": "KEYBOARD", "selected": w.tab, "tabCount": 18, "layout": layout, "capturedAt": fmt.Sprintf("2026-01-01T00:00:00.%07dZ", w.ticks)}
	switch id {
	case "poe2/open-stash":
		return json.Marshal(snapshotObject{"opened": p})
	case "poe2/select-stash-tab", "poe2/snapshot-panel":
		if w.fault == "page" {
			p["selected"] = 8
		}
		if w.fault == "guild" {
			p["stashKind"] = "GUILD"
		}
	case "poe2/stash-page-read":
		if in["details"] != true {
			return nil, fmt.Errorf("not detailed")
		}
		p = snapshotObject{"processId": 7, "source": "process-memory", "surface": in["surface"], "status": "PARTIAL_ITEMS"}
		if in["surface"] == "BACKPACK" {
			w.reads++
			if w.reads == 1 && (w.fault == "empty" || w.fault == "uncertain") {
				if in["mode"] != "MEMORY_THEN_GRID" {
					return nil, fmt.Errorf("missing fallback contract")
				}
				states := strings.Repeat("E", 60)
				if w.fault == "uncertain" {
					states = "U" + states[1:]
				}
				w.ticks++
				return json.Marshal(snapshotObject{"processId": 7, "surface": "BACKPACK", "source": "resident-wgc", "status": "OCCUPANCY_ONLY",
					"before": fmt.Sprintf("2026-01-01T00:00:00.%07dZ", w.ticks-1), "after": fmt.Sprintf("2026-01-01T00:00:00.%07dZ", w.ticks),
					"states": states, "attempts": []any{snapshotObject{"source": "process-memory", "status": "NO_VISIBLE_ITEMS"}, snapshotObject{"source": "resident-wgc", "status": "OCCUPANCY_ONLY"}}})
			}
			if w.fault == "retained" && w.reads == 2 {
				w.bag[0]["baseName"] = "changed"
			}
			if w.fault == "extra" && w.reads == 2 {
				w.bag = append(w.bag, batchObject(8, 5, 3))
			}
			p["geometry"], p["items"] = "12x5", w.bag
		} else {
			p["geometry"], p["items"] = fmt.Sprintf("%dx%d", 840/pitch, 840/pitch), w.pages[w.tab]
			if w.fault == "miss" {
				p["status"] = "NO_VISIBLE_ITEMS"
				delete(p, "items")
			}
		}
	case "poe2/stash-move":
		w.moves++
		p["observedX"], p["observedY"] = in["x"], in["y"]
		if w.fault == "drift" {
			p["observedX"] = 0
		}
	case "poe2/withdraw-item":
		w.clicks++
		if w.fault == "lost" {
			return nil, fmt.Errorf("lost dispatch")
		}
		if in["modifier"] != "WIN_AS_CTRL" {
			return nil, fmt.Errorf("wrong modifier")
		}
		for i, it := range w.pages[w.tab] {
			r, c, h := it["row"].(int), it["column"].(int), it["height"].(int)
			if in["x"] != int64(23+pitch/2+(c-1)*pitch) || in["y"] != int64(168+(pitch+1)/2+(r-1+(h-1)/2)*pitch) {
				continue
			}
			if w.fault != "source" {
				w.pages[w.tab] = append(w.pages[w.tab][:i], w.pages[w.tab][i+1:]...)
			}
			delivered := snapshotObject{}
			for k, v := range it {
				delivered[k] = v
			}
			delivered["row"], delivered["column"] = 1+2*((w.clicks-1)/6), 1+2*((w.clicks-1)%6)
			if w.fault == "wrong" {
				delivered["itemLevel"] = 1
			}
			w.bag = append(w.bag, delivered)
			return json.Marshal(snapshotObject{"screenX": in["x"], "screenY": in["y"], "ctrlVerified": true, "released": true})
		}
		return nil, fmt.Errorf("wrong cell %v", in)
	default:
		return nil, fmt.Errorf("unexpected %s", id)
	}
	return json.Marshal(p)
}
func batchIdentity(n int) snapshotObject {
	return snapshotObject{"metadataKey": "Test/Armour", "baseName": "測試", "rarity": []string{"MAGIC", "RARE"}[n%2], "identification": "IDENTIFIED", "itemLevel": 70, "corrupted": false, "affixes": []any{snapshotObject{"group": "explicit", "id": "Test", "rolls": []any{n}}}}
}
func batchObject(n, r, c int) snapshotObject {
	v := batchIdentity(n)
	v["row"], v["column"], v["width"], v["height"] = r, c, 2, 2
	if r == 5 {
		v["height"] = 1
	}
	return v
}
func TestMemoryWithdrawBatch(t *testing.T) {
	pkg := loadPoE2Stream(t, "stash-withdraw-batch")
	for _, tc := range []struct {
		fault, reason string
		clicks        int
	}{
		{"empty", "", 3}, {"uncertain", "EMPTY_UNPROVEN", 0}, {"twelve", "", 12}, {"ok", "", 3}, {"cross", "", 3}, {"page", "PAGE", 0}, {"guild", "PAGE", 0}, {"miss", "SOURCE", 0}, {"drift", "CURSOR", 0}, {"lost", "lost dispatch", 1}, {"prior", "AMBIGUOUS", 0}, {"duplicate", "AMBIGUOUS", 0}, {"changed", "IDENTITY", 0}, {"source", "SOURCE_DELTA", 3}, {"retained", "BAG_DELTA", 3}, {"extra", "BAG_DELTA", 3}, {"wrong", "DELIVERY", 3}, {"full", "NO_SPACE", 0}, {"mixed", "", 0}, {"overlap", "OVERLAP", 0},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			w := &memoryBatchWorld{tab: 1, fault: tc.fault, bag: []snapshotObject{batchObject(9, 5, 11)}, pages: map[int][]snapshotObject{1: {batchObject(1, 1, 1), batchObject(2, 23, 23), batchObject(3, 1, 4), batchObject(14, 3, 4)}, 2: {batchObject(2, 11, 11), batchObject(4, 3, 4)}}}
			items := []snapshotObject{}
			for i, v := range w.pages[1][:3] {
				items = append(items, snapshotObject{"tabIndex": 1, "layout": "QUAD", "row": v["row"], "column": v["column"], "width": 2, "height": 2, "memoryIdentity": batchIdentity(i + 1)})
			}
			switch tc.fault {
			case "empty", "uncertain":
				w.bag = nil
			case "twelve":
				for i := 4; i <= 12; i++ {
					w.pages[1] = append(w.pages[1], batchObject(i, 6, i*2-1))
					items = append(items, snapshotObject{"tabIndex": 1, "layout": "QUAD", "row": 6, "column": i*2 - 1, "width": 2, "height": 2, "memoryIdentity": batchIdentity(i)})
				}
			case "cross", "changed":
				items[1]["tabIndex"], items[1]["layout"], items[1]["row"], items[1]["column"] = 2, "NORMAL", 11, 11
				if tc.fault == "changed" {
					w.pages[2][0] = batchObject(6, 11, 11)
				}
			case "prior":
				w.bag = []snapshotObject{batchObject(1, 1, 1)}
			case "duplicate":
				items[1] = items[0]
			case "mixed":
				items[0]["fingerprint"] = strings.Repeat("b", 64)
			case "overlap":
				w.pages[1] = append(w.pages[1], batchObject(8, 2, 2))
			case "full":
				for c := 1; c < 12; c += 2 {
					for _, r := range []int{1, 3} {
						w.bag = append(w.bag, batchObject(9, r, c))
					}
				}
			}
			units := []any{}
			for _, it := range items {
				units = append(units, it)
			}
			args := snapshotObject{"source": "process-memory", "items": units, "tabCount": 18, "expectedProcessId": 7, "modifier": "WIN_AS_CTRL", "confirmation": "WITHDRAW_TO_BACKPACK_ONLY"}
			if tc.fault == "twelve" {
				raw, err := json.Marshal(args)
				if err != nil || json.Unmarshal(raw, &args) != nil {
					t.Fatal("JSON handoff")
				}
			}
			rep := &fixtureReporter{}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, args, w, rep)
			ok := tc.fault == "empty" || tc.fault == "twelve" || tc.fault == "ok" || tc.fault == "cross"
			if (err == nil) != ok || w.clicks != tc.clicks || err != nil && !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("clicks=%d error=%v", w.clicks, err)
			}
			intents, verified := 0, 0
			for _, v := range rep.payloads {
				var e struct{ Phase string }
				if json.Unmarshal(v, &e) != nil {
					t.Fatal("bad event")
				}
				if e.Phase == "QUICK_CLICK" {
					intents++
				}
				if e.Phase == "ITEM_VERIFIED" {
					verified++
				}
			}
			if intents != w.clicks || !ok && verified != 0 {
				t.Fatalf("intents=%d verified=%d", intents, verified)
			}
			if ok && (w.reads != 2 || verified != tc.clicks || !strings.Contains(string(out), "process-memory") || strings.Contains(string(out), "fingerprint")) {
				t.Fatalf("reads=%d verified=%d %s", w.reads, verified, out)
			}
		})
	}
}
