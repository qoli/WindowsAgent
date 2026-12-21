package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

type batchWorld struct {
	*saleWorld
	lost  int
	drift bool
}

func (w *batchWorld) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if id == "poe2/vendor-trade" || id == "poe2/close-panel" || id == "poe2/vendor-quick-click" {
		return nil, fmt.Errorf("unexpected %s", id)
	}
	if w.drift && id == "poe2/inventory-grid" && w.tab == 3 && w.stash.clicks == 2 {
		w.stash.bag[2] = 0
	}
	r, e := w.saleWorld.Call(ctx, id, in)
	if w.stash.layout == "QUAD" && (id == "poe2/snapshot-panel" || id == "poe2/open-stash") && e == nil {
		var panel snapshotObject
		if err := json.Unmarshal(r, &panel); err != nil {
			return nil, err
		}
		if id == "poe2/open-stash" {
			panel["opened"].(map[string]any)["layout"] = "QUAD"
		} else {
			panel["layout"] = "QUAD"
		}
		return json.Marshal(panel)
	}
	if id == "poe2/withdraw-item" && w.stash.clicks == w.lost {
		return nil, fmt.Errorf("lost click")
	}
	return r, e
}

func TestWithdrawBatch(t *testing.T) {
	pkg := loadPoE2Stream(t, "stash-withdraw-batch")
	parts := loadCleanup(t)
	for _, tc := range []struct {
		fault            string
		clicks, verified int
		ok               bool
	}{
		{"quad", 1, 1, true}, {"nested", 1, 1, true}, {"drift", 2, 2, false},
		{"single", 1, 1, true}, {"group", 3, 3, true}, {"quantity", 3, 3, true}, {"later", 0, 0, false}, {"overlap", 0, 0, false}, {"lost", 2, 1, false}, {"tabs", 0, 0, false}, {"approval", 0, 0, false}, {"limit", 0, 0, false}, {"full", 0, 0, false},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			layout := "NORMAL"
			if tc.fault == "quad" {
				layout = "QUAD"
			}
			stash := cleanupFixture(parts, layout, "ok", nil)
			stash.bag[0] = 0
			pages := map[int][]cleanupPiece{2: {{2, 2, 1, 1, 2, false}, {2, 5, 1, 1, 0, false}}, 3: {{3, 4, 1, 1, 1, false}}}
			stash.items = pages[2]
			w := &batchWorld{saleWorld: &saleWorld{stash: stash, shop: &vendorUI{}, pages: pages}}
			entry := func(tab, n int) snapshotObject {
				p := pages[tab][n-1]
				return snapshotObject{"tabIndex": tab, "row": p.row, "column": p.col, "width": 1, "height": 1, "fingerprint": cleanupHash(n)}
			}
			exact := entry(3, 1)
			items := []any{entry(2, 1), exact, entry(2, 2)}
			args := snapshotObject{"expectedProcessId": 7, "modifier": "WIN_AS_CTRL", "confirmation": "WITHDRAW_TO_BACKPACK_ONLY", "tabCount": 5}
			switch tc.fault {
			case "nested":
				items = []any{snapshotObject{"tabIndex": 2, "itemName": "同名測試", "quantity": 1, "origin": snapshotObject{"row": 2, "column": 2, "width": 1, "height": 1}, "fingerprint": cleanupHash(1)}}
			case "drift":
				w.drift = true
			case "single", "quad":
				items = items[:1]
			case "later":
				exact["fingerprint"] = cleanupHash(2)
			case "quantity":
				items = []any{snapshotObject{"itemName": "同名測試", "quantity": 2, "tabIndex": 2}, exact}
			case "overlap":
				items[2] = items[0]
			case "lost":
				w.lost = 2
			case "tabs":
				args["tabCount"] = 4
			case "approval":
				args["confirmation"] = "SELL_SELECTED_FOR_GOLD"
			case "limit":
				items[0] = snapshotObject{"itemName": "同名測試", "quantity": 12, "tabIndex": 2}
			case "full":
				for i := 2; i < 60; i++ {
					stash.bag[i] = 1
				}
			}
			args["items"] = items
			rep := &fixtureReporter{}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, args, w, rep)
			reasons := map[string]string{"full": "WITHDRAW_NO_SPACE", "later": "reason=FINGERPRINT", "lost": "lost click", "overlap": "WITHDRAW_FOOTPRINT_CONFLICT", "tabs": "BATCH_STASH_CHANGED", "limit": "WITHDRAW_BATCH_SIZE", "drift": "WITHDRAW_BOARD_CHANGED"}
			if want := reasons[tc.fault]; want != "" && !strings.Contains(fmt.Sprint(err), want) {
				t.Fatal(want, err)
			}
			if tc.fault == "group" && stash.copies != 9 {
				t.Fatalf("expected preflight, source and destination once each per unit, got %d copies", stash.copies)
			}
			verified, intents := 0, 0
			for _, raw := range rep.payloads {
				var ev struct {
					Phase string
					Batch struct{ TransferIndex, ItemIndex, UnitIndex int }
				}
				if json.Unmarshal(raw, &ev) != nil {
					t.Fatal(string(raw))
				}
				if ev.Phase == "QUICK_CLICK" {
					intents++
				}
				if ev.Phase == "ITEM_VERIFIED" {
					verified++
					if ev.Batch.TransferIndex != verified {
						t.Fatal(string(raw))
					}
				}
			}
			if (err == nil) != tc.ok || stash.clicks != tc.clicks || verified != tc.verified || intents != tc.clicks || w.closed || w.escapes != 0 {
				t.Fatalf("clicks %d verified %d intents %d err %v %s", stash.clicks, verified, intents, err, out)
			}
			if tc.ok {
				var got struct {
					Selected, Verified int
					Panel              string
					Items              []struct {
						Batch struct{ ItemIndex, UnitIndex int }
					}
				}
				if json.Unmarshal(out, &got) != nil || got.Selected != w.tab || got.Panel != "STASH" || got.Verified != tc.verified || len(got.Items) != tc.verified {
					t.Fatal(string(out))
				}
				if tc.fault == "group" && (got.Items[1].Batch.ItemIndex != 3 || got.Items[2].Batch.ItemIndex != 2) {
					t.Fatal(string(out))
				}
				if tc.fault == "quantity" && got.Items[1].Batch.UnitIndex != 2 {
					t.Fatal(string(out))
				}
			}
		})
	}
}
