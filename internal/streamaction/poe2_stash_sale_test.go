package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/pointeraction"
)

type saleWorld struct {
	pages                                           map[int][]cleanupPiece
	children                                        []string
	uiReads, copies                                 int
	tab                                             int
	stash                                           *cleanupUI
	shop                                            *vendorUI
	closed                                          bool
	gridLag, hudLag, labelLag, stashLag, staleStash bool
	escapes                                         int
}

func (w *saleWorld) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	switch id {
	case "poe2/open-stash", "poe2/select-stash-tab", "poe2/close-panel", "poe2/vendor-trade":
		path, err := filepath.Abs(filepath.Join("../../Rules/PathOfExileSteam.exe/Actions", strings.TrimPrefix(id, "poe2/")))
		if err != nil {
			return nil, err
		}
		pkg, err := Load(path)
		if err != nil {
			return nil, err
		}
		w.children = append(w.children, id)
		return (Runner{Sleep: immediateSleep}).Run(ctx, pkg, in, w, &fixtureReporter{})
	}
	if !w.closed {
		if w.tab == 0 {
			w.tab = 2
		}
		switch id {
		case "poe2/snapshot-panel", "poe2/observe-ui":
			stamp := w.stash.stamp()
			w.uiReads++
			if w.shop.fault == "stale-page" && w.uiReads == 2 {
				stamp = "1970-01-01T00:00:00Z"
			}
			out := snapshotObject{"panel": "STASH", "section": 0, "selected": w.tab, "tabCount": 5, "layout": "NORMAL", "processId": 7, "capturedAt": stamp, "inputMode": "KEYBOARD"}
			if id == "poe2/observe-ui" {
				out["source"] = "resident-wgc"
			}
			return json.Marshal(out)
		case "poe2/snapshot-key":
			if in["key"] == "RIGHT" || in["key"] == "LEFT" {
				if in["key"] == "RIGHT" {
					w.tab++
				} else {
					w.tab--
				}
				if w.pages != nil {
					w.stash.items = w.pages[w.tab]
				}
				return json.Marshal(snapshotObject{})
			}
			if in["key"] != "ESCAPE" {
				panic("unexpected key")
			}
			w.escapes++
			w.closed = true
			return json.Marshal(snapshotObject{})
		default:
			if w.shop.fault == "slow-withdraw" && w.stash.clicks == 1 {
				if id == "poe2/stash-grid" && !w.stashLag {
					w.stashLag = true
					w.stash.items[0].gone = false
					defer func() { w.stash.items[0].gone = true }()
				}
				if id == "poe2/inventory-grid" && !w.staleStash {
					w.staleStash = true
					w.stash.bag[0] = 0
					defer func() { w.stash.bag[0] = 1 }()
				}
			}
			return w.stash.Call(ctx, id, in)
		}
	}
	if id == "poe2/vendor-gold" || strings.HasPrefix(id, "poe2/vendor-price") {
		panic("unexpected amount OCR")
	}
	if w.pages != nil && id == "poe2/vendor-quick-click" {
		if err := w.shop.quick.ValidateInput(in); err != nil {
			return nil, err
		}
		// The game placed the three items in non-monotonic order.
		slots := []int{2, 0, 1}
		if w.shop.sales >= len(slots) {
			return nil, fmt.Errorf("replayed sale")
		}
		slot := slots[w.shop.sales]
		if w.stash.bag[slot] == 0 || in["x"] != int64(1731+70*slot) || in["y"] != int64(823) {
			return nil, fmt.Errorf("unexpected target %v", in)
		}
		w.shop.sales++
		w.stash.bag[slot] = 0
		if w.shop.fault == "lost-second" && w.shop.sales == 2 {
			return nil, fmt.Errorf("lost after second sale input")
		}
		return json.Marshal(snapshotObject{})
	}
	if id == "poe2/gear-copy" {
		hash := cleanupHash(1)
		if w.pages != nil {
			hash = cleanupHash(w.stash.bag[(in["x"].(int64)-1731)/70])
		}
		w.copies++
		name := "同名測試"
		if w.shop.fault == "late-name" && w.copies > 1 {
			name = "其他名稱"
		}
		if w.shop.fault == "swap" {
			hash = cleanupHash(2)
		}
		return json.Marshal(snapshotObject{"status": "FRESH", "fingerprint": hash, "fields": []string{"手套", "稀有", name}, "sections": [][]string{{},
			{"物品等級: 15"}}})
	}
	if id == "poe2/locate-text" && in["region"] == "NAMEPLATES" && w.shop.sales == 1 && (w.shop.fault == "no-label" || (w.shop.fault == "late-label" && !w.labelLag)) {
		w.labelLag = true
		return json.Marshal(snapshotObject{"processId": 7, "capturedAt": w.shop.stamp(), "source": "PP-OCRv6/DirectML", "region": "NAMEPLATES", "matches": []snapshotObject{{"target": "多里亞尼", "state": "MISSING"}}})
	}
	if id == "poe2/observe-ui" && w.shop.fault == "slow-hud" && !w.hudLag {
		w.hudLag = true
		return json.Marshal(snapshotObject{"panel": "STASH", "processId": 7, "inputMode": "KEYBOARD", "capturedAt": w.stash.stamp()})
	}
	if id == "poe2/stash-footprint" && (w.shop.fault == "audit-hole" || (in["column"] == int64(4) && w.shop.fault == "unresolved-other")) {
		return json.Marshal(snapshotObject{"processId": 7, "capturedAt": w.shop.stamp(), "width": 0, "height": 0})
	}
	r, err := w.shop.Call(ctx, id, in)
	if err == nil && (id == "poe2/inventory-grid" || id == "poe2/observe-vendor") {
		var out snapshotObject
		if err := json.Unmarshal(r, &out); err != nil {
			return nil, err
		}
		if id == "poe2/inventory-grid" {
			cells := out["cells"].([]any)
			if w.pages != nil {
				for i, j := range w.stash.bag {
					cells[i] = "EMPTY"
					if j != 0 {
						cells[i] = "OCCUPIED"
					}
				}
			}
			if w.shop.fault == "covered-other" || w.shop.fault == "unresolved-other" || (w.shop.fault == "changed-other" && w.shop.sales == 0) {
				cells[3] = "UNKNOWN"
			}
			if w.shop.sales == 1 && !w.gridLag && w.shop.fault == "slow-sale" {
				cells[0] = "OCCUPIED"
				w.gridLag = true
			}
		}
		return json.Marshal(out)
	}
	if id == "poe2/observe-ui" && err == nil {
		var out snapshotObject
		if err := json.Unmarshal(r, &out); err != nil {
			return nil, err
		}
		out["titleAt"] = out["capturedAt"]
		out["selected"], out["tabCount"], out["layout"], out["section"] = 0, 0, "NONE", 0
		if w.shop.fault == "stale-shop" && len(w.children) == 3 {
			out["titleAt"] = "1970-01-01T00:00:00Z"
		}
		return json.Marshal(out)
	}
	return r, err
}

func TestPoE2StashSale(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(root, "stash-sale"))
	if err != nil {
		t.Fatal(err)
	}
	ptr := func(n string) *pointeraction.Package {
		p, e := pointeraction.Load(filepath.Join(root, n))
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	parts := loadCleanup(t)
	for _, tc := range []struct {
		fault           string
		withdraw, sales int
		want            string
	}{
		{"", 1, 1, ""},
		{"later-page", 1, 1, ""},
		{"expired-page", 0, 0, "WITHDRAW_DEADLINE"},
		{"slow-withdraw", 1, 0, "WITHDRAW_STASH_DELTA"},
		{"slow-hud", 1, 1, ""},
		{"slow-sale", 1, 1, "VENDOR_BAG_DELTA expected>observed=R1C1:E>O"},
		{"late-label", 1, 1, ""},
		{"no-label", 1, 1, "VENDOR_HUD_LABEL_MISSING"},
		{"covered-other", 1, 1, ""},
		{"unresolved-other", 1, 0, "VENDOR_GRID_UNCERTAIN"},
		{"changed-other", 1, 1, "VENDOR_BAG_DELTA"},
		{"exact", 1, 1, ""},
		{"exact-name-mismatch", 0, 0, "reason=NAME"},
		{"later-name-mismatch", 0, 0, "phase=PREFLIGHT tab=3 origin=R2C2 reason=NAME"},
		{"name-drift", 0, 0, "phase=CHECK_SOURCE tab=2 origin=R2C2 reason=NAME"},
		{"long-name", 0, 0, "schema"},
		{"extent", 0, 0, "WITHDRAW_SOURCE_CHANGED phase=PREFLIGHT tab=2 origin=R2C2 reason=FOOTPRINT issue=NO_HIGHLIGHT"},
		{"short", 0, 0, "SALE_CAPACITY"},
		{"missing-origin", 0, 0, "SALE_ORIGIN"},
		{"approval", 0, 0, "schema"},
		{"disable-evidence", 0, 0, "schema"},
		{"swap", 1, 0, "SALE_TARGET_CHANGED origin=R1C1 expected=1x1 reason=FINGERPRINT"},
		{"audit-hole", 1, 0, "SALE_TARGET_CHANGED origin=R1C1 expected=1x1 reason=SHAPE"},
		{"late-name", 1, 0, "VENDOR_ITEM_CHANGED"},
		{"stale-page", 0, 0, "WITHDRAW_STALE_FRAME"},
		{"stale-shop", 1, 0, "VENDOR_STALE"},
		{"lost", 1, 1, "lost contact"},
		{"bag", 1, 1, "VENDOR_BAG_DELTA"},
		{"extra", 1, 1, "VENDOR_BAG_DELTA"},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			stash := cleanupFixture(parts, "NORMAL", "ok", nil)
			stash.bag[0] = 0
			stash.items = []cleanupPiece{{2, 2, 1, 1, 0, false}}
			v := &vendorUI{state: "UNKNOWN", fault: tc.fault, clicker: ptr("vendor-click"), quick: ptr("vendor-quick-click")}
			w := &saleWorld{stash: stash, shop: v}
			args := snapshotObject{"expectedProcessId": 7, "confirmation": "SELL_SELECTED_FOR_GOLD", "modifier": "WIN_AS_CTRL", "items": []any{snapshotObject{"tabIndex": 2, "itemName": "同名測試", "quantity": 1, "fingerprint": cleanupHash(1)}}}
			if tc.fault == "short" || tc.fault == "missing-origin" {
				args["requireFullBag"] = true
			}
			if tc.fault == "extent" {
				stash.fault = "extent"
			}
			if tc.fault == "exact-name-mismatch" || tc.fault == "long-name" {
				name := "另一個物品"
				if tc.fault == "long-name" {
					name = strings.Repeat("甲", 81)
				}
				args["items"].([]any)[0].(snapshotObject)["itemName"] = name
			}
			if tc.fault == "later-name-mismatch" {
				args["items"] = append(args["items"].([]any), snapshotObject{
					"itemName": "其他名稱", "quantity": 1, "fingerprint": cleanupHash(1), "tabIndex": 3,
					"origin": snapshotObject{"row": 2, "column": 2, "width": 1, "height": 1},
				})
			}
			if tc.fault == "name-drift" {
				stash.fault = "name-drift"
			}
			if tc.fault == "name-drift" || tc.fault == "exact-name-mismatch" || tc.fault == "exact" || tc.fault == "short" || tc.fault == "extent" {
				args["items"].([]any)[0].(snapshotObject)["origin"] = snapshotObject{"row": 2, "column": 2, "width": 1, "height": 1}
			}
			if tc.fault == "disable-evidence" {
				args["requireBatchEvidence"] = false
			}
			if tc.fault == "approval" {
				delete(args, "confirmation")
			}
			rep := &fixtureReporter{}
			runner := Runner{Sleep: immediateSleep}
			if tc.fault == "later-page" || tc.fault == "expired-page" {
				calls := 0
				runner.Now = func() time.Time {
					calls++
					if calls == 1 || (tc.fault == "expired-page" && calls == 2) {
						return time.Unix(0, 0)
					}
					return time.Unix(301, 0)
				}
			}
			out, err := runner.Run(context.Background(), pkg, args, w, rep)
			if tc.want == "" {
				if err != nil || !strings.Contains(string(out), "\"HUD\"") || v.state != "UNKNOWN" {
					t.Fatal(err, string(out))
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatal(tc.want, err)
			}
			pending, sold := 0, 0
			for _, raw := range rep.payloads {
				var event struct{ Phase string }
				if err := json.Unmarshal(raw, &event); err != nil {
					t.Fatal(err)
				}
				switch event.Phase {
				case "SALE_PENDING":
					pending++
				case "SOLD":
					sold++
				}
			}
			if pending != v.sales || (sold == 1) != (tc.want == "" || tc.fault == "no-label") || sold > 1 {
				t.Fatalf("pending=%d sold=%d clicks=%d", pending, sold, v.sales)
			}
			if tc.fault == "" && strings.Join(w.children, ",") != "poe2/open-stash,poe2/close-panel,poe2/vendor-trade,poe2/vendor-trade" {
				t.Fatal("expected real navigation children", w.children)
			}
			if w.escapes > 1 {
				t.Fatal("replayed close")
			}
			if stash.clicks != tc.withdraw || v.sales != tc.sales {
				t.Fatal(stash.clicks, v.sales)
			}
		})
	}
}

func TestPoE2BatchCorrelation(t *testing.T) {
	pkg := loadPoE2Stream(t, "stash-sale")
	parts := loadCleanup(t)
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	ptr := func(name string) *pointeraction.Package {
		p, err := pointeraction.Load(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, fault := range []string{"regrouped", "quantity", "lost-second"} {
		t.Run(fault, func(t *testing.T) {
			stash := cleanupFixture(parts, "NORMAL", "ok", nil)
			stash.bag[0] = 0
			pages := map[int][]cleanupPiece{
				2: {{2, 2, 1, 1, 2, false}, {2, 5, 1, 1, 0, false}},
				3: {{3, 4, 1, 1, 1, false}},
			}
			stash.items = pages[2]
			v := &vendorUI{state: "UNKNOWN", fault: fault, clicker: ptr("vendor-click"), quick: ptr("vendor-quick-click")}
			w := &saleWorld{stash: stash, shop: v, pages: pages}
			entry := func(tab, number int) snapshotObject {
				p := pages[tab][number-1]
				return snapshotObject{"tabIndex": tab, "quantity": 1, "itemName": "同名測試", "fingerprint": cleanupHash(number),
					"origin": snapshotObject{"row": p.row, "column": p.col, "width": 1, "height": 1}}
			}
			items := []any{entry(2, 1), entry(3, 1), entry(2, 2)}
			indexes := []int{1, 3, 2}
			units := []int{1, 1, 1}
			if fault == "quantity" {
				items = []any{snapshotObject{"tabIndex": 2, "quantity": 2, "itemName": "同名測試"}, entry(3, 1)}
				indexes[1], units[1] = 1, 2
			}
			args := snapshotObject{"expectedProcessId": 7, "confirmation": "SELL_SELECTED_FOR_GOLD", "modifier": "WIN_AS_CTRL", "items": items, "requireBatchEvidence": true}
			rep := &fixtureReporter{}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, args, w, rep)
			lost := fault == "lost-second"
			if (err != nil) != lost || lost && !strings.Contains(err.Error(), "lost after second") || stash.clicks != 3 {
				t.Fatalf("err=%v withdrawals=%d sales=%d", err, stash.clicks, v.sales)
			}
			expected := func(i int, delivered bool) map[string]int {
				o := map[string]int{"itemIndex": indexes[i], "unitIndex": units[i], "saleIndex": i + 1, "tabIndex": []int{2, 2, 3}[i],
					"sourceRow": []int{2, 2, 3}[i], "sourceColumn": []int{2, 5, 4}[i]}
				if delivered {
					o["inventoryRow"] = 1
					o["inventoryColumn"] = []int{3, 1, 2}[i]
				}
				return o
			}
			counts := map[string]int{}
			for _, raw := range rep.payloads {
				var e struct {
					Phase string
					Batch map[string]int
				}
				if err := json.Unmarshal(raw, &e); err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(raw), "同名測試") || strings.Contains(string(raw), "fingerprint") || strings.Contains(string(raw), `"price"`) || strings.Contains(string(raw), `"gold"`) {
					t.Fatalf("private or unobserved fields in %s", raw)
				}
				switch e.Phase {
				case "QUICK_CLICK", "ITEM_VERIFIED", "SALE_PENDING", "SOLD":
					i := counts[e.Phase]
					if i >= 3 || !reflect.DeepEqual(e.Batch, expected(i, e.Phase != "QUICK_CLICK")) {
						t.Fatalf("unexpected %s #%d context: %s", e.Phase, i+1, raw)
					}
					counts[e.Phase]++
				}
			}
			wantPending, wantSold := 3, 3
			if lost {
				wantPending, wantSold = 2, 0
			}
			if counts["QUICK_CLICK"] != 3 || counts["ITEM_VERIFIED"] != 3 || counts["SALE_PENDING"] != wantPending || counts["SOLD"] != wantSold || v.sales != wantPending {
				t.Fatal("unexpected event counts", counts, v.sales)
			}
			if lost {
				if len(out) != 0 || w.stash.bag[1] == 0 {
					t.Fatal("lost click was replayed or a later item was sold")
				}
				return
			}
			var result struct {
				Sold []struct{ Batch map[string]int }
			}
			if json.Unmarshal(out, &result) != nil || len(result.Sold) != 3 {
				t.Fatal(string(out))
			}
			for i, r := range result.Sold {
				if !reflect.DeepEqual(r.Batch, expected(i, true)) {
					t.Fatal("receipt mismatch", i, r)
				}
			}
		})
	}
}

func TestPoE2SaleEvidenceSchemas(t *testing.T) {
	batch := loadPoE2Stream(t, "stash-sale")
	single := loadPoE2Stream(t, "vendor-sale")
	trade := loadPoE2Stream(t, "vendor-trade")
	closeAlias := loadPoE2Stream(t, "close-vendor")
	event := func(kind, phase string, extra snapshotObject) snapshotObject {
		p := snapshotObject{"phase": phase, "capturedAt": "2026-01-01T00:00:00Z"}
		for k, v := range extra {
			p[k] = v
		}
		return snapshotObject{"type": "action.poe2." + kind, "payload": p}
	}
	for name, pkg := range map[string]*Package{"vendor-trade": trade, "close-vendor": closeAlias} {
		if pkg.ValidateEvent(event(name, "VERIFIED", nil)) != nil || pkg.ValidateEvent(event(name, "VERIFIED", snapshotObject{"gold": 0, "price": 0})) == nil {
			t.Fatal("shop verification must not claim an amount", name)
		}
	}
	id := snapshotObject{"saleIndex": 1, "itemIndex": 1, "unitIndex": 1, "tabIndex": 1, "sourceRow": 1, "sourceColumn": 1, "inventoryRow": 1, "inventoryColumn": 1}
	for _, phase := range []string{"SALE_PENDING", "SOLD"} {
		e := event("vendor-sale", phase, snapshotObject{"batch": id})
		if batch.ValidateEvent(e) != nil || single.ValidateEvent(e) == nil || batch.ValidateEvent(event("vendor-sale", phase, nil)) == nil {
			t.Fatal("invalid batch vs standalone identity contract", phase)
		}
		for _, key := range []string{"saleIndex", "itemIndex", "unitIndex", "sourceRow", "sourceColumn", "tabIndex", "inventoryRow", "inventoryColumn"} {
			delete(id, key)
			if batch.ValidateEvent(e) == nil {
				t.Fatal("missing field accepted", key)
			}
			id[key] = 1
		}
		id["fingerprint"] = vendorDigest
		if batch.ValidateEvent(e) == nil {
			t.Fatal("leaked fingerprint")
		}
		delete(id, "fingerprint")
	}
}
