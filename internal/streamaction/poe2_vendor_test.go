package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/ocrregionsaction"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
)

const vendorDigest = "aaaaaaaabbbbbbbbccccccccddddddddeeeeeeeeffffffff0000000011111111"

type vendorUI struct {
	postFrames int
	snapshotUI
	state, fault                            string
	sales, parks, dialogueReads, labelReads int
	cancel                                  context.CancelFunc
	clicker, quick                          *pointeraction.Package
}

func (v *vendorUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	t := v.stamp()
	o := snapshotObject{"capturedAt": t, "processId": 7, "source": "resident-wgc"}
	switch id {
	case "poe2/locate-text", "poe2/vendor-trade":
		root, _ := filepath.Abs(filepath.Join("../../Rules/PathOfExileSteam.exe/Actions", strings.TrimPrefix(id, "poe2/")))
		pkg, err := Load(root)
		if err != nil {
			return nil, err
		}
		return (Runner{Sleep: immediateSleep}).Run(ctx, pkg, in, v, &fixtureReporter{})
	case "poe2/observe-ui":
		o["panel"] = "HUD"
		if v.fault == "panel-change" && v.dialogueReads > 0 {
			o["panel"] = "INVENTORY"
		}
		if v.state == "SHOP" || v.state == "BUYBACK" {
			o["panel"] = "INVENTORY"
		}
		o["inputMode"] = "KEYBOARD"
	case "poe2/observe-vendor":
		o["state"] = v.state
		if in["mode"] == "ANCHOR" || in["mode"] == "LABEL" {
			return nil, fmt.Errorf("legacy text lookup")
		}
		if v.state == "DIALOGUE" && (v.fault == "shifted" || v.fault == "right-goodbye") {
			o["state"] = "UNKNOWN"
		}
		if in["mode"] == "QUOTE" && v.state == "SHOP" && v.fault != "coin" {
			o["state"] = "QUOTE"
		}
		if v.fault == "pid" {
			o["processId"] = 8
		}
	case "poe2/vendor-click":
		if err := v.clicker.ValidateInput(in); err != nil {
			return nil, err
		}
		if v.fault == "shifted" && (in["x"] != int64(1131) || in["y"] != int64(606)) {
			return nil, fmt.Errorf("expected measured position, got %v", in)
		}
		v.clicks++
		if v.fault == "lost-goodbye" {
			return nil, fmt.Errorf("missing receipt")
		}
		if v.fault != "stalled" {
			switch in["x"] {
			case int64(936):
				if in["y"] != int64(234) {
					return nil, fmt.Errorf("bad lower label %v", in)
				}
				v.state = "DIALOGUE"
			case int64(802), int64(952):
				if (v.fault == "upper" && in["y"] != int64(82)) || (v.fault == "prior" && in["y"] != int64(210)) {
					return nil, fmt.Errorf("bad label %v", in)
				}
				v.state = "DIALOGUE"
			case int64(657), int64(900), int64(951):
				v.state = "DIALOGUE"
			case int64(1096), int64(1131):
				v.state = "SHOP"
			case int64(1207):
				if in["y"] != int64(702) {
					return nil, fmt.Errorf("bad goodbye %v", in)
				}
				v.state = "UNKNOWN"
			case int64(1137):
				v.state = "UNKNOWN"
			default:
				return nil, fmt.Errorf("wrong click %v", in)
			}
		}
	case "poe2/inventory-move":
		o["observedX"], o["observedY"] = in["x"], in["y"]
		if in["x"] == int64(2170) {
			v.parks++
		}
		if v.fault == "cancel" && in["x"] == int64(1731) {
			v.cancel()
		}
	case "poe2/inventory-grid":
		cells := make([]string, 60)
		for i := range cells {
			cells[i] = "EMPTY"
		}
		if v.sales == 0 || v.fault == "bag" {
			cells[0] = "OCCUPIED"
		}
		if v.fault == "unknown" {
			cells[3] = "UNKNOWN"
		}
		if v.sales > 0 {
			v.postFrames++
			switch v.fault {
			case "fade", "stick":
				if v.postFrames == 1 || v.fault == "stick" {
					cells[0] = "UNKNOWN"
				}
			case "delay":
				if v.postFrames < 3 {
					cells[0] = "OCCUPIED"
				}
			case "foreign":
				if v.postFrames == 1 {
					cells[2] = "OCCUPIED"
				}
			}
		}
		if v.sales == 1 && v.fault == "extra" {
			cells[4] = "OCCUPIED"
		}
		o["cells"] = cells
		o["times"] = []string{v.stamp()}
	case "poe2/stash-footprint":
		o["width"], o["height"] = 1, 1
		if v.fault == "shape" {
			o["width"] = 0
		}
	case "poe2/gear-copy":
		o["sections"] = [][]string{{"物品等級: 15"}}
		o["status"] = "FRESH"
		o["fields"] = []string{"護符", "中", "解凍護符"}
		o["fingerprint"] = vendorDigest
		if v.fault == "swap" {
			o["fingerprint"] = strings.Repeat("b", 64)
		}
	case "poe2/vendor-quick-click":
		if err := v.quick.ValidateInput(in); err != nil {
			return nil, err
		}
		if in["x"] != int64(1731) || in["y"] != int64(823) || in["modifier"] != "WIN_AS_CTRL" {
			return nil, fmt.Errorf("wrong sale %v", in)
		}
		v.sales++
		if v.fault == "lost" {
			return nil, fmt.Errorf("lost contact")
		}
	case "poe2/nameplate-text", "poe2/vendor-dialogue", "poe2/vendor-gold", "poe2/vendor-price-top":
		w, h := 108, 52
		text := "81,445"
		if v.sales == 1 && v.fault != "gold" {
			text = "81,527"
		}
		if v.fault == "max-balance" {
			text = "999,999,917"
			if v.sales == 1 {
				text = "999,999,999"
			}
		}
		if v.fault == "overflow" {
			text = "999,999,918"
		}
		box := textBox(27, 11, 60, text)
		if id == "poe2/vendor-price-top" {
			w, h = 1152, 224
			box = textBox(335, 34, 28, "82")
			if v.fault == "price" {
				box["text"] = "83"
			}
		}
		o = snapshotObject{"models": snapshotObject{"provider": "DirectML", "adapterIndex": 0, "detectionArtifactId": "ppocrv6-small-det-onnx-official", "recognitionArtifactId": "ppocrv6-small-rec-onnx-official-w480"},
			"evidence": snapshotObject{"capturedAt": t, "image": snapshotObject{"width": w, "height": h}, "frame": snapshotObject{"width": 2560, "height": 1440, "foreground": snapshotObject{"processId": 7, "executableName": "PathOfExileSteam.exe"}}}, "regions": []snapshotObject{box}}
		if id == "poe2/nameplate-text" {
			o["evidence"].(snapshotObject)["image"] = snapshotObject{"width": 832, "height": 304}
			boxes := []snapshotObject{}
			if v.state == "UNKNOWN" {
				v.labelReads++
				x, y := 382, 152
				if strings.HasPrefix(v.fault, "lower-") {
					x, y = 431, 265 // native centre (1249,312)
					if v.fault == "lower-clipped" {
						y = 273
					}
					if v.fault == "lower-moving" && v.labelReads > 1 {
						y += 5
					}
				}
				if v.fault == "upper" {
					x, y = 252, 63
				}
				if v.fault == "upper-edge" {
					x, y = 252, 0
				}
				if v.fault == "upper-out" {
					x, y = 252, 16
				}
				if v.fault == "prior" {
					x, y = 452, 233
				}
				if strings.HasPrefix(v.fault, "left-") {
					x, y = 59, 123
				}
				if v.fault == "left-outside" {
					x = 29
				}
				if v.fault == "left-moving" && v.labelReads > 1 {
					x += 5
				}
				boxes = append(boxes, textBox(x, y, 100, "多里亞尼"))
				if v.fault == "left-duplicate" || v.fault == "lower-duplicate" {
					boxes = append(boxes, textBox(382, 88, 100, "多里亞尼"))
				}
			}
			o["regions"] = boxes
		}
		if id == "poe2/vendor-dialogue" {
			o["evidence"].(snapshotObject)["image"] = snapshotObject{"width": 480, "height": 384}
			ref := snapshotObject{"decisionActionId": "poe2/short-line-crop", "reason": "NO_SHORT_LINE"}
			o["evidence"].(snapshotObject)["lineRefinement"] = ref
			boxes := []snapshotObject{}
			if v.state == "UNKNOWN" {
				option := textBox(227, 270, 120, "購買或販賣物品")
				switch v.fault {
				case "missing-duplicate":
					boxes = []snapshotObject{option, option}
				case "missing-weak":
					option["recognitionConfidence"] = .32
					boxes = []snapshotObject{option}
				case "partial":
					boxes = []snapshotObject{option}
				}
			}
			if v.state == "DIALOGUE" {
				boxes = []snapshotObject{textBox(42, 53, 76, "多里亞尼"), textBox(227, 270, 120, "購買或販賣物品"), textBox(309, 310, 36, "再管")}
				ref["regionIndex"] = 2
				ref["reason"] = "SHORT_LINE"
				ref["observation"] = snapshotObject{"text": "再會", "confidence": 0.99, "model": snapshotObject{"provider": "DirectML", "adapterIndex": 0, "artifactId": "ppocrv6-small-rec-onnx-official-w480"}, "evidence": snapshotObject{"capturedAt": t}}
				v.dialogueReads++
				switch v.fault {
				case "right-goodbye":
					boxes[0] = textBox(110, 70, 76, "多里亞尼")
					boxes[2] = textBox(380, 328, 36, "再管")
				case "wrong-npc":
					boxes[0]["text"] = "安潔"
				case "wrong-pair":
					boxes[2] = textBox(428, 177, 36, "再管")
				case "edge-goodbye":
					boxes[2] = textBox(444, 320, 36, "再管")
				case "moving-goodbye":
					if v.dialogueReads > 1 {
						boxes[2] = textBox(325, 310, 36, "再管")
					}
				case "duplicate-goodbye":
					boxes = append(boxes, textBox(369, 321, 36, "再會"))
				case "shifted":
					boxes[1] = textBox(262, 231, 118, " 购买或 贩卖物品 ")
				case "moving":
					if v.dialogueReads > 1 {
						boxes[1] = textBox(250, 270, 120, "購買或販賣物品")
					}
				case "duplicate-option":
					boxes = append(boxes, boxes[1])
				case "weak-option":
					boxes[1]["recognitionConfidence"] = .32
				case "stale-line":
					ref["observation"].(snapshotObject)["evidence"] = snapshotObject{"capturedAt": "2001-01-01T00:00:00Z"}
				case "wrong-line":
					ref["observation"].(snapshotObject)["text"] = "再管"
				}
				if v.fault == "duplicate" {
					boxes = append(boxes, boxes[0])
				}
				if v.fault == "weak" {
					boxes[0]["recognitionConfidence"] = .4
				}
				if v.fault == "misplaced" {
					boxes[1] = textBox(50, 100, 160, "購買或販賣物品")
				}
			}
			o["regions"] = boxes
		}
		if v.fault == "ambiguous" {
			o["regions"] = []snapshotObject{box, box}
		}
	default:
		return nil, fmt.Errorf("unexpected %s", id)
	}
	return json.Marshal(o)
}

func TestVendorActions(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	for _, name := range []string{"nameplate-text", "vendor-dialogue", "vendor-gold", "vendor-price-top", "vendor-price-bottom"} {
		if _, err := ocrregionsaction.Load(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	load := func(n string) *Package {
		p, e := Load(filepath.Join(root, n))
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	trade, sale := load("vendor-trade"), load("vendor-sale")
	ptr := func(n string) *pointeraction.Package {
		p, e := pointeraction.Load(filepath.Join(root, n))
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	click, quick := ptr("vendor-click"), ptr("vendor-quick-click")
	for _, tc := range []struct {
		mode, state, fault, want string
		count                    int
	}{
		{"CLOSE", "SHOP", "lower-label", "HUD", 2},
		{"GOODBYE", "DIALOGUE", "lower-label", "HUD", 1},
		{"OPEN", "UNKNOWN", "lower-label", "SHOP", 2},
		{"OPEN", "UNKNOWN", "lower-clipped", "", 0},
		{"CLOSE", "SHOP", "lower-clipped", "", 2},
		{"OPEN", "UNKNOWN", "lower-moving", "", 0},
		{"CLOSE", "SHOP", "lower-duplicate", "", 2},
		{"OPEN", "UNKNOWN", "lower-duplicate", "", 0},
		{"CLOSE", "SHOP", "left-outside", "HUD", 2},
		{"OPEN", "UNKNOWN", "upper", "SHOP", 2}, {"OPEN", "UNKNOWN", "prior", "SHOP", 2},
		{"OPEN", "UNKNOWN", "upper-edge", "", 0}, {"OPEN", "UNKNOWN", "upper-out", "", 0},
		{"CLOSE", "SHOP", "right-goodbye", "HUD", 2},
		{"GOODBYE", "DIALOGUE", "right-goodbye", "HUD", 1}, {"GOODBYE", "DIALOGUE", "", "HUD", 1},
		{"GOODBYE", "SHOP", "", "", 0}, {"GOODBYE", "UNKNOWN", "", "", 0},
		{"GOODBYE", "DIALOGUE", "wrong-npc", "", 0}, {"GOODBYE", "DIALOGUE", "wrong-pair", "", 0},
		{"GOODBYE", "DIALOGUE", "panel-change", "", 0}, {"GOODBYE", "DIALOGUE", "lost-goodbye", "", 1}, {"GOODBYE", "DIALOGUE", "stalled", "", 1},
		{"GOODBYE", "DIALOGUE", "edge-goodbye", "", 0}, {"GOODBYE", "DIALOGUE", "duplicate-goodbye", "", 0},
		{"GOODBYE", "DIALOGUE", "moving-goodbye", "", 0}, {"GOODBYE", "DIALOGUE", "stale-line", "", 0},
		{"OPEN", "UNKNOWN", "left-label", "SHOP", 2},
		{"OPEN", "UNKNOWN", "left-outside", "", 0},
		{"OPEN", "UNKNOWN", "left-moving", "", 0},
		{"OPEN", "UNKNOWN", "left-duplicate", "", 0},
		{"OPEN", "UNKNOWN", "missing-duplicate", "", 0},
		{"OPEN", "UNKNOWN", "missing-weak", "", 0},
		{"OPEN", "UNKNOWN", "partial", "", 0},
		{"OPEN", "DIALOGUE", "shifted", "SHOP", 1},
		{"OPEN", "DIALOGUE", "moving", "", 0},
		{"OPEN", "DIALOGUE", "duplicate-option", "", 0},
		{"OPEN", "DIALOGUE", "weak-option", "", 0},
		{"DISMISS", "SHOP", "stale-line", "", 1},
		{"DISMISS", "SHOP", "wrong-line", "", 1},
		{"OPEN", "DIALOGUE", "", "SHOP", 1}, {"CHECK", "DIALOGUE", "", "DIALOGUE", 0}, {"OPEN", "UNKNOWN", "weak", "", 1}, {"OPEN", "UNKNOWN", "duplicate", "", 1}, {"OPEN", "UNKNOWN", "misplaced", "", 1}, {"OPEN", "UNKNOWN", "", "SHOP", 2}, {"DISMISS", "SHOP", "", "HUD", 2}, {"DISMISS", "BUYBACK", "", "HUD", 2}, {"DISMISS", "UNKNOWN", "", "", 0}, {"DISMISS", "SHOP", "weak", "", 1}, {"CLOSE", "BUYBACK", "", "HUD", 2}, {"OPEN", "UNKNOWN", "stalled", "", 1}, {"OPEN", "UNKNOWN", "pid", "", 0},
		{"DIRECT", "SHOP", "fade", "", 1}, {"DIRECT", "SHOP", "delay", "", 1}, {"DIRECT", "SHOP", "stick", "", 1}, {"DIRECT", "SHOP", "foreign", "", 1},
		{"APPLY", "SHOP", "max-balance", "SOLD", 1}, {"APPLY", "SHOP", "overflow", "", 0},
		{"PREVIEW", "SHOP", "", "QUOTED", 0}, {"APPLY", "SHOP", "", "SOLD", 1}, {"APPLY", "BUYBACK", "tab", "", 0},
		{"APPLY", "SHOP", "cancel", "", 0}, {"APPLY", "SHOP", "shape", "", 0}, {"APPLY", "SHOP", "unknown", "", 0}, {"APPLY", "SHOP", "swap", "", 0}, {"APPLY", "SHOP", "price", "", 0}, {"APPLY", "SHOP", "coin", "", 0}, {"APPLY", "SHOP", "ambiguous", "", 0}, {"APPLY", "SHOP", "lost", "", 1}, {"APPLY", "SHOP", "gold", "", 1}, {"APPLY", "SHOP", "bag", "", 1}, {"APPLY", "SHOP", "extra", "", 1},
	} {
		t.Run(tc.mode+tc.fault, func(t *testing.T) {
			v := &vendorUI{state: tc.state, fault: tc.fault, clicker: click, quick: quick}
			p := trade
			in := snapshotObject{"expectedProcessId": 7, "mode": tc.mode}
			if tc.mode == "DISMISS" {
				p = load("close-vendor")
				delete(in, "mode")
			}
			if tc.mode == "APPLY" || tc.mode == "PREVIEW" || tc.mode == "DIRECT" {
				p = sale
				in["item"] = snapshotObject{"inventoryRow": 1, "inventoryColumn": 1, "width": 1, "height": 1, "fingerprint": vendorDigest}
				in["auditInvocationId"] = "act_audit"
				in["openInvocationId"] = "act_open"
				in["modifier"] = "WIN_AS_CTRL"
				if tc.mode == "DIRECT" {
					in["confirmation"] = "SELL_ONE_FOR_GOLD"
				}
				if tc.mode == "APPLY" {
					in["expectedPrice"] = 82
					in["expectedGold"] = 81445
					if tc.fault == "max-balance" {
						in["expectedGold"] = 999999917
					}
					if tc.fault == "overflow" {
						in["expectedGold"] = 999999918
					}
					in["confirmation"] = "SELL_ONE_FOR_GOLD"
					in["previewInvocationId"] = "act_preview"
					in["reviewedAt"] = "1970-01-01T00:00:00Z"
				}
			}
			rep := &fixtureReporter{}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			v.cancel = cancel
			result, err := (Runner{Sleep: immediateSleep}).Run(ctx, p, in, v, rep)
			if v.sales == 1 && tc.fault != "lost" && (tc.mode == "DIRECT" || tc.mode == "APPLY") && v.postFrames != 1 {
				t.Fatalf("expected one final inventory observation, got %d, err=%v", v.postFrames, err)
			}
			reasons := map[string]string{"missing-duplicate": "VENDOR_AMBIGUOUS", "missing-weak": "VENDOR_UNCERTAIN", "weak-option": "VENDOR_UNCERTAIN", "partial": "VENDOR_DIALOGUE_MISSING"}
			if reason := reasons[tc.fault]; reason != "" && (err == nil || !strings.Contains(err.Error(), reason)) {
				t.Fatalf("want %s with no nameplate click, got %v", reason, err)
			}
			if tc.fault == "overflow" && (err == nil || !strings.Contains(err.Error(), "VENDOR_GOLD_RANGE")) {
				t.Fatalf("expected pre-click range rejection, sales=%d err=%v", v.sales, err)
			}
			if (v.fault == "swap" || v.fault == "cancel") && v.parks != 2 {
				t.Fatalf("expected parking after failure, got %d", v.parks)
			}
			pending, sold := 0, 0
			for _, raw := range rep.payloads {
				if p != sale && (strings.Contains(string(raw), `"price"`) || strings.Contains(string(raw), `"gold"`)) {
					t.Fatalf("unobserved amounts in %s", raw)
				}
				var e struct{ Phase string }
				if err := json.Unmarshal(raw, &e); err != nil {
					t.Fatal(err)
				}
				if e.Phase == "SALE_PENDING" {
					pending++
				}
				if e.Phase == "SOLD" {
					sold++
				}
			}
			if pending != v.sales || (sold == 1) != (tc.want == "SOLD") {
				t.Fatalf("pending %d sold %d", pending, sold)
			}
			if (err == nil) != (tc.want != "") || v.clicks+v.sales != tc.count || !strings.Contains(string(result), tc.want) {
				t.Fatalf("clicks=%d sales=%d err=%v out=%s", v.clicks, v.sales, err, result)
			}
		})
	}
}

type auditUI struct {
	vendorUI
	grids  int
	copies int
}

func (a *auditUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	switch id {
	case "poe2/inventory-grid":
		a.grids++
		cells := make([]string, 60)
		for i := range cells {
			cells[i] = "EMPTY"
		}
		for _, i := range []int{0, 1, 2, 12, 13} {
			cells[i] = "OCCUPIED"
		}
		if strings.HasPrefix(a.fault, "single-") {
			cells[2] = "EMPTY"
			cells[24] = "OCCUPIED"
			cells[25] = "UNKNOWN"
			switch a.fault {
			case "single-belt":
				for _, i := range []int{12, 13, 24, 25} {
					cells[i] = "EMPTY"
				}
				cells[1] = "UNKNOWN"
			case "single-outside":
				cells[26] = "UNKNOWN"
			case "single-hole":
				cells[25] = "EMPTY"
			case "single-ring":
				for _, i := range []int{1, 12, 13, 24, 25} {
					cells[i] = "EMPTY"
				}
				cells[0] = "UNKNOWN"
			}
		}
		if a.fault == "covered" {
			cells[0] = "UNKNOWN"
			cells[13] = "UNKNOWN"
		}
		if a.fault == "unknown" {
			cells[59] = "UNKNOWN"
		}
		if a.fault == "changed" && a.grids == 3 {
			cells[0] = "EMPTY"
		}
		return json.Marshal(snapshotObject{"processId": 7, "source": "resident-wgc", "cells": cells, "times": []string{a.stamp()}})
	case "poe2/stash-footprint":
		if in["layout"] != "BACKPACK" || in["checkOrigin"] != true {
			return nil, fmt.Errorf("unguarded footprint")
		}
		if strings.HasPrefix(a.fault, "single-") {
			w, h := 2, 3
			if a.fault == "single-belt" {
				h = 1
			}
			if a.fault == "single-ring" {
				w, h = 1, 1
			}
			if in["row"] != int64(1) || in["column"] != int64(1) {
				w, h = 0, 0
			}
			return json.Marshal(snapshotObject{"processId": 7, "capturedAt": a.stamp(), "width": w, "height": h})
		}
		n := 1
		if in["column"] == int64(1) {
			n = 2
		}
		if a.fault == "shape" || a.fault == "unknown" && in["column"] == int64(12) {
			n = 0
		}
		return json.Marshal(snapshotObject{"processId": 7, "capturedAt": a.stamp(), "width": n, "height": n})
	case "poe2/gear-copy":
		a.copies++
		if strings.HasPrefix(a.fault, "single-") && a.fault != "single-missing" {
			if a.fault == "single-belt" || a.fault == "single-body" {
				kind := "腰帶"
				if a.fault == "single-body" {
					kind = "胸甲"
				}
				return json.Marshal(snapshotObject{"status": "FRESH", "fields": []string{kind, "魔法", "測試的裝備"}, "fingerprint": vendorDigest, "sections": [][]string{{}, {"物品等級: 15"}}})
			}
			fields := []string{"胸甲", "傳奇", "幽暗之衣"}
			if a.fault == "single-ring" {
				fields = []string{"戒指", "稀有", "測試"}
			}
			return json.Marshal(snapshotObject{"status": "FRESH", "fields": fields, "fingerprint": vendorDigest, "sections": [][]string{{"基底"}, {"物品等級: 15"}}})
		}
		if a.fault == "missing" || a.fault == "single-missing" {
			return json.Marshal(snapshotObject{"status": "NO_UPDATE"})
		}
		return json.Marshal(snapshotObject{"status": "FRESH", "fields": []string{"手套", "稀有", "同名"}, "fingerprint": vendorDigest, "sections": [][]string{{"基底"}, {"物品等級: 15"}}})
	case "poe2/inventory-move":
		return json.Marshal(snapshotObject{})
	default:
		return nil, fmt.Errorf("unexpected %s", id)
	}
}
func TestBackpackAudit(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/backpack-audit")
	p, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		fault, want string
		items       int
	}{
		{"", "COMPLETE", 2}, {"covered", "COMPLETE", 2}, {"unknown", "PARTIAL", 2}, {"missing", "PARTIAL", 0}, {"shape", "PARTIAL", 0}, {"changed", "", 0},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			a := &auditUI{}
			a.fault = tc.fault
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), p, snapshotObject{"expectedProcessId": 7, "modifier": "WIN_AS_CTRL"}, a, &fixtureReporter{})
			if tc.want == "" {
				if err == nil || !strings.Contains(err.Error(), "AUDIT_CHANGED") {
					t.Fatal(err)
				}
				return
			}
			var got struct {
				Result string
				Items  []snapshotObject
			}
			if err != nil || json.Unmarshal(out, &got) != nil || got.Result != tc.want || len(got.Items) != tc.items {
				t.Fatal(err, string(out))
			}
			if tc.items == 2 && (a.copies != 2 || got.Items[1]["inventoryColumn"] != float64(3)) {
				t.Fatal(string(out))
			}
		})
	}
}

func TestBackpackAuditEvidence(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/backpack-audit")
	pkg, e := Load(root)
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		fault         string
		index         int
		raw, resolved string
		sole          bool
	}{
		{"single-belt", 1, "UNKNOWN", "OCCUPIED", true}, {"single-body", 25, "UNKNOWN", "OCCUPIED", true},
		{"single-gloom", 25, "UNKNOWN", "OCCUPIED", true},
		{"single-ring", 0, "UNKNOWN", "OCCUPIED", true},
		{"single-outside", 26, "UNKNOWN", "UNKNOWN", false},
		{"single-missing", 25, "UNKNOWN", "UNKNOWN", false},
		{"single-hole", 25, "EMPTY", "EMPTY", false},
		{"covered", 13, "UNKNOWN", "OCCUPIED", false},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			a := &auditUI{}
			a.fault = tc.fault
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": 7, "modifier": "CTRL"}, a, &fixtureReporter{})
			var got struct {
				Cells, Occupancy []string
				SoleItem         bool
				Result           string
			}
			if err != nil || json.Unmarshal(out, &got) != nil || len(got.Cells) != 60 || len(got.Occupancy) != 60 || got.Cells[tc.index] != tc.raw || got.Occupancy[tc.index] != tc.resolved || got.SoleItem != tc.sole || tc.sole && (got.Result != "COMPLETE" || a.copies != 1) {
				t.Fatal(err, string(out))
			}
		})
	}
}
