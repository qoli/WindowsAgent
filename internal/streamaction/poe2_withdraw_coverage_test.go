package streamaction

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// The lower row of a delivered 2x2 icon has no reliable strip colours.
// The guard and fresh copy remain independent of the raw grid.
type coveredBagWorld struct {
	*saleWorld
	fault  string
	probes int
}

func (w *coveredBagWorld) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	u := w.stash
	if id == "poe2/close-panel" {
		return nil, errors.New("stop before shop")
	}
	if id == "poe2/stash-footprint" && in["layout"] == "BACKPACK" {
		if in["checkOrigin"] != true || in["row"] != int64(1) || in["column"] != int64(3) || u.x != 1871 || u.y != 823 {
			return nil, fmt.Errorf("unexpected probe %v", in)
		}
		w.probes++
		h := 2
		if w.fault == "shape" && w.tab == 3 {
			h = 1
		}
		stamp := u.stamp()
		if w.fault == "stale" && w.tab == 3 {
			stamp = "1970-01-01T00:00:01Z"
		}
		return json.Marshal(snapshotObject{"processId": 7, "capturedAt": stamp, "width": 2, "height": h})
	}
	if id == "poe2/gear-copy" && u.x == 1871 && u.y == 823 && w.tab == 3 {
		if w.fault == "lost" {
			return json.RawMessage(`{"status":"NO_UPDATE"}`), nil
		}
		if w.fault == "identity" {
			out := u.readGear()
			out["fingerprint"] = cleanupHash(9)
			return json.Marshal(out)
		}
	}
	raw, err := w.saleWorld.Call(ctx, id, in)
	if err != nil || id != "poe2/inventory-grid" || u.bag[2] == 0 {
		return raw, err
	}
	var grid snapshotObject
	if err = json.Unmarshal(raw, &grid); err != nil {
		return nil, err
	}
	cells := grid["cells"].([]any)
	cells[14], cells[15] = "UNKNOWN", "UNKNOWN"
	if w.tab == 3 {
		if w.fault == "empty" {
			cells[3] = "EMPTY"
		}
		if w.fault == "drift" && w.probes >= 2 {
			cells[59] = "EMPTY"
		}
		if w.fault == "outside" {
			cells[48] = "UNKNOWN"
		}
	}
	return json.Marshal(grid)
}

func TestWithdrawBaselineCoverage(t *testing.T) {
	parts := loadCleanup(t)
	pkg := loadPoE2Stream(t, "stash-sale-batch")
	for _, tc := range []struct {
		fault, reason string
		clicks        int
	}{
		{"ok", "stop before shop", 2}, {"identity", "BAG_PRECLICK", 1}, {"shape", "BAG_PRECLICK", 1},
		{"lost", "BAG_PRECLICK", 1}, {"stale", "WITHDRAW_STALE_FRAME", 1}, {"empty", "WITHDRAW_BASELINE_CONFLICT", 1},
		{"drift", "WITHDRAW_BASELINE_CHANGED", 1}, {"outside", "BAG_PRECLICK", 1}, {"existing", "stop before shop", 1},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			u := cleanupFixture(parts, "NORMAL", "ok", nil)
			u.bag = [60]int{}
			for i := 56; i < 60; i++ {
				u.bag[i] = 9
			}
			pages := map[int][]cleanupPiece{2: {{2, 2, 2, 2, 2, false}}, 3: {{3, 4, 1, 1, 24, false}}}
			u.items = pages[2]
			w := &coveredBagWorld{saleWorld: &saleWorld{stash: u, shop: &vendorUI{}, pages: pages}, fault: tc.fault}
			items := []any{}
			for _, tab := range []int{2, 3} {
				p := pages[tab][0]
				items = append(items, snapshotObject{"tabIndex": tab, "quantity": 1, "itemName": "同名測試", "fingerprint": cleanupHash(1), "origin": snapshotObject{"row": p.row, "column": p.col, "width": p.w, "height": p.h}})
			}
			if tc.fault == "existing" {
				for _, i := range []int{2, 3, 14, 15} {
					u.bag[i] = 8
				}
				items = items[1:]
			}
			args := snapshotObject{"expectedProcessId": 7, "confirmation": "SELL_SELECTED_FOR_GOLD", "modifier": "WIN_AS_CTRL", "items": []any{items}}
			rep := &fixtureReporter{}
			_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, args, w, rep)
			if !strings.Contains(fmt.Sprint(err), tc.reason) || u.clicks != tc.clicks || w.shop.sales != 0 {
				t.Fatal(err, u.clicks, w.probes)
			}
			if tc.clicks == 2 && (w.probes != 2 || !strings.Contains(fmt.Sprintf("%s", rep.payloads), "BAG_FOOTPRINT")) {
				t.Fatalf("missing independent coverage: %d", w.probes)
			}
			for i := 56; i < 60; i++ {
				if u.bag[i] != 9 {
					t.Fatal("baseline item disturbed")
				}
			}
		})
	}
}
