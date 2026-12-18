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
	snapshotUI
	state, fault                string
	sales, parks, dialogueReads int
	cancel                      context.CancelFunc
	clicker, quick              *pointeraction.Package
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
		if v.state == "SHOP" || v.state == "BUYBACK" {
			o["panel"] = "INVENTORY"
		}
		o["inputMode"] = "KEYBOARD"
	case "poe2/observe-vendor":
		o["state"] = v.state
		if in["mode"] == "ANCHOR" || in["mode"] == "LABEL" {
			return nil, fmt.Errorf("legacy text lookup")
		}
		if v.state == "DIALOGUE" && v.fault == "shifted" {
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
		if v.fault != "stalled" {
			switch in["x"] {
			case int64(900), int64(951):
				v.state = "DIALOGUE"
			case int64(1096), int64(1131):
				v.state = "SHOP"
			case int64(1137):
				v.state = "UNKNOWN"
			default:
				return nil, fmt.Errorf("wrong click %v", in)
			}
		}
	case "poe2/inventory-move":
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
		if v.sales == 1 && v.fault == "extra" {
			cells[4] = "OCCUPIED"
		}
		o["cells"] = cells
		o["times"] = []string{v.stamp(), v.stamp(), v.stamp(), v.stamp(), v.stamp(), v.stamp()}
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
			o["evidence"].(snapshotObject)["image"] = snapshotObject{"width": 640, "height": 240}
			boxes := []snapshotObject{}
			if v.state == "UNKNOWN" {
				boxes = append(boxes, textBox(190, 88, 100, "多里亞尼"))
			}
			o["regions"] = boxes
		}
		if id == "poe2/vendor-dialogue" {
			o["evidence"].(snapshotObject)["image"] = snapshotObject{"width": 408, "height": 360}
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
			if tc.mode == "APPLY" || tc.mode == "PREVIEW" {
				p = sale
				in["item"] = snapshotObject{"inventoryRow": 1, "inventoryColumn": 1, "width": 1, "height": 1, "fingerprint": vendorDigest}
				in["auditInvocationId"] = "act_audit"
				in["openInvocationId"] = "act_open"
				in["modifier"] = "WIN_AS_CTRL"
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
		return json.Marshal(snapshotObject{"processId": 7, "source": "resident-wgc", "cells": cells, "times": []string{a.stamp(), a.stamp(), a.stamp(), a.stamp(), a.stamp(), a.stamp()}})
	case "poe2/stash-footprint":
		if in["layout"] != "BACKPACK" || in["checkOrigin"] != true {
			return nil, fmt.Errorf("unguarded footprint")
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
		if a.fault == "missing" {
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
