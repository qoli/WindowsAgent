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

func retainedBag() []string { return bagWithBottomRow(4) }
func bagWithBottomRow(n int) []string {
	cells := make([]string, 60)
	for i := range cells {
		cells[i] = "EMPTY"
		if i >= 48 && i < 48+n {
			cells[i] = "OCCUPIED"
		}
	}
	return cells
}

type merchantFlow struct {
	tipReads int
	aims     int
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
	if id == "poe2/stash-footprint" && strings.HasPrefix(f.fault, "memory-") {
		return nil, fmt.Errorf("unexpected highlight")
	}
	if strings.HasPrefix(f.fault, "record-") {
		switch id {
		case "poe2/stash-page-memory", "poe2/stash-page-read", "poe2/snapshot-panel", "poe2/stash-move", "poe2/withdraw-item", "poe2/gear-copy", "poe2/backpack-audit", "poe2/stash-footprint", "poe2/stash-withdraw":
			return f.memoryMock(id, in)
		}
	}
	if id == "poe2/stash-page-read" {
		if strings.HasPrefix(f.fault, "memory-") && f.commands == 0 {
			if in["surface"] != "BACKPACK" || in["expectedProcessId"] != int64(7) {
				return nil, fmt.Errorf("wrong surface %v", in)
			}
			target := snapshotObject{"row": 1, "column": 1, "width": 2, "height": f.height}
			if f.fault == "memory-shape" {
				target["width"] = 1
			}
			items := []snapshotObject{target}
			if f.fault == "memory-overlap" {
				items = append(items, target)
			}
			return json.Marshal(snapshotObject{"processId": 7, "source": "process-memory", "surface": "BACKPACK", "geometry": "12x5", "status": "PARTIAL_ITEMS", "items": items})
		}
		raw, err := f.Call(ctx, "poe2/inventory-grid", snapshotObject{"layout": "KEYBOARD_FRAME", "expectedProcessId": 7})
		if err != nil {
			return nil, err
		}
		return merchantPatchGrid(raw, f.stamp)
	}
	o := snapshotObject{"processId": 7, "capturedAt": f.stamp(), "source": "resident-wgc"}
	offset := 0
	if f.drift == "right" {
		offset = 8
	}
	retained := 4
	if f.drift == "three" {
		retained = 3
	}
	baseline := bagWithBottomRow(0)
	for i := 0; i < retained; i++ {
		baseline[48+offset+i] = "OCCUPIED"
	}
	width := 2
	if f.fault == "narrow" || f.height == 1 && !strings.Contains(f.fault, "belt") {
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
		if f.commands != 0 || (f.gearCopies != 1 && !strings.HasPrefix(f.fault, "record-")) {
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
			// Dialogue anchors are observed separately from the underlying HUD.
			if f.panel == "DIALOGUE" {
				o["state"], o["panel"] = "HUD", "HUD"
			}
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
					o["life"] = snapshotObject{"reason": "DEFICIT", "columns": make([]int, 12), "inventoryTitle": true, "shopPanel": true, "shopHeader": true, "shopReason": "FOOTER"}
					o["state"] = "UNKNOWN"
				}
			}
		case "QUICK_PAGE", "QUICK_CONTROLS":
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
				} else if kind == "ANGE_SCAN" && f.fault == "high-label" {
					o["bands"] = []int{14}
				}
			}
			o["matched"], o["x"], o["y"] = false, 0, 0
			break
		}
		if kind == "DIALOGUE" {
			upper := in["band"] == int64(1)
			y := 984
			if upper {
				y = 860
			}
			matched := f.panel == "DIALOGUE" && f.fault != "dialog" && (upper == (f.fault == "upper"))
			o["reason"], o["bounds"], o["candidates"] = "NO_MANAGE_ANCHOR", []int{1656, y, 352, 124}, 0
			if matched {
				o["reason"], o["candidates"] = "MATCH", 1
			}
			o["matched"], o["x"], o["y"] = matched, 1766, 1090
			if upper {
				o["x"], o["y"] = 1853, 946
			}
			break
		}
		f.fullBands++
		matched := in["band"] == int64(2) || f.fault == "duplicate" && in["band"] == int64(3)
		if kind == "ANGE" && f.fault == "far-right" {
			matched = in["band"] == int64(13)
		} else if kind == "ANGE" && f.fault == "high-label" {
			matched = in["band"] == int64(14)
		}
		if matched {
			f.signs++
		}
		x, y := 880, 291
		if kind == "ANGE" {
			x, y = 1873, 982
			if f.fault == "far-right" {
				x, y = 2140, 1083
			} else if f.fault == "high-label" {
				x, y = 1434, 502
			}
		}
		if f.aims > 0 && f.fault == "hover-drift" {
			x++
		}
		if f.aims > 0 && f.fault == "hover-lost" {
			matched = false
		}
		if f.fault == "duplicate" || f.fault == "drift" {
			x += f.signs
		}
		o["matched"], o["x"], o["y"] = matched, x, y
	case "poe2/merchant-route-aim":
		pkg, err := pointeraction.Load(filepath.Join(f.root, "merchant-route-aim"))
		if err != nil {
			return nil, err
		}
		if err = pkg.ValidateInput(in); err != nil {
			return nil, err
		}
		f.aims++
		o["observedX"], o["observedY"] = in["x"], in["y"]
		if f.fault == "miss-aim" {
			o["observedX"] = 0
		}
	case "poe2/merchant-interact":
		o["screenWidth"], o["screenHeight"] = 2560, 1440
		o["screenX"], o["screenY"] = in["x"].(int64)*4/3, in["y"].(int64)*4/3
		if f.fault == "wrong-landing" {
			o["screenX"] = 0
		}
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
		case int64(1076):
			if f.fault != "high-label" || in["y"] != int64(377) {
				return nil, fmt.Errorf("wrong high label %v", in)
			}
			f.panel = "DIALOGUE"
		case int64(1605):
			if f.fault != "far-right" || in["y"] != int64(812) {
				return nil, fmt.Errorf("wrong right label %v", in)
			}
			f.panel = "DIALOGUE"
		case int64(1405):
			f.panel = "DIALOGUE"
		case int64(1390):
			if f.fault != "upper" || in["y"] != int64(710) {
				return nil, fmt.Errorf("unexpected upper target %v", in)
			}
			f.panel = "SHOP"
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
			copy(cells[48:], baseline[48:])
			if (f.drift == "before" && id == "poe2/inventory-grid" && f.commands == 0) || (f.drift == "after" && f.commands > 0) || (f.drift == "audit" && id == "poe2/backpack-audit") {
				cells[50] = "EMPTY"
			}
		}
		o["cells"] = cells
		if id == "poe2/inventory-grid" {
			o["times"] = []string{f.stamp()}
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
			if f.fault == "unique-belt" || f.fault == "missing-base-belt" {
				entry["rarity"] = "傳奇"
			} else if f.fault != "rare-belt" {
				entry["rarity"] = "魔法"
			}
		}
		if f.height == 4 && f.fault != "wrong-bow" {
			entry["itemClass"] = "弓"
		}
		if f.fault == "magic-body" {
			entry["itemClass"], entry["rarity"] = "胸甲", "魔法"
		}
		switch f.fault {
		case "magic-ring", "bad-ring", "copy-jewel":
			entry["rarity"] = "魔法"
		case "magic-amulet":
			entry["itemClass"], entry["rarity"] = "項鍊", "魔法"
		case "magic-jewel":
			entry["itemClass"], entry["rarity"] = "珠寶", "魔法"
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
			for c := 1; c <= retained; c++ {
				digest := strings.Repeat("b", 64)
				if f.drift == "duplicate" && c == 1 {
					digest = vendorDigest
				}
				entries = append(entries, snapshotObject{"inventoryRow": 5, "inventoryColumn": c + offset, "width": 1, "height": 1, "fingerprint": digest})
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
			base := baseline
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
		{"narrow", "three", "RESTORED", 1, 2, 4}, {"narrow", "three", "RESTORED", 1, 3, 4}, {"narrow", "three", "RESTORED", 1, 4, 4},
		{"magic-ring", "three", "RESTORED", 1, 1, 4}, {"magic-amulet", "three", "RESTORED", 1, 1, 4}, {"unique-belt", "three", "RESTORED", 2, 1, 4},
		{"magic-jewel", "three", "RESTORED", 1, 1, 4}, {"copy-jewel", "three", "RESTORED", 1, 1, 4},
		{"bad-ring", "three", "RESTORED", 1, 1, 4}, {"missing-base-belt", "three", "RESTORED", 2, 1, 4},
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
		{"memory-ok", "SUBMITTED", 3, 1, 1, 4, 1}, {"memory-shape", "LIST_SHAPE", 3, 1, 1, 0, 0}, {"memory-overlap", "LIST_SHAPE", 3, 1, 1, 0, 0},
		{"same", "SUBMITTED", 3, 1, 1, 4, 1}, {"wrong-layout", "SELL_SOURCE_TAB", 1, 0, 0, 0, 0},
		{"overlay", "ROUTE_OVERLAY", 0, 0, 0, 0, 0}, {"old-title", "ROUTE_STALE", 0, 0, 0, 0, 0},
		{"delayed", "SUBMITTED", 3, 1, 1, 4, 1}, {"rail", "NO_SHOP", 3, 1, 0, 0, 0}, {"stuck", "NO_SHOP", 3, 1, 0, 0, 0},
		{"upper", "SUBMITTED", 3, 1, 1, 4, 1}, {"high-label", "SUBMITTED", 3, 1, 1, 4, 1}, {"far-right", "SUBMITTED", 3, 1, 1, 4, 1},
		{"ten-bow", "SUBMITTED", 3, 1, 1, 5, 1}, {"wrong-price-bow", "EXPECTED_10_GOT_11", 3, 1, 1, 4, 0},
		{"rare-bow", "SUBMITTED", 3, 1, 1, 4, 1}, {"drift-bow", "LIST_EDITOR_MOVED", 3, 1, 1, 3, 0}, {"wrong-bow", "SUBMITTED", 3, 1, 1, 4, 1}, {"bad-copy-bow", "SUBMITTED", 3, 1, 1, 4, 1},
		{"rare-belt", "SUBMITTED", 3, 1, 1, 4, 1}, {"magic-belt", "SUBMITTED", 3, 1, 1, 4, 1}, {"magic-body", "SUBMITTED", 3, 1, 1, 4, 1}, {"bad-belt", "SUBMITTED", 3, 1, 1, 4, 1},
		{"magic", "SUBMITTED", 3, 1, 1, 4, 1},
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
			if tc.fault == "stuck" && !strings.Contains(fmt.Sprint(err), "shopReason=FOOTER") {
				t.Fatal(err)
			}
			if (tc.fault == "delayed" || tc.fault == "stuck") && f.shopReads != 3 {
				t.Fatal(f.shopReads)
			}
			if err == nil && (f.scans != 4 || f.fullBands != 8 || f.aims != 2 || f.gearCopies != 1 || f.copies != 0) {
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
	wide, upper int
}

func (u *manageFlow) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	switch id {
	case "poe2/merchant-sign":
		if in["kind"] != "DIALOGUE" {
			return nil, fmt.Errorf("unexpected world search")
		}
		reason, x, y, top := "MATCH", 1726, 1107, 984
		if in["band"] == int64(1) {
			u.upper++
			x, y, top = 1853, 946, 860
			if u.fault != "upper" && u.fault != "both" && !(u.fault == "late-other" && u.upper == 2) {
				reason = "NO_MANAGE_ANCHOR"
			}
		} else {
			u.wide++
			switch u.fault {
			case "near":
				x, y = 1766, 1090
			case "right-menu":
				x, y = 1914, 1014
			case "upper", "missing":
				reason = "NO_MANAGE_ANCHOR"
			case "ambiguous":
				reason = "AMBIGUOUS"
			case "drift":
				x += u.wide
			}
		}
		return json.Marshal(snapshotObject{"processId": 7, "source": "resident-wgc", "capturedAt": u.stamp(), "matched": reason == "MATCH", "x": x, "y": y, "reason": reason, "candidates": 1, "bounds": []int{1656, top, 352, 124}})
	case "poe2/merchant-interact":
		pkg, e := pointeraction.Load(filepath.Join(u.root, "merchant-interact"))
		if e != nil {
			return nil, e
		}
		if e = pkg.ValidateInput(in); e != nil {
			return nil, e
		}
		x, y := int64(1295), int64(830)
		if u.fault == "upper" {
			x, y = 1390, 710
		}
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
		fault, want         string
		upper, wide, clicks int
	}{
		{"right-menu", "MANAGE", 2, 2, 1}, {"near", "MANAGE", 2, 2, 1}, {"expanded", "MANAGE", 2, 2, 1}, {"upper", "MANAGE", 2, 2, 1},
		{"missing", "NO_DIALOGUE_NO_MANAGE_ANCHOR", 1, 1, 0}, {"ambiguous", "DIALOGUE_AMBIGUOUS", 1, 1, 0},
		{"both", "DIALOGUE_AMBIGUOUS", 1, 1, 0}, {"late-other", "DIALOGUE_AMBIGUOUS", 2, 2, 0},
		{"drift", "ROUTE_CHANGED", 2, 2, 0}, {"no-shop", "NO_SHOP", 2, 2, 1},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			u := &manageFlow{merchantFlow: merchantFlow{merchantUI: merchantUI{root: root, fault: tc.fault}, panel: "DIALOGUE"}}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": 7, "mode": "MANAGE"}, u, &fixtureReporter{})
			if err == nil {
				var page struct{ Selected, TabCount int }
				if json.Unmarshal(out, &page) != nil || page.Selected != 1 || page.TabCount != 1 {
					t.Fatal(string(out))
				}
			}
			if (err == nil) != (tc.want == "MANAGE") || !strings.Contains(string(out)+fmt.Sprint(err), tc.want) || u.upper != tc.upper || u.wide != tc.wide || u.clicks != tc.clicks {
				t.Fatal(u.upper, u.wide, u.clicks, string(out), err)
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
		if err != nil || waited != tc.wait+120 || f.clicks != tc.clicks || f.guards != 1 || f.hudChecks != 2 {
			t.Fatal(tc, err, waited, f.clicks, f.guards, f.hudChecks)
		}
	}
}

func TestMerchantWorldHover(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg := loadPoE2Stream(t, "merchant-route")
	aim, err := pointeraction.Load(filepath.Join(root, "merchant-route-aim"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		x, y int
		ok   bool
	}{{724, 158, true}, {1660, 700, true}, {1356, 546, true}, {2292, 1088, true}, {2074, 950, true}, {723, 158, false}, {1661, 465, false}, {1661, 466, true}, {1300, 701, false}, {2293, 1020, false}} {
		if (aim.ValidateInput(snapshotObject{"expectedProcessId": 7, "x": tc.x, "y": tc.y}) == nil) != tc.ok {
			t.Fatal(tc)
		}
	}
	for _, mode := range []string{"STASH", "SHOP"} {
		for _, tc := range []struct {
			fault, want  string
			aims, clicks int
		}{
			{"drift", "ROUTE_CHANGED", 0, 0}, {"overlay", "ROUTE_OVERLAY", 0, 0}, {"miss-aim", "ROUTE_CURSOR", 1, 0},
			{"hover-drift", "ROUTE_CHANGED", 1, 0}, {"hover-lost", "ROUTE_CHANGED", 1, 0}, {"wrong-landing", "CLICK_RECEIPT", 1, 1},
			{"", "", 1, 1},
		} {
			f := &merchantFlow{merchantUI: merchantUI{root: root, fault: tc.fault}, panel: "HUD"}
			report := &fixtureReporter{}
			_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, snapshotObject{"mode": mode, "expectedProcessId": 7}, f, report)
			count := tc.clicks
			if mode == "SHOP" && tc.want == "" {
				count++
			}
			if (err == nil) != (tc.want == "") || !strings.Contains(fmt.Sprint(err), tc.want) || f.aims != tc.aims || f.clicks != count {
				t.Fatal(mode, tc, err, f.aims, f.clicks)
			}
			var phases []string
			for _, raw := range report.payloads {
				var event struct {
					Phase string
					X, Y  int
				}
				if json.Unmarshal(raw, &event) != nil {
					t.Fatal(string(raw))
				}
				switch event.Phase {
				case "HOVER_PENDING", "HOVER_VERIFIED", "INTERACT_PENDING", "INTERACT_SENT":
					phases = append(phases, event.Phase)
					if event.Phase == "INTERACT_SENT" && mode == "SHOP" && (event.X != 1873 || event.Y != 982) {
						t.Fatal(event)
					}
				}
			}
			if tc.want == "" && strings.Join(phases, ",") != "HOVER_PENDING,HOVER_VERIFIED,INTERACT_PENDING,INTERACT_SENT" {
				t.Fatal(phases)
			}
		}
	}
}

func TestMerchantReadOnlyGuard(t *testing.T) {
	pkg := loadPoE2Stream(t, "merchant-route")
	for _, fault := range []string{"", "stale", "process"} {
		calls := 0
		c := CallerFunc(func(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
			calls++
			o := snapshotObject{"processId": 7, "source": "resident-wgc", "capturedAt": "2026-12-28T20:01:39Z"}
			if calls == 1 && id == "poe2/merchant-state" && in["mode"] == "CONTEXT" {
				o["state"], o["panel"], o["inputMode"] = "UNKNOWN", "HUD", "KEYBOARD"
				o["life"] = snapshotObject{"reason": "ROWS", "columns": make([]int, 12), "inventoryTitle": false, "shopHeader": false, "core": make([]int, 12), "rows": make([]int, 24), "fringe": 47}
			} else if (calls == 2 || calls == 3) && id == "poe2/merchant-sign" && in["kind"] == "DIALOGUE" {
				if fault != "stale" {
					o["capturedAt"] = fmt.Sprintf("2026-12-28T20:01:%dZ", 38+calls)
				}
				if fault == "process" {
					o["processId"] = 8
				}
				o["matched"], o["reason"], o["bounds"], o["candidates"], o["x"], o["y"] = false, "NO_MANAGE_ANCHOR", []int{1656, 984, 352, 124}, 0, 0, 0
			} else {
				t.Fatalf("unexpected operation %s %v", id, in)
			}
			return json.Marshal(o)
		})
		report := &fixtureReporter{}
		out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, snapshotObject{"mode": "CHECK_HUD", "expectedProcessId": 7}, c, report)
		if (calls != 2 && fault != "") || (calls != 3 && fault == "") || (err == nil) != (fault == "") {
			t.Fatal(calls, err)
		}
		if fault != "" {
			if !strings.Contains(err.Error(), "ROUTE_STALE") {
				t.Fatal(err)
			}
			continue
		}
		var result struct {
			Mode    string
			Context struct {
				State string
				Life  struct{ Fringe int }
			}
			Dialogue struct{ Reason string }
		}
		if json.Unmarshal(out, &result) != nil || result.Mode != "CHECK_HUD" || result.Context.State != "UNKNOWN" || result.Context.Life.Fringe != 47 || result.Dialogue.Reason != "NO_MANAGE_ANCHOR" || len(report.payloads) != 3 || !strings.Contains(string(report.payloads[0]), "HUD_PROBE") || !strings.Contains(string(report.payloads[1]), "DIALOGUE_SCAN") {
			t.Fatal(string(out), report.types)
		}
	}
}

func TestMerchantShopGuard(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg := loadPoE2Stream(t, "merchant-route")
	for _, tc := range []struct{ panel, state, dialogue, want string }{
		{"HUD", "HUD", "NO_MANAGE_ANCHOR", ""},
		{"HUD", "UNKNOWN", "NO_MANAGE_ANCHOR", "ROUTE_OVERLAY"},
		{"HUD", "SHOP", "NO_MANAGE_ANCHOR", "ROUTE_OVERLAY"},
		{"HUD", "HUD", "MATCH", "ROUTE_OVERLAY"}, {"HUD", "HUD", "UPPER", "ROUTE_OVERLAY"},
		{"HUD", "HUD", "AMBIGUOUS", "ROUTE_OVERLAY"},
		{"INVENTORY", "SHOP", "", "ROUTE_HUD"},
		{"STASH", "UNKNOWN", "", "ROUTE_HUD"},
	} {
		f := &merchantFlow{merchantUI: merchantUI{root: root}, panel: "HUD"}
		c := CallerFunc(func(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
			if id == "poe2/merchant-state" && f.hudChecks == 1 && f.clicks == 0 {
				f.hudChecks++
				return json.Marshal(snapshotObject{"processId": 7, "source": "resident-wgc", "capturedAt": f.stamp(), "panel": tc.panel, "state": tc.state, "inputMode": "KEYBOARD"})
			}
			if id == "poe2/merchant-sign" && in["kind"] == "DIALOGUE" && f.clicks == 0 {
				reason := tc.dialogue
				if reason == "UPPER" {
					reason = "NO_MANAGE_ANCHOR"
					if in["band"] == int64(1) {
						reason = "MATCH"
					}
				}
				return json.Marshal(snapshotObject{"processId": 7, "source": "resident-wgc", "capturedAt": f.stamp(), "matched": reason == "MATCH", "x": 0, "y": 0, "reason": reason, "candidates": 0, "bounds": []int{1656, 984, 352, 124}})
			}
			return f.Call(ctx, id, in)
		})
		report := &fixtureReporter{}
		_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, snapshotObject{"mode": "SHOP", "expectedProcessId": 7}, c, report)
		var stages []string
		for _, raw := range report.payloads {
			var e struct{ Phase, Stage, State, Panel, InputMode string }
			if json.Unmarshal(raw, &e) != nil {
				t.Fatal(string(raw))
			}
			if e.Phase == "HUD_PROBE" {
				stages = append(stages, e.Stage)
				if e.Stage == "GUARD" && (e.State != tc.state || e.Panel != tc.panel || e.InputMode != "KEYBOARD") {
					t.Fatal(e)
				}
			}
		}
		if strings.Join(stages, ",") != "ENTRY,GUARD" {
			t.Fatal(stages, err)
		}
		if tc.want == "" {
			if err != nil || f.panel != "SHOP" || f.clicks != 2 || f.signs != 3 {
				t.Fatal(tc, err, f.panel, f.clicks, f.signs)
			}
		} else if err == nil || !strings.Contains(err.Error(), tc.want) || f.clicks != 0 {
			t.Fatal(tc, err, f.clicks)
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
	for _, preserve := range []bool{false, true} {
		ui := snapshotUI{}
		panel := "HUD"
		for step := 0; step < 3; step++ {
			f := &merchantFlow{merchantUI: merchantUI{snapshotUI: ui, height: 2, amount: 1, root: root, fault: "roundtrip"}, panel: panel, preserve: preserve, drift: "right", returning: step > 0}
			in := snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "confirmation": "LIST_EXACT_STASH_ITEM", "price": snapshotObject{"amount": 1, "currency": "exalted"}, "item": snapshotObject{"layout": "QUAD", "tabIndex": 4, "tabCount": 18, "row": 2, "column": 3 + 2*step, "width": 2, "height": 2, "fingerprint": vendorDigest}}
			if preserve {
				in["preserveBag"] = true
			}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, f, &fixtureReporter{})
			if preserve && !strings.Contains(string(out), "RESTORED") {
				t.Fatal(step, err, string(out))
			}
			if err != nil || !strings.Contains(string(out), "SUBMITTED") || f.panel != "HUD" || f.withdraw != 1 || f.closes != 1 || f.commands != 4 || f.clicks != 3 || f.selects != 0 || f.splitReads != min(step, 1) {
				t.Fatal(step, err, string(out), f.clicks, f.commands, f.closes, f.splitReads)
			}
			ui, panel = f.snapshotUI, f.panel
		}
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
	}{{543, 119, true}, {1074, 410, true}, {1245, 119, true}, {1245, 409, true}, {1246, 349, false}, {1246, 350, true}, {542, 119, false}, {1245, 118, false}} {
		if err := pkg.ValidateInput(snapshotObject{"expectedProcessId": 7, "x": tc.x, "y": tc.y}); (err == nil) != tc.ok {
			t.Fatal(tc, err)
		}
	}
}

func syntheticIdentity() snapshotObject {
	return snapshotObject{"identification": "IDENTIFIED", "baseName": "示例", "rarity": "MAGIC", "metadataKey": "Test/X", "itemLevel": 80, "affixes": []any{snapshotObject{"group": "explicit", "id": "Synthetic1", "rolls": []int{4}}}}
}
func visibleOrderIdentity(fault string) snapshotObject {
	v := syntheticIdentity()
	if strings.HasPrefix(fault, "record-tip") {
		v["rarity"] = "RARE"
		v["name"] = "星 甲"
		if fault != "record-tip-short" {
			v["corrupted"] = true
		}
	}
	switch fault {
	case "record-plain", "record-implicit", "record-twins", "record-wrong-twin":
		v["rarity"] = "NORMAL"
		delete(v, "affixes")
		if fault == "record-implicit" {
			v["affixes"] = []any{snapshotObject{"group": "implicit", "id": "Synthetic2", "rolls": []int{7}}}
		}
	case "record-stack", "record-merge", "record-quantity", "record-special":
		v = snapshotObject{"metadataKey": "Test/S", "baseName": "示例", "identification": "UNKNOWN"}
		if fault != "record-special" {
			v["stackCount"] = 10
		}
	case "record-unknown":
		v["identification"] = "UNKNOWN"
	}
	return v
}

func (f *merchantFlow) memoryMock(id string, in snapshotObject) (json.RawMessage, error) {
	o := snapshotObject{"processId": 7}
	if id == "poe2/stash-page-memory" && in["inspectAt"] != nil {
		f.tipReads++
		q := in["inspectAt"].(snapshotObject)
		if (in["surface"] == "STASH" && (q["row"] != int64(2) || q["column"] != int64(3))) || (in["surface"] == "BACKPACK" && (q["row"] != int64(1) || q["column"] != int64(1))) {
			return nil, fmt.Errorf("wrong tooltip origin %v", in)
		}
		id = "poe2/stash-page-read"
	}
	switch id {
	case "poe2/stash-page-memory":
		if in["surfaceOnly"] != true || in["surface"] != f.panel {
			return nil, fmt.Errorf("unexpected probe")
		}
		o["status"] = "SURFACE_VISIBLE"
		if f.fault == "record-stash-hidden" || (f.fault == "record-hidden" && f.panel == "SHOP") {
			o["status"] = "SURFACE_HIDDEN"
		}
	case "poe2/stash-move":
		o["observedX"], o["observedY"] = in["x"], in["y"]
	case "poe2/snapshot-panel":
		o["panel"], o["selected"], o["layout"], o["inputMode"], o["tabCount"], o["capturedAt"] = "STASH", 4, "NORMAL", "KEYBOARD", 18, f.stamp()
		if f.fault == "record-page" {
			o["selected"] = 5
		}
	case "poe2/withdraw-item":
		if f.withdraw != 0 || in["x"] != int64(198) || in["y"] != int64(273+70*((f.height-1)/2)) {
			return nil, fmt.Errorf("unexpected withdrawal %v", in)
		}
		f.withdraw++
		o["ctrlVerified"], o["released"], o["screenX"], o["screenY"] = true, true, in["x"], in["y"]
	case "poe2/stash-page-read":
		if in["details"] != true {
			return nil, fmt.Errorf("missing evidence")
		}
		o["status"], o["source"], o["surface"] = "PARTIAL_ITEMS", "process-memory", in["surface"]
		target := visibleOrderIdentity(f.fault)
		target["width"], target["height"] = 2, f.height
		if strings.HasPrefix(f.fault, "record-tip") {
			if in["inspectAt"] == nil {
				if !strings.HasPrefix(f.fault, "record-tip-marker") {
					target["identification"] = "UNKNOWN"
					delete(target, "affixes")
					delete(target, "name")
				}
				delete(target, "corrupted")
			} else if f.fault == "record-tip-marker-lost" || f.fault == "record-tip-source" && f.tipReads == 1 || f.fault == "record-tip-delivery" && f.tipReads == 2 || f.fault == "record-tip-quick" && f.tipReads == 5 {
				delete(target, "corrupted")
			}
		}
		retained := snapshotObject{"row": 5, "column": 12, "width": 1, "height": 1, "metadataKey": "Test/P", "identification": "UNKNOWN"}
		items := []snapshotObject{retained}
		if f.fault == "record-merge" && in["surface"] == "BACKPACK" {
			retained["metadataKey"] = "Test/S"
			retained["stackCount"] = 2
		}
		if in["surface"] == "STASH" {
			if f.fault == "record-twins" || f.fault == "record-wrong-twin" {
				twin := visibleOrderIdentity(f.fault)
				twin["row"], twin["column"], twin["width"], twin["height"] = 2, 7, 2, 3
				if f.fault == "record-wrong-twin" && f.withdraw > 0 {
					twin["column"] = 3
				}
				items = append(items, twin)
			}
			o["geometry"] = "12x12"
			if f.withdraw == 0 {
				target["row"], target["column"] = 2, 3
				if f.fault == "record-source" {
					target["itemLevel"] = 77
				}
				items = append(items, target)
				if f.fault == "record-duplicate" {
					items = append(items, syntheticIdentityAt(2, 3))
				}
			}
		} else {
			o["geometry"] = "12x5"
			if f.withdraw == 1 && f.commands == 0 {
				target["row"], target["column"] = 1, 1
				if f.fault == "record-multi" {
					items = append(items, syntheticIdentityAt(1, 5))
				}
				if f.fault == "record-quantity" {
					target["stackCount"] = 9
				}
				if f.fault == "record-delta" {
					target["metadataKey"] = "Test/Y"
				}
				if f.fault == "record-swap" && f.apply == 1 {
					target["itemLevel"] = 81
				}
				items = append(items, target)
			}
			if f.commands > 0 && f.fault == "record-post" {
				retained["metadataKey"] = "Test/Z"
			}
		}
		o["items"] = items
	default:
		return nil, fmt.Errorf("disallowed %v", id)
	}
	return json.Marshal(o)
}

func syntheticIdentityAt(r, c int) snapshotObject {
	v := syntheticIdentity()
	v["row"], v["column"], v["width"], v["height"] = r, c, 2, 3
	return v
}

func TestMerchantMemoryDelivery(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, e := Load(filepath.Join(root, "merchant-sell"))
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		fault, want        string
		withdraw, commands int
	}{
		{"record-tip", "SUBMITTED", 1, 4}, {"record-tip-short", "SUBMITTED", 1, 4},
		{"record-tip-marker", "SUBMITTED", 1, 4},
		{"record-tip-marker-lost", "MEMORY_TIP_CHANGED", 0, 0},
		{"record-tip-source", "MEMORY_TIP_CHANGED", 0, 0},
		{"record-tip-delivery", "MEMORY_TIP_CHANGED", 1, 0},
		{"record-tip-quick", "LIST_MEMORY_IDENTITY", 1, 0},
		{"record-plain", "SUBMITTED", 1, 4},
		{"record-implicit", "SUBMITTED", 1, 4},
		{"record-twins", "SUBMITTED", 1, 4},
		{"record-wrong-twin", "MEMORY_SOURCE_DELTA", 1, 0},
		{"record-special", "SUBMITTED", 1, 4},
		{"record-stack", "SUBMITTED", 1, 4},
		{"record-merge", "MEMORY_STACK_MERGE", 0, 0},
		{"record-multi", "MEMORY_DELTA", 1, 0},
		{"record-quantity", "MEMORY_DELTA", 1, 0},
		{"record-unknown", "MEMORY_INCOMPLETE", 0, 0},
		{"record-ok", "SUBMITTED", 1, 4}, {"record-hidden", "MERCHANT_ROUTE_SHOP_HIDDEN", 1, 0}, {"record-stash-hidden", "MERCHANT_ROUTE_NO_STASH", 0, 0}, {"record-source", "MEMORY_IDENTITY", 0, 0}, {"record-page", "MEMORY_PAGE", 0, 0}, {"record-duplicate", "MEMORY_DUPLICATE", 0, 0}, {"record-delta", "MEMORY_DELTA", 1, 0}, {"record-swap", "LIST_MEMORY_IDENTITY", 1, 0}, {"record-post", "MEMORY_RESTORE", 1, 4},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			f := &merchantFlow{merchantUI: merchantUI{height: 3, amount: 3, root: root, fault: tc.fault}, panel: "HUD", preserve: true}
			if tc.fault == "record-tip-short" {
				f.height = 2
			}
			in := snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "confirmation": "LIST_EXACT_STASH_ITEM", "preserveBag": true, "price": snapshotObject{"amount": 3, "currency": "exalted"}, "item": snapshotObject{"layout": "NORMAL", "tabIndex": 4, "tabCount": 18, "row": 2, "column": 3, "width": 2, "height": f.height, "memoryIdentity": visibleOrderIdentity(tc.fault)}}
			raw, _ := json.Marshal(in)
			in = nil
			json.Unmarshal(raw, &in)
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, f, &fixtureReporter{})
			if (tc.fault == "record-tip" || tc.fault == "record-tip-short") && f.tipReads != 5 {
				t.Fatal("tip reads", f.tipReads, err)
			}
			if (err == nil) != (tc.want == "SUBMITTED") || !strings.Contains(string(out)+fmt.Sprint(err), tc.want) || f.withdraw != tc.withdraw || f.commands != tc.commands || f.gearCopies != 0 {
				t.Fatal(err, string(out), f.withdraw, f.commands, f.gearCopies)
			}
		})
	}
}
