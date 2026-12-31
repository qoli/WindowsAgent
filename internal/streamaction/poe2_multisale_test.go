package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/pointeraction"
)

func saleLoad(row, count int) []any {
	items := []any{}
	for i := 0; i < count; i++ {
		items = append(items, snapshotObject{"tabIndex": 2, "itemName": "同名測試", "quantity": 1, "fingerprint": cleanupHash(i + 1),
			"origin": snapshotObject{"row": row, "column": i + 1, "width": 1, "height": 1}})
	}
	return items
}

func saleLoads(sizes ...int) snapshotObject {
	var loads []any
	for i, n := range sizes {
		loads = append(loads, saleLoad(i+1, n))
	}
	return snapshotObject{"expectedProcessId": 7, "confirmation": "SELL_SELECTED_FOR_GOLD", "modifier": "WIN_AS_CTRL", "items": loads}
}

type saleTrips struct {
	cancel                context.CancelFunc
	worlds                []*saleWorld
	opened, closed, sales int
	fault                 string
	shopFrames            int
}

func (m *saleTrips) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if id == "poe2/open-stash" {
		if m.opened != m.closed || m.opened == len(m.worlds) {
			return nil, fmt.Errorf("unexpected open")
		}
		m.opened++
	}
	if m.opened == 0 {
		return nil, fmt.Errorf("unexpected call %s", id)
	}
	w := m.worlds[m.opened-1]
	if w.closed && w.shop.sales > 0 && w.shop.sales < len(w.stash.items) && id != "poe2/inventory-move" && id != "poe2/vendor-quick-click" {
		return nil, fmt.Errorf("unexpected operation in sale burst: %s", id)
	}
	if id == "poe2/stash-footprint" && w.closed && m.fault == "audit-hole" {
		return nil, fmt.Errorf("re-measured an already verified delivery")
	}
	if id == "poe2/inventory-grid" && w.closed {
		if in["layout"] != "KEYBOARD_FRAME" {
			return nil, fmt.Errorf("unexpected sweep %v", in)
		}
		m.shopFrames++
	}
	if id == "poe2/vendor-quick-click" {
		if err := w.shop.quick.ValidateInput(in); err != nil {
			return nil, err
		}
		slot := int((in["x"].(int64) - 1731) / 70)
		if slot != w.shop.sales || w.stash.bag[slot] != slot+1 {
			return nil, fmt.Errorf("wrong or repeated slot %d", slot)
		}
		w.shop.sales++
		m.sales++
		w.stash.bag[slot] = 0
		if m.fault == "cancel" && m.opened == 2 {
			m.cancel()
			return nil, ctx.Err()
		}
		if m.fault == "lost" && m.opened == 2 {
			return nil, fmt.Errorf("lost sale response")
		}
		return json.Marshal(snapshotObject{})
	}
	raw, e := w.Call(ctx, id, in)
	if e == nil && w.closed && m.opened == 2 && id == "poe2/inventory-grid" {
		var obs snapshotObject
		if e = json.Unmarshal(raw, &obs); e != nil {
			return nil, e
		}
		cells := obs["cells"].([]any)
		switch m.fault {
		case "shop-drift":
			cells[59] = "OCCUPIED"
		case "unknown-arrival":
			cells[59] = "UNKNOWN"
		case "sale-drift":
			if w.shop.sales > 0 {
				cells[59] = "OCCUPIED"
			}
		case "extra-stamp":
			obs["times"] = append(obs["times"].([]any), w.shop.stamp())
		}
		return json.Marshal(obs)
	}
	if e == nil && id == "poe2/vendor-trade" && in["mode"] == "CLOSE" {
		if m.fault == "close" && m.opened == 2 {
			return nil, fmt.Errorf("lost HUD")
		}
		m.closed++
	}
	return raw, e
}

func TestPoE2SaleTrips(t *testing.T) {
	pkg := loadPoE2Stream(t, "stash-sale-batch")
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	ptr := func(n string) *pointeraction.Package {
		p, e := pointeraction.Load(filepath.Join(root, n))
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	parts := loadCleanup(t)
	for _, fault := range []string{"ok", "maximum", "cancel", "lost", "close", "stale", "identity", "shop-drift", "unknown-arrival", "sale-drift", "extra-stamp", "swap", "audit-hole", "late-name"} {
		t.Run(fault, func(t *testing.T) {
			sizes := []int{1, 1, 1}
			if fault == "ok" {
				sizes = []int{6, 10, 6, 8}
			}
			if fault == "maximum" {
				sizes = []int{12, 12, 12, 12, 12, 12, 12, 12}
			}
			if fault == "late-name" || fault == "sale-drift" {
				sizes[1] = 2
			}
			total := 0
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			m := &saleTrips{fault: fault, cancel: cancel}
			for r, n := range sizes {
				total += n
				u := cleanupFixture(parts, "NORMAL", "ok", nil)
				u.bag[0] = 0
				u.clock = r * 3000
				if fault == "stale" && r == 1 {
					u.clock = 0
				}
				u.items = nil
				for i := 0; i < n; i++ {
					u.items = append(u.items, cleanupPiece{r + 1, i + 1, 1, 1, i, false})
				}
				v := &vendorUI{state: "UNKNOWN", clicker: ptr("vendor-click"), quick: ptr("vendor-quick-click")}
				v.clock = r * 3000
				if r == 1 && (fault == "swap" || fault == "audit-hole" || fault == "late-name") {
					v.fault = fault
				}
				m.worlds = append(m.worlds, &saleWorld{stash: u, shop: v, pages: map[int][]cleanupPiece{2: u.items}})
			}
			args := saleLoads(sizes...)
			if fault == "identity" {
				args["items"].([]any)[1].([]any)[0].(snapshotObject)["fingerprint"] = cleanupHash(999)
			}
			rep := &fixtureReporter{}
			out, e := (Runner{Sleep: immediateSleep}).Run(ctx, pkg, args, m, rep)
			counts := map[string]int{}
			for _, raw := range rep.payloads {
				var ev struct {
					Phase, Stage string
					RoundIndex   int
					Batch        struct{ RoundIndex, SaleIndex, ItemIndex, UnitIndex int }
				}
				if err := json.Unmarshal(raw, &ev); err != nil {
					t.Fatal(err)
				}
				if ev.Stage != "" && ev.RoundIndex != counts["HUD"]+1 {
					t.Fatal(string(raw))
				}
				if ev.Stage == "VERIFIED" {
					counts["HUD"]++
				}
				switch ev.Phase {
				case "QUICK_CLICK", "ITEM_VERIFIED", "SALE_PENDING", "SOLD":
					b := ev.Batch
					if b.RoundIndex != counts["HUD"]+1 || b.ItemIndex != b.SaleIndex || b.UnitIndex != 1 {
						t.Fatal(string(raw))
					}
					counts[ev.Phase]++
				}
			}
			if fault != "ok" && fault != "maximum" && fault != "audit-hole" {
				want := map[string]string{"cancel": "canceled", "lost": "lost sale response", "close": "lost HUD", "stale": "SALE_STALE_ROUND", "identity": "WITHDRAW_SOURCE_CHANGED",
					"shop-drift": "SALE_BAG_CHANGED", "unknown-arrival": "VENDOR_GRID_UNCERTAIN", "sale-drift": "VENDOR_BAG_DELTA",
					"extra-stamp": "VENDOR_GRID", "swap": "VENDOR_ITEM_CHANGED", "late-name": "VENDOR_ITEM_CHANGED"}[fault]
				sold, pending := 1, 1
				if fault == "lost" || fault == "close" || fault == "cancel" {
					pending = 2
				}
				if fault == "sale-drift" {
					pending += 2
				}
				if fault == "close" {
					sold = 2
				}
				if e == nil || !strings.Contains(e.Error(), want) || len(out) != 0 || m.opened != 2 || m.closed != 1 || m.sales != pending || counts["SOLD"] != sold || counts["SALE_PENDING"] != pending {
					t.Fatal(e, m.opened, m.closed, m.sales, counts)
				}
				return
			}
			var result struct {
				Rounds []struct {
					State string
					Sold  []struct {
						Batch struct{ RoundIndex, ItemIndex int }
					}
				}
			}
			if e != nil || json.Unmarshal(out, &result) != nil || m.closed != len(sizes) || len(result.Rounds) != len(sizes) || m.sales != total || counts["HUD"] != len(sizes) {
				t.Fatal(e, m.opened, m.closed, m.sales, counts)
			}
			for _, phase := range []string{"QUICK_CLICK", "ITEM_VERIFIED", "SALE_PENDING", "SOLD"} {
				if counts[phase] != total {
					t.Fatal(counts)
				}
			}
			if m.shopFrames != 2*len(sizes) {
				t.Fatalf("want one shop frame on arrival and one at the end of each trip, got %d", m.shopFrames)
			}
			for i, w := range m.worlds {
				if w.copies != sizes[i] || w.stash.grids != 3 || w.stash.bagReads != 3 {
					t.Fatalf("round %d: shop copies=%d, withdrawal sweeps=%d, items=%d", i+1, w.copies, w.stash.grids, sizes[i])
				}
			}
			for i, r := range result.Rounds {
				if r.State != "HUD" || len(r.Sold) != sizes[i] {
					t.Fatal(i, r)
				}
				for j, receipt := range r.Sold {
					if receipt.Batch.RoundIndex != i+1 || receipt.Batch.ItemIndex != j+1 {
						t.Fatal(receipt)
					}
				}
			}
		})
	}
}

func TestPoE2SaleTripsPreflight(t *testing.T) {
	pkg := loadPoE2Stream(t, "stash-sale-batch")
	for _, tc := range []struct{ name, want string }{
		{"duplicate", "SALE_SOURCE_OVERLAP"}, {"overlap", "SALE_SOURCE_OVERLAP"}, {"same-round", "SALE_SOURCE_OVERLAP"},
		{"bounds", "SALE_SOURCE_BOUNDS"}, {"capacity", "WITHDRAW_NO_SPACE"}, {"fragmented", "WITHDRAW_NO_SPACE"},
		{"blank", "SALE_SELECTION"}, {"approval", "schema"}, {"missing-origin", "schema"}, {"quantity", "schema"}, {"fingerprint", "schema"},
		{"empty", "schema"}, {"too-many", "schema"}, {"too-large", "schema"}, {"flat", "schema"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := saleLoads(1, 2)
			loads := args["items"].([]any)
			item := loads[1].([]any)[0].(snapshotObject)
			origin := item["origin"].(snapshotObject)
			switch tc.name {
			case "duplicate":
				origin["row"] = 1
			case "overlap":
				loads[0].([]any)[0].(snapshotObject)["origin"].(snapshotObject)["height"] = 2
			case "same-round":
				origin["width"] = 2
			case "bounds":
				origin["column"] = 24
				origin["width"] = 2
			case "capacity", "fragmented":
				// Seven 2x4 pieces occupy only 56 cells, but the seventh cannot fit.
				n := 7
				if tc.name == "capacity" {
					n = 8
				}
				loads[1] = saleLoad(3, n)
				for i, v := range loads[1].([]any) {
					v.(snapshotObject)["origin"] = snapshotObject{"row": 3, "column": 1 + 2*i, "width": 2, "height": 4}
				}
			case "blank":
				item["itemName"] = " "
			case "approval":
				delete(args, "confirmation")
			case "missing-origin":
				delete(item, "origin")
			case "quantity":
				item["quantity"] = 2
			case "fingerprint":
				delete(item, "fingerprint")
			case "empty":
				loads[1] = []any{}
			case "too-many":
				args = saleLoads(1, 1, 1, 1, 1, 1, 1, 1, 1)
			case "too-large":
				loads[1] = saleLoad(2, 13)
			case "flat":
				args["items"] = loads[0]
			}
			rep := &fixtureReporter{}
			out, e := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, args, &saleTrips{}, rep)
			if e == nil || !strings.Contains(e.Error(), tc.want) || len(out) > 0 || len(rep.payloads) != 0 {
				t.Fatal(e, rep.payloads)
			}
		})
	}
	if err := pkg.ValidateInput(saleLoads(12, 12, 12, 12, 12, 12, 12, 12)); err != nil {
		t.Fatal(err)
	}
}
