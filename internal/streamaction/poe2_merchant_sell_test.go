package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/pointeraction"
)

func retainedBag() []string {
	cells := make([]string, 60)
	for i := range cells {
		cells[i] = "EMPTY"
		if i >= 48 && i < 52 {
			cells[i] = "OCCUPIED"
		}
	}
	return cells
}

type merchantFlow struct {
	preserve bool
	drift    string
	merchantUI
	panel                                  string
	returning                              bool
	splitReads                             int
	hudChecks, guards, selects, shopReads  int
	scans, fullBands, gearCopies           int
	clicks, withdraw, apply, closes, signs int
}

func (f *merchantFlow) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	o := snapshotObject{"processId": 7, "capturedAt": f.stamp(), "source": "resident-wgc"}
	width := 2
	if f.height == 1 && !strings.Contains(f.fault, "belt") {
		width = 1
	}
	switch id {
	case "poe2/merchant-space", "poe2/merchant-review", "poe2/merchant-copy", "poe2/return-item-click":
		return nil, fmt.Errorf("unexpected manual placement or readback: %s", id)
	case "poe2/merchant-quick-click":
		pkg, e := pointeraction.Load(filepath.Join(f.root, "merchant-quick-click"))
		if e != nil {
			return nil, e
		}
		if e = pkg.ValidateInput(in); e != nil {
			return nil, e
		}
		if f.commands != 0 || f.gearCopies != 1 {
			return nil, fmt.Errorf("unexpected quick click")
		}
		f.commands = 2 // replaces the two manual placement commands in merchantUI
		if f.fault == "quick-lost" {
			return nil, fmt.Errorf("quick receipt lost")
		}
		o["ctrlVerified"], o["released"], o["modifier"], o["screenX"], o["screenY"] = true, true, in["modifier"], in["x"], in["y"]
	case "poe2/merchant-route", "poe2/merchant-list":
		pkg, err := Load(filepath.Join(f.root, strings.TrimPrefix(id, "poe2/")))
		if err != nil {
			return nil, err
		}
		if in["mode"] == "PREVIEW" {
			return nil, fmt.Errorf("duplicate preview")
		}
		if in["mode"] == "QUICK" {
			f.apply++
		}
		return (Runner{Sleep: immediateSleep}).Run(ctx, pkg, in, f, &fixtureReporter{})
	case "poe2/observe-ui":
		o["panel"], o["inputMode"], o["selected"], o["tabCount"] = "HUD", "KEYBOARD", 1, 18
		if f.panel == "STASH" {
			o["panel"], o["layout"] = "STASH", "NORMAL"
			if f.returning && f.splitReads == 0 {
				f.splitReads++
				o["panel"], o["titleAt"], o["capturedAt"] = "INVENTORY", o["capturedAt"], f.stamp()
				break
			}
			if f.fault == "same" || f.fault == "wrong-layout" || f.fault == "roundtrip" {
				o["selected"], o["layout"] = 4, "QUAD"
			}
		}
		if f.panel == "SHOP" {
			o["panel"] = "INVENTORY"
		}
	case "poe2/merchant-state":
		switch in["mode"] {
		case "CONTEXT":
			o["state"], o["panel"], o["inputMode"] = f.panel, f.panel, "KEYBOARD"
			if f.panel == "SHOP" {
				o["panel"] = "INVENTORY"
				if f.fault == "rail" {
					o["panel"] = "UNKNOWN"
				}
			}
			if f.panel == "HUD" {
				f.hudChecks++
				if f.hudChecks%2 == 0 {
					f.guards++
				}
				if f.fault == "old-title" && f.hudChecks == 2 {
					o["capturedAt"] = "1970-01-01T00:00:00Z"
				}
				if f.fault == "overlay" {
					o["state"] = "UNKNOWN"
				}
			}
			if f.panel == "SHOP" {
				f.shopReads++
				if f.fault == "delayed" && f.shopReads < 3 || f.fault == "stuck" {
					o["state"] = "UNKNOWN"
				}
			}
		case "PAGE":
			o["state"] = f.panel
			if f.fault == "still-editor" && f.commands == 4 {
				o["state"] = "UNKNOWN"
			}
		case "QUICK_NUMBER":
			if f.commands != 4 || in["editorY"] != int64(701) {
				return nil, fmt.Errorf("unexpected numeric observation %v", in)
			}
			o["state"], o["digits"] = "LEN2", "10"
			if f.fault == "wrong-price-bow" {
				o["digits"] = "11"
			}
		case "QUICK_EDITOR":
			if f.commands == 2 {
				o["state"] = "FOCUSED"
			} else if f.amount == 10 {
				o["state"] = "ONE"
			} else {
				o["state"] = []string{"", "ONE", "TWO", "THREE"}[f.amount]
			}
			if f.fault == "no-space" {
				o["state"] = "UNKNOWN"
			}
			if f.fault == "price" && f.commands == 3 {
				o["state"] = "TWO"
			}
		case "ROW", "SHOP", "EDITOR_BAG":
			return nil, fmt.Errorf("unexpected colour scan %v", in)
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
				if kind == "ANGE_SCAN" && f.fault == "far-right" {
					o["bands"] = []int{13}
				}
			}
			o["matched"], o["x"], o["y"] = false, 0, 0
			break
		}
		if kind == "DIALOGUE" || kind == "DIALOGUE_NEAR" {
			o["reason"], o["bounds"], o["candidates"] = "NO_MANAGE_ANCHOR", []int{1656, 984, 352, 124}, 0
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
		if kind == "ANGE" && f.fault == "far-right" {
			matched = in["band"] == int64(13)
		}
		if matched {
			f.signs++
		}
		x, y := 880, 291
		if kind == "ANGE" {
			x, y = 1873, 982
			if f.fault == "far-right" {
				x, y = 2140, 1083
			}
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
		case int64(1605):
			if f.fault != "far-right" || in["y"] != int64(812) {
				return nil, fmt.Errorf("wrong right label %v", in)
			}
			f.panel = "DIALOGUE"
		case int64(1405):
			f.panel = "DIALOGUE"
		case int64(1325):
			f.panel = "SHOP"
		default:
			return nil, fmt.Errorf("bad point %v", in)
		}
	case "poe2/stash-move":
	case "poe2/select-stash-tab":
		f.selects++
		o["panel"], o["selected"], o["layout"], o["tabCount"], o["inputMode"] = "STASH", 4, "NORMAL", 18, "KEYBOARD"
	case "poe2/inventory-grid", "poe2/backpack-audit":
		cells := make([]string, 60)
		for i := range cells {
			cells[i] = "EMPTY"
			if f.withdraw == 1 && f.commands == 0 && i/12 < f.height && i%12 < width {
				cells[i] = "OCCUPIED"
			}
		}
		if f.withdraw == 1 && f.commands == 0 {
			switch f.fault {
			case "幽暗之衣":
				cells[25] = "UNKNOWN"
			case "grid-outside":
				cells[26] = "UNKNOWN"
			case "grid-inside":
				cells[25] = "EMPTY"
			}
		}
		if f.fault == "occupied" || f.fault == "late" && f.commands == 4 {
			cells[59] = "UNKNOWN"
		}
		if f.preserve {
			copy(cells[48:], retainedBag()[48:])
			if (f.drift == "before" && id == "poe2/inventory-grid" && f.commands == 0) || (f.drift == "after" && f.commands > 0) || (f.drift == "audit" && id == "poe2/backpack-audit") {
				cells[50] = "EMPTY"
			}
		}
		o["cells"] = cells
		if id == "poe2/inventory-grid" {
			o["times"] = []string{f.stamp(), f.stamp(), f.stamp(), f.stamp(), f.stamp(), f.stamp()}
			break
		}
		o["verifiedAt"], o["result"], o["modifier"], o["unresolved"] = f.stamp(), "COMPLETE", "CTRL", []string{}
		o["items"] = []snapshotObject{{"inventoryRow": 1, "inventoryColumn": 1, "fingerprint": vendorDigest, "width": width, "height": f.height, "rarity": "稀有", "itemClass": "戒指"}}
		o["soleItem"] = f.fault != "grid-outside" && f.fault != "grid-inside" && f.fault != "partial"
		occupancy := append([]string{}, cells...)
		if f.fault == "幽暗之衣" {
			occupancy[25] = "OCCUPIED"
		}
		o["occupancy"] = occupancy
		entry := o["items"].([]snapshotObject)[0]
		if f.uniqueClass != "" {
			entry["rarity"], entry["itemClass"] = "傳奇", f.uniqueClass
		}
		if strings.Contains(f.fault, "belt") {
			entry["itemClass"] = "腰帶"
			if f.fault != "rare-belt" {
				entry["rarity"] = "魔法"
			}
		}
		if f.height == 4 && f.fault != "wrong-bow" {
			entry["itemClass"] = "弓"
		}
		if f.fault == "magic-body" {
			entry["itemClass"], entry["rarity"] = "胸甲", "魔法"
		}
		if f.fault == "magic" {
			entry["rarity"] = "魔法"
		}
		if f.fault == "partial" {
			o["result"] = "PARTIAL"
		}
		if f.preserve {
			o["soleItem"] = false
			entries := []snapshotObject{}
			for c := 1; c <= 4; c++ {
				digest := strings.Repeat("b", 64)
				if f.drift == "duplicate" && c == 1 {
					digest = vendorDigest
				}
				entries = append(entries, snapshotObject{"inventoryRow": 5, "inventoryColumn": c, "width": 1, "height": 1, "fingerprint": digest})
			}
			if f.drift == "wrong-origin" {
				entry["inventoryColumn"] = 2
			}
			o["items"] = append(entries, entry)
		}
	case "poe2/gear-copy":
		f.gearCopies++
		return f.merchantUI.Call(ctx, id, in)
	case "poe2/stash-withdraw":
		if f.preserve {
			if in["preserveBagAfter"] == nil || in["requireEmptyAfter"] != nil {
				return nil, fmt.Errorf("missing preserve gate")
			}
			base := retainedBag()
			if f.drift == "overlap" {
				base[0] = "OCCUPIED"
			}
			o["bagBaseline"] = base
		} else if in["requireEmptyAfter"] == nil {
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
		o["verifiedAt"], o["verified"], o["result"], o["tabIndex"], o["tabCount"], o["layout"] = f.stamp(), 1, "VERIFIED", 4, 18, in["layout"]
		o["items"] = []snapshotObject{{"inventoryRow": 1, "inventoryColumn": 1, "row": 2, "column": in["items"].([]any)[0].(snapshotObject)["column"], "fingerprint": vendorDigest, "width": width, "height": f.height}}
	case "poe2/merchant-dismiss":
		if f.panel != "SHOP" || f.commands != 4 {
			return nil, fmt.Errorf("unexpected dismissal")
		}
		f.closes++
		f.panel = "HUD"
		o["screenWidth"], o["screenHeight"], o["screenX"], o["screenY"] = 2560, 1440, 838, 90
	case "poe2/close-panel", "poe2/close-merchant":
		if id == "poe2/close-merchant" && f.fault == "roundtrip" {
			pkg, err := Load(filepath.Join(f.root, "close-merchant"))
			if err != nil {
				return nil, err
			}
			return (Runner{Sleep: immediateSleep}).Run(ctx, pkg, in, f, &fixtureReporter{})
		}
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

func TestMerchantSellPreserve(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg := loadPoE2Stream(t, "merchant-sell")
	for _, tc := range []struct {
		fault, drift, want string
		w, h, commands     int
	}{
		{"small", "", "RESTORED", 1, 1, 4}, {"rare-belt", "", "RESTORED", 2, 1, 4}, {"roundtrip", "", "RESTORED", 2, 2, 4}, {"幽暗之衣", "", "RESTORED", 2, 3, 4},
		{"", "duplicate", "SELL_IDENTITY", 2, 3, 0}, {"", "wrong-origin", "SELL_AUDIT", 2, 3, 0}, {"", "overlap", "DELTA_OVERLAP", 2, 3, 0},
		{"", "audit", "AUDIT_GRID", 2, 3, 0}, {"", "before", "LIST_BASELINE_CHANGED", 2, 3, 0}, {"", "after", "LIST_BAG_POST", 2, 3, 4},
		{"partial", "", "SELL_SINGLE", 2, 3, 0}, {"quick-lost", "", "quick receipt lost", 2, 3, 2},
	} {
		t.Run(tc.fault+tc.drift, func(t *testing.T) {
			f := &merchantFlow{merchantUI: merchantUI{height: tc.h, amount: 3, root: root, fault: tc.fault}, panel: "HUD", preserve: true, drift: tc.drift}
			in := snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "confirmation": "LIST_EXACT_STASH_ITEM", "preserveBag": true, "price": snapshotObject{"amount": 3, "currency": "exalted"}, "item": snapshotObject{"layout": "NORMAL", "tabIndex": 4, "tabCount": 18, "row": 2, "column": 3, "width": tc.w, "height": tc.h, "fingerprint": vendorDigest}}
			if tc.fault == "roundtrip" {
				in["item"].(snapshotObject)["layout"] = "QUAD"
			}
			raw, _ := json.Marshal(in)
			in = nil
			if e := json.Unmarshal(raw, &in); e != nil {
				t.Fatal(e)
			}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, f, &fixtureReporter{})
			if (err == nil) != (tc.want == "RESTORED") || !strings.Contains(string(out)+fmt.Sprint(err), tc.want) || f.withdraw != 1 || f.commands != tc.commands || (err == nil) != (f.closes == 1) {
				t.Fatal(string(out), err, f.commands, f.closes)
			}
		})
	}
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
		{"", "SUBMITTED", 3, 1, 1, 4, 1}, {"sequence", "SUBMITTED", 3, 1, 1, 4, 1},
		{"same", "SUBMITTED", 3, 1, 1, 4, 1}, {"wrong-layout", "SELL_SOURCE_TAB", 1, 0, 0, 0, 0},
		{"overlay", "ROUTE_OVERLAY", 0, 0, 0, 0, 0}, {"old-title", "ROUTE_STALE", 0, 0, 0, 0, 0},
		{"delayed", "SUBMITTED", 3, 1, 1, 4, 1}, {"rail", "NO_SHOP", 3, 1, 0, 0, 0}, {"stuck", "NO_SHOP", 3, 1, 0, 0, 0},
		{"far-right", "SUBMITTED", 3, 1, 1, 4, 1},
		{"ten-bow", "SUBMITTED", 3, 1, 1, 5, 1}, {"wrong-price-bow", "EXPECTED_10_GOT_11", 3, 1, 1, 4, 0},
		{"rare-bow", "SUBMITTED", 3, 1, 1, 4, 1}, {"drift-bow", "LIST_EDITOR_MOVED", 3, 1, 1, 3, 0}, {"wrong-bow", "SELL_AUDIT", 3, 1, 0, 0, 0}, {"bad-copy-bow", "UNSUPPORTED_ITEM", 3, 1, 1, 0, 0},
		{"rare-belt", "SUBMITTED", 3, 1, 1, 4, 1}, {"magic-belt", "SUBMITTED", 3, 1, 1, 4, 1}, {"magic-body", "SUBMITTED", 3, 1, 1, 4, 1}, {"bad-belt", "UNSUPPORTED_ITEM", 3, 1, 1, 0, 0},
		{"magic", "SELL_AUDIT", 3, 1, 0, 0, 0},
		{"grid-outside", "SELL_AUDIT_GRID", 3, 1, 0, 0, 0},
		{"grid-inside", "SELL_AUDIT_GRID", 3, 1, 0, 0, 0},
		{"凜冬之握", "SUBMITTED", 3, 1, 1, 4, 1},
		{"幽墓束縛", "SUBMITTED", 3, 1, 1, 4, 1},
		{"致命抽取", "SUBMITTED", 3, 1, 1, 4, 1},
		{"幽暗之衣", "SUBMITTED", 3, 1, 1, 4, 1},
		{"永恆之握戒指", "SUBMITTED", 3, 1, 1, 4, 1},
		{"small", "SUBMITTED", 3, 1, 1, 4, 1}, {"duplicate", "MATCHES_2", 0, 0, 0, 0, 0}, {"drift", "ROUTE_CHANGED", 0, 0, 0, 0, 0}, {"occupied", "BAG_NOT_EMPTY", 1, 0, 0, 0, 0}, {"receipt", "withdrawal uncertain", 1, 1, 0, 0, 0}, {"dialog", "NO_DIALOGUE", 2, 1, 0, 0, 0}, {"partial", "SELL_SINGLE", 3, 1, 0, 0, 0}, {"no-space", "EXPECTED_FOCUSED", 3, 1, 1, 2, 0}, {"price", "EXPECTED_THREE", 3, 1, 1, 3, 0}, {"changed", "OCR_CURRENCY", 3, 1, 1, 3, 0}, {"quick-lost", "quick receipt lost", 3, 1, 1, 2, 0}, {"still-editor", "EXPECTED_SHOP", 3, 1, 1, 4, 0}, {"lost", "lost receipt", 3, 1, 1, 4, 0}, {"late", "BAG_UNCERTAIN", 3, 1, 1, 4, 0}, {"close", "close uncertain", 3, 1, 1, 4, 1},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			h, w := 3, 2
			if strings.HasSuffix(tc.fault, "-bow") {
				h = 4
			}
			if strings.Contains(tc.fault, "belt") {
				h = 1
			}
			unique := map[string][2]string{"凜冬之握": {"手套", "穩固護腕"}, "幽墓束縛": {"手套", "繩索腕帶"}, "致命抽取": {"箭袋", "聖禮箭袋"}, "幽暗之衣": {"胸甲", "打蠟外衣"}, "永恆之握戒指": {"戒指", "珍珠戒指"}}[tc.fault]
			if unique[0] == "手套" {
				h = 2
			}
			if unique[0] == "戒指" {
				h, w = 1, 1
			}
			if tc.fault == "small" {
				h, w = 1, 1
			}
			f := &merchantFlow{merchantUI: merchantUI{height: h, amount: 3, root: root, fault: tc.fault}, panel: "HUD"}
			in := snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "confirmation": "LIST_EXACT_STASH_ITEM", "price": snapshotObject{"amount": 3, "currency": "exalted"}, "item": snapshotObject{"layout": "NORMAL", "tabIndex": 4, "tabCount": 18, "row": 2, "column": 3, "width": w, "height": h, "fingerprint": vendorDigest}}
			if tc.fault == "ten-bow" || tc.fault == "wrong-price-bow" {
				f.amount = 10
				in["price"].(snapshotObject)["amount"] = 10
			}
			if tc.fault == "same" {
				in["item"].(snapshotObject)["layout"] = "QUAD"
			}
			f.uniqueClass, f.uniqueName, f.uniqueBase = unique[0], tc.fault, unique[1]
			if tc.fault == "sequence" || f.uniqueClass != "" {
				raw, _ := json.Marshal(in)
				in = nil
				if err := json.Unmarshal(raw, &in); err != nil {
					t.Fatal(err)
				}
			}
			reporter := &fixtureReporter{}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, f, reporter)
			if (err == nil) != (tc.want == "SUBMITTED") || !strings.Contains(string(out)+fmt.Sprint(err), tc.want) || f.clicks != tc.clicks || f.withdraw != tc.withdraw || f.apply != tc.apply || f.commands != tc.commands || f.closes != tc.close {
				t.Fatalf("clicks=%d withdraw=%d apply=%d commands=%d closes=%d out=%s err=%v", f.clicks, f.withdraw, f.apply, f.commands, f.closes, out, err)
			}
			if err == nil {
				if f.hudChecks != 4 || f.guards != 2 || (tc.fault == "same" && f.selects != 0) || (tc.fault != "same" && f.selects != 1) {
					t.Fatal(f.hudChecks, f.guards, f.selects)
				}
				previous := 0
				sawClose := false
				for _, raw := range reporter.payloads {
					var e struct {
						Phase     string
						ElapsedMs int
						StageMs   *int
					}
					if json.Unmarshal(raw, &e) != nil || e.StageMs == nil || *e.StageMs != e.ElapsedMs-previous {
						t.Fatal(string(raw))
					}
					previous = e.ElapsedMs
					if e.Phase == "STASH_CLOSED" {
						sawClose = true
					}
				}
				if !sawClose {
					t.Fatal("missing close timing")
				}
			}
			if (tc.fault == "delayed" || tc.fault == "stuck") && f.shopReads != 3 {
				t.Fatal(f.shopReads)
			}
			if err == nil && (f.scans != 4 || f.fullBands != 6 || f.gearCopies != 1 || f.copies != 0) {
				t.Fatal("unexpected scan/copy count", f.scans, f.fullBands, f.gearCopies, f.copies)
			}
			if err == nil && strings.Contains(string(out), `"target"`) {
				t.Fatal("wrong placement", string(out))
			}
			if tc.fault == "close" {
				var found bool
				for _, p := range reporter.payloads {
					if strings.Contains(string(p), "SUBMITTED") {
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
			case "right-menu":
				x, y = 1914, 1014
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
		return json.Marshal(snapshotObject{"processId": 7, "source": "resident-wgc", "capturedAt": u.stamp(), "matched": reason == "MATCH", "x": x, "y": y, "reason": reason, "candidates": 1, "bounds": []int{1656, 984, 352, 124}})
	case "poe2/merchant-interact":
		pkg, e := pointeraction.Load(filepath.Join(u.root, "merchant-interact"))
		if e != nil {
			return nil, e
		}
		if e = pkg.ValidateInput(in); e != nil {
			return nil, e
		}
		x, y := int64(1295), int64(830)
		if u.fault == "right-menu" {
			x, y = 1436, 761
		}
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
		{"right-menu", "MANAGE", 1, 2, 1}, {"near", "MANAGE", 2, 0, 1}, {"expanded", "MANAGE", 1, 2, 1}, {"missing", "NO_DIALOGUE_NO_MANAGE_ANCHOR", 1, 1, 0}, {"ambiguous", "DIALOGUE_AMBIGUOUS", 1, 1, 0}, {"drift", "ROUTE_CHANGED", 1, 2, 0}, {"no-shop", "NO_SHOP", 1, 2, 1},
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

func TestMerchantRouteWaitBudget(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	p := loadPoE2Stream(t, "merchant-route")
	for _, tc := range []struct {
		mode    string
		delayed bool
		wait    int
		clicks  int
	}{
		{"STASH", false, 300, 1}, {"STASH", true, 1100, 1}, {"SHOP", false, 450, 2}, {"SHOP", true, 950, 2},
	} {
		f := &merchantFlow{merchantUI: merchantUI{root: root}, panel: "HUD"}
		if tc.delayed {
			f.fault = "delayed"
		}
		waited, reads := 0, 0
		caller := CallerFunc(func(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
			if id == "poe2/observe-ui" && f.panel == "STASH" && tc.delayed && reads < 2 {
				reads++
				f.panel = "HUD"
				defer func() { f.panel = "STASH" }()
			}
			return f.Call(ctx, id, in)
		})
		runner := Runner{Sleep: func(ctx context.Context, d time.Duration) error { waited += int(d.Milliseconds()); return ctx.Err() }}
		_, err := runner.Run(context.Background(), p, snapshotObject{"mode": tc.mode, "expectedProcessId": 7}, caller, &fixtureReporter{})
		if err != nil || waited != tc.wait || f.clicks != tc.clicks || f.guards != 1 || f.hudChecks != 2 {
			t.Fatal(tc, err, waited, f.clicks, f.guards, f.hudChecks)
		}
	}
}

func TestMerchantHUDProbe(t *testing.T) {
	p := loadPoE2Stream(t, "observe-ui")
	for rail, want := range map[string]string{"NONE": "HUD", "KEYBOARD": "INVENTORY", "AMBIGUOUS": "UNKNOWN"} {
		calls := 0
		c := CallerFunc(func(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
			calls++
			stamp := "2026-12-18T00:00:00Z"
			if id == "poe2/snapshot-panel" && in["verifyPanel"] == "HUD" {
				return json.Marshal(snapshotObject{"panel": "HUD", "inputMode": "KEYBOARD", "layout": "NONE", "section": 0, "selected": 0, "tabCount": 0, "processId": 7, "capturedAt": stamp})
			}
			if id != "poe2/inventory-grid" || in["layout"] != "PROBE" {
				return nil, fmt.Errorf("unexpected %s %v", id, in)
			}
			return json.Marshal(snapshotObject{"rail": rail, "capturedAt": stamp, "processId": 7})
		})
		out, err := (Runner{}).Run(context.Background(), p, snapshotObject{"expectedProcessId": 7, "verifyHUD": true}, c, &fixtureReporter{})
		if err != nil || calls != 2 || !strings.Contains(string(out), `"panel":"`+want+`"`) {
			t.Fatal(string(out), err, calls)
		}
	}
}

func TestMerchantStashSplitFrame(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	route, observe := loadPoE2Stream(t, "merchant-route"), loadPoE2Stream(t, "observe-ui")
	for _, tc := range []struct {
		name   string
		frames []string
		want   string
		probes int
	}{
		{"opening", []string{"INVENTORY", "STASH"}, "QUAD", 2},
		{"ambiguous", []string{"UNKNOWN", "INVENTORY", "STASH"}, "QUAD", 3},
		{"same", []string{"SAME"}, "ROUTE_PANEL", 1},
		{"wrong", []string{"CHARACTER"}, "ROUTE_PANEL", 1},
		{"persistent", []string{"INVENTORY", "INVENTORY"}, "ROUTE_PANEL", 2},
		{"unclear", []string{"UNKNOWN", "UNKNOWN", "UNKNOWN"}, "ROUTE_PANEL", 3},
		{"controller", []string{"CONTROLLER"}, "ROUTE_KEYBOARD", 1},
		{"tab", []string{"INVENTORY", "INVALID"}, "NO_STASH", 2},
		{"stale", []string{"INVENTORY", "STALE"}, "ROUTE_STALE", 1},
		{"timeout", []string{"HUD", "HUD", "HUD", "HUD", "HUD", "HUD", "HUD", "INVENTORY"}, "NO_STASH", 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &merchantFlow{merchantUI: merchantUI{root: root}, panel: "HUD"}
			reads, parks := 0, 0
			runner := Runner{Sleep: immediateSleep}
			caller := CallerFunc(func(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
				if f.panel != "STASH" {
					return f.Call(ctx, id, in)
				}
				if id == "poe2/stash-move" {
					parks++
					return f.Call(ctx, id, in)
				}
				if id != "poe2/observe-ui" || reads >= len(tc.frames) {
					return nil, fmt.Errorf("unexpected after click %s", id)
				}
				state := tc.frames[reads]
				reads++
				title := f.stamp()
				if state == "STALE" {
					title = "1970-01-01T00:00:00Z"
				}
				c := CallerFunc(func(_ context.Context, child string, args snapshotObject) (json.RawMessage, error) {
					if child == "poe2/snapshot-panel" {
						p := snapshotObject{"panel": "HUD", "inputMode": "KEYBOARD", "processId": 7, "capturedAt": title, "selected": 0, "tabCount": 0, "section": 0, "layout": "NONE"}
						switch state {
						case "STASH", "INVALID", "STALE":
							p["panel"], p["layout"], p["selected"], p["tabCount"] = "STASH", "QUAD", 3, 18
							if state == "INVALID" {
								p["selected"] = 0
							}
						case "CHARACTER":
							p["panel"] = "CHARACTER"
						case "CONTROLLER":
							p["inputMode"] = "CONTROLLER"
						}
						return json.Marshal(p)
					}
					if child != "poe2/inventory-grid" || args["layout"] != "PROBE" {
						return nil, fmt.Errorf("unexpected probe %s", child)
					}
					rail, stamp := "NONE", f.stamp()
					switch state {
					case "INVENTORY":
						rail = "KEYBOARD"
					case "SAME":
						rail, stamp = "KEYBOARD", title
					case "UNKNOWN":
						rail = "AMBIGUOUS"
					}
					return json.Marshal(snapshotObject{"rail": rail, "processId": 7, "capturedAt": stamp})
				})
				return runner.Run(ctx, observe, in, c, &fixtureReporter{})
			})
			report := &fixtureReporter{}
			out, err := runner.Run(context.Background(), route, snapshotObject{"mode": "STASH", "expectedProcessId": 7}, caller, report)
			if (err == nil) != (tc.want == "QUAD") || !strings.Contains(string(out)+fmt.Sprint(err), tc.want) || f.clicks != 1 || parks != 1 || reads != len(tc.frames) {
				t.Fatal(string(out), err, f.clicks, parks, reads)
			}
			probes := 0
			for _, raw := range report.payloads {
				var e struct {
					Phase, Panel, TitleAt, CapturedAt string
					Attempt                           int
					AfterClickMs, ElapsedMs           *int
				}
				if json.Unmarshal(raw, &e) != nil {
					t.Fatal(string(raw))
				}
				if e.Phase != "STASH_PROBE" {
					continue
				}
				probes++
				if e.Attempt != probes || e.Panel == "" || e.TitleAt == "" || e.CapturedAt == "" || e.AfterClickMs == nil || e.ElapsedMs == nil || *e.AfterClickMs > *e.ElapsedMs {
					t.Fatal(string(raw))
				}
				if tc.frames[probes-1] == "INVENTORY" && (e.Panel != "INVENTORY" || e.TitleAt >= e.CapturedAt) {
					t.Fatal(string(raw))
				}
			}
			if probes != tc.probes {
				t.Fatal(probes)
			}
		})
	}
}

// Three consecutive parent invocations. Real routes, quick pricing and
// close use fixture observations. Withdrawal and audit are stubbed here.
func TestMerchantThreeRoundTrips(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg := loadPoE2Stream(t, "merchant-sell")
	ui := snapshotUI{}
	panel := "HUD"
	for step := 0; step < 3; step++ {
		f := &merchantFlow{merchantUI: merchantUI{snapshotUI: ui, height: 2, amount: 1, root: root, fault: "roundtrip"}, panel: panel, returning: step > 0}
		in := snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "confirmation": "LIST_EXACT_STASH_ITEM", "price": snapshotObject{"amount": 1, "currency": "exalted"}, "item": snapshotObject{"layout": "QUAD", "tabIndex": 4, "tabCount": 18, "row": 2, "column": 3 + 2*step, "width": 2, "height": 2, "fingerprint": vendorDigest}}
		out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, f, &fixtureReporter{})
		if err != nil || !strings.Contains(string(out), "SUBMITTED") || f.panel != "HUD" || f.withdraw != 1 || f.closes != 1 || f.commands != 4 || f.clicks != 3 || f.selects != 0 || f.splitReads != min(step, 1) {
			t.Fatal(step, err, string(out), f.clicks, f.commands, f.closes, f.splitReads)
		}
		ui, panel = f.snapshotUI, f.panel
	}
}

func TestMerchantStashReferenceBounds(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := pointeraction.Load(filepath.Join(root, "merchant-interact"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		x, y int
		ok   bool
	}{{543, 119, true}, {1074, 410, true}, {1245, 119, true}, {1245, 409, true}, {1246, 409, false}, {542, 119, false}, {1245, 118, false}} {
		if err := pkg.ValidateInput(snapshotObject{"expectedProcessId": 7, "x": tc.x, "y": tc.y}); (err == nil) != tc.ok {
			t.Fatal(tc, err)
		}
	}
}
