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

type merchantFlow struct {
	merchantUI
	panel                                  string
	scans, fullBands, gearCopies           int
	clicks, withdraw, apply, closes, signs int
}

func (f *merchantFlow) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	o := snapshotObject{"processId": 7, "capturedAt": f.stamp(), "source": "resident-wgc"}
	width := 2
	if f.height == 1 {
		width = 1
	}
	switch id {
	case "poe2/merchant-route", "poe2/merchant-space", "poe2/merchant-list":
		pkg, err := Load(filepath.Join(f.root, strings.TrimPrefix(id, "poe2/")))
		if err != nil {
			return nil, err
		}
		if in["mode"] == "PREVIEW" {
			return nil, fmt.Errorf("duplicate preview")
		}
		if in["mode"] == "APPLY" {
			f.apply++
		}
		return (Runner{Sleep: immediateSleep}).Run(ctx, pkg, in, f, &fixtureReporter{})
	case "poe2/observe-ui":
		o["panel"], o["inputMode"], o["selected"], o["tabCount"] = "HUD", "KEYBOARD", 1, 18
		if f.panel == "STASH" {
			o["panel"] = "STASH"
		}
		if f.panel == "SHOP" {
			o["panel"] = "INVENTORY"
		}
	case "poe2/merchant-state":
		switch in["mode"] {
		case "CLOSE":
			o["state"] = f.panel
		case "ROW":
			cells := strings.Fields("OCCUPIED OCCUPIED UNKNOWN EMPTY EMPTY EMPTY UNKNOWN UNKNOWN UNKNOWN UNKNOWN UNKNOWN UNKNOWN")
			if f.height == 1 {
				cells[3] = "UNKNOWN"
			}
			if f.fault == "no-space" {
				cells[3], cells[4], cells[5] = "UNKNOWN", "UNKNOWN", "UNKNOWN"
			}
			if f.height > 1 && in["row"] == int64(2) {
				cells[3] = "OCCUPIED"
			}
			o["cells"], o["state"] = cells, "SHOP"
		default:
			return f.merchantUI.Call(ctx, id, in)
		}
	case "poe2/merchant-sign":
		kind := in["kind"]
		if kind == "STASH_SCAN" || kind == "ANGE_SCAN" {
			f.scans++
			o["bands"] = []int{2}
			if in["band"] == int64(1) {
				o["bands"] = []int{3}
			}
			o["matched"], o["x"], o["y"] = false, 0, 0
			break
		}
		if kind == "DIALOGUE" || kind == "DIALOGUE_NEAR" {
			o["reason"], o["bounds"], o["candidates"] = "NO_MANAGE_ANCHOR", []int{1656, 980, 280, 148}, 0
			if kind == "DIALOGUE_NEAR" {
				o["bounds"] = []int{1696, 1060, 140, 60}
			}
			if f.panel == "DIALOGUE" && f.fault != "dialog" {
				o["reason"], o["candidates"] = "MATCH", 1
			}
			o["matched"], o["x"], o["y"] = f.panel == "DIALOGUE" && f.fault != "dialog", 1766, 1090
			break
		}
		f.fullBands++
		matched := in["band"] == int64(2) || f.fault == "duplicate" && in["band"] == int64(3)
		if matched {
			f.signs++
		}
		x, y := 880, 291
		if kind == "ANGE" {
			x, y = 1873, 982
		}
		if f.fault == "duplicate" || f.fault == "drift" {
			x += f.signs
		}
		o["matched"], o["x"], o["y"] = matched, x, y
	case "poe2/merchant-interact":
		pkg, err := pointeraction.Load(filepath.Join(f.root, "merchant-interact"))
		if err != nil {
			return nil, err
		}
		if err = pkg.ValidateInput(in); err != nil {
			return nil, err
		}
		f.clicks++
		switch in["x"] {
		case int64(660):
			f.panel = "STASH"
		case int64(1405):
			f.panel = "DIALOGUE"
		case int64(1325):
			f.panel = "SHOP"
		default:
			return nil, fmt.Errorf("bad point %v", in)
		}
	case "poe2/stash-move":
	case "poe2/select-stash-tab":
		o["panel"], o["selected"], o["layout"], o["tabCount"], o["inputMode"] = "STASH", 4, "NORMAL", 18, "KEYBOARD"
	case "poe2/inventory-grid", "poe2/backpack-audit":
		cells := make([]string, 60)
		for i := range cells {
			cells[i] = "EMPTY"
			if f.withdraw == 1 && f.commands == 0 && i/12 < f.height && i%12 < width {
				cells[i] = "OCCUPIED"
			}
		}
		if f.fault == "occupied" || f.fault == "late" && f.copies == 1 {
			cells[59] = "UNKNOWN"
		}
		o["cells"] = cells
		if id == "poe2/inventory-grid" {
			o["times"] = []string{f.stamp(), f.stamp(), f.stamp(), f.stamp(), f.stamp(), f.stamp()}
			break
		}
		o["verifiedAt"], o["result"], o["modifier"], o["unresolved"] = f.stamp(), "COMPLETE", "CTRL", []string{}
		o["items"] = []snapshotObject{{"inventoryRow": 1, "inventoryColumn": 1, "fingerprint": vendorDigest, "width": width, "height": f.height, "rarity": "稀有", "itemClass": "戒指"}}
		if f.fault == "partial" {
			o["result"] = "PARTIAL"
		}
	case "poe2/gear-copy":
		f.gearCopies++
		return f.merchantUI.Call(ctx, id, in)
	case "poe2/stash-withdraw":
		if in["requireEmptyAfter"] == nil {
			return nil, fmt.Errorf("missing empty check")
		}
		if f.fault == "occupied" {
			return nil, fmt.Errorf("WITHDRAW_BAG_NOT_EMPTY")
		}
		for _, n := range []any{in["expectedProcessId"], in["tabIndex"], in["tabCount"]} {
			if _, ok := n.(int64); !ok {
				return nil, fmt.Errorf("nonintegral %T", n)
			}
		}
		f.withdraw++
		if f.fault == "receipt" {
			return nil, fmt.Errorf("withdrawal uncertain")
		}
		o["verifiedAt"], o["verified"], o["result"], o["tabIndex"], o["tabCount"], o["layout"] = f.stamp(), 1, "VERIFIED", 4, 18, "NORMAL"
		o["items"] = []snapshotObject{{"inventoryRow": 1, "inventoryColumn": 1, "row": 2, "column": 3, "fingerprint": vendorDigest, "width": width, "height": f.height}}
	case "poe2/close-panel", "poe2/close-merchant":
		if id == "poe2/close-merchant" {
			f.closes++
			if f.fault == "close" {
				return nil, fmt.Errorf("close uncertain")
			}
		}
		f.panel = "HUD"
		o["panel"], o["inputMode"] = "HUD", "KEYBOARD"
	default:
		return f.merchantUI.Call(ctx, id, in)
	}
	return json.Marshal(o)
}

func TestMerchantSell(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, e := Load(filepath.Join(root, "merchant-sell"))
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		fault, want                              string
		clicks, withdraw, apply, commands, close int
	}{
		{"", "LISTED", 3, 1, 1, 4, 1}, {"sequence", "LISTED", 3, 1, 1, 4, 1}, {"small", "LISTED", 3, 1, 1, 4, 1}, {"duplicate", "MATCHES_2", 0, 0, 0, 0, 0}, {"drift", "ROUTE_CHANGED", 0, 0, 0, 0, 0}, {"occupied", "BAG_NOT_EMPTY", 1, 0, 0, 0, 0}, {"receipt", "withdrawal uncertain", 1, 1, 0, 0, 0}, {"dialog", "NO_DIALOGUE", 2, 1, 0, 0, 0}, {"partial", "SELL_SINGLE", 3, 1, 0, 0, 0}, {"no-space", "SPACE_FULL", 3, 1, 0, 0, 0}, {"lost", "lost receipt", 3, 1, 1, 4, 0}, {"late", "BAG_NOT_EMPTY", 3, 1, 1, 4, 0}, {"close", "close uncertain", 3, 1, 1, 4, 1},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			h, w := 3, 2
			if tc.fault == "small" {
				h, w = 1, 1
			}
			f := &merchantFlow{merchantUI: merchantUI{height: h, amount: 3, root: root, fault: tc.fault}, panel: "HUD"}
			in := snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "confirmation": "LIST_EXACT_STASH_ITEM", "price": snapshotObject{"amount": 3, "currency": "exalted"}, "item": snapshotObject{"layout": "NORMAL", "tabIndex": 4, "tabCount": 18, "row": 2, "column": 3, "width": w, "height": h, "fingerprint": vendorDigest}}
			if tc.fault == "sequence" {
				raw, _ := json.Marshal(in)
				in = nil
				if err := json.Unmarshal(raw, &in); err != nil {
					t.Fatal(err)
				}
			}
			reporter := &fixtureReporter{}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, f, reporter)
			if (err == nil) != (tc.want == "LISTED") || !strings.Contains(string(out)+fmt.Sprint(err), tc.want) || f.clicks != tc.clicks || f.withdraw != tc.withdraw || f.apply != tc.apply || f.commands != tc.commands || f.closes != tc.close {
				t.Fatalf("clicks=%d withdraw=%d apply=%d commands=%d closes=%d out=%s err=%v", f.clicks, f.withdraw, f.apply, f.commands, f.closes, out, err)
			}
			if err == nil && (f.scans != 4 || f.fullBands != 6 || f.gearCopies != 1 || f.copies != 1) {
				t.Fatal("unexpected scan/copy count", f.scans, f.fullBands, f.gearCopies, f.copies)
			}
			if err == nil && !strings.Contains(string(out), `"column":5`) {
				t.Fatal("wrong placement", string(out))
			}
			if tc.fault == "close" || tc.fault == "late" {
				var found bool
				for _, p := range reporter.payloads {
					if strings.Contains(string(p), "LISTED") {
						found = true
					}
				}
				if !found {
					t.Fatal("lost verified listing")
				}
			}
		})
	}
}

type manageFlow struct {
	merchantFlow
	wide, near int
}

func (u *manageFlow) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	switch id {
	case "poe2/merchant-sign":
		reason, x, y := "MATCH", 1726, 1107
		switch in["kind"] {
		case "DIALOGUE_NEAR":
			u.near++
			reason = "EDGE"
			if u.fault == "near" {
				reason, x, y = "MATCH", 1766, 1090
			}
		case "DIALOGUE":
			u.wide++
			switch u.fault {
			case "missing":
				reason = "NO_MANAGE_ANCHOR"
			case "ambiguous":
				reason = "AMBIGUOUS"
			case "drift":
				x += u.wide
			}
		default:
			return nil, fmt.Errorf("unexpected world search")
		}
		return json.Marshal(snapshotObject{"processId": 7, "source": "resident-wgc", "capturedAt": u.stamp(), "matched": reason == "MATCH", "x": x, "y": y, "reason": reason, "candidates": 1, "bounds": []int{1656, 980, 280, 148}})
	case "poe2/merchant-interact":
		pkg, e := pointeraction.Load(filepath.Join(u.root, "merchant-interact"))
		if e != nil {
			return nil, e
		}
		if e = pkg.ValidateInput(in); e != nil {
			return nil, e
		}
		x, y := int64(1295), int64(830)
		if u.fault == "near" {
			x, y = 1325, 818
		}
		if in["x"] != x || in["y"] != y {
			return nil, fmt.Errorf("wrong dialogue target %v", in)
		}
		u.clicks++
		if u.fault != "no-shop" {
			u.panel = "SHOP"
		}
		return json.RawMessage("{}"), nil
	case "poe2/observe-ui", "poe2/merchant-state":
		return u.merchantFlow.Call(ctx, id, in)
	}
	return nil, fmt.Errorf("unexpected action %s", id)
}

func TestMerchantManage(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, e := Load(filepath.Join(root, "merchant-route"))
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		fault, want        string
		near, wide, clicks int
	}{
		{"near", "MANAGE", 2, 0, 1}, {"expanded", "MANAGE", 1, 2, 1}, {"missing", "NO_DIALOGUE_NO_MANAGE_ANCHOR", 1, 1, 0}, {"ambiguous", "DIALOGUE_AMBIGUOUS", 1, 1, 0}, {"drift", "ROUTE_CHANGED", 1, 2, 0}, {"no-shop", "NO_SHOP", 1, 2, 1},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			u := &manageFlow{merchantFlow: merchantFlow{merchantUI: merchantUI{root: root, fault: tc.fault}, panel: "DIALOGUE"}}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": 7, "mode": "MANAGE"}, u, &fixtureReporter{})
			if (err == nil) != (tc.want == "MANAGE") || !strings.Contains(string(out)+fmt.Sprint(err), tc.want) || u.near != tc.near || u.wide != tc.wide || u.clicks != tc.clicks {
				t.Fatal(u.near, u.wide, u.clicks, string(out), err)
			}
		})
	}
}
