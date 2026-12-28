package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/internal/ocrregionsaction"
)

type merchantReaderProbe struct {
	merchantUI
	want string
}

func (u *merchantReaderProbe) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if id != u.want || len(in) != 0 {
		return nil, fmt.Errorf("expected %s without inputs, got %s %v", u.want, id, in)
	}
	return u.merchantUI.Call(ctx, id, in)
}

// Check the coordinate handoff against the actual finite reader manifests.
// Native tip crops and reference editor crops have different pixel scales.
func TestMerchantOCRReaderContracts(t *testing.T) {
	root, err := filepath.Abs("../../Rules/PathOfExileSteam.exe")
	if err != nil {
		t.Fatal(err)
	}
	pkg := loadPoE2Stream(t, "merchant-ocr")
	for _, region := range strings.Fields("EDITOR EDITOR_TALL MENU SHOP TIP00 TIP01 TIP02 TIP10 TIP11 TIP12 TIP20 TIP21") {
		t.Run(region, func(t *testing.T) {
			id := "merchant-" + strings.ToLower(strings.ReplaceAll(region, "_", "-"))
			cfg, err := ocrregionsaction.LoadForRule(filepath.Join(root, "Actions", id), root)
			if err != nil {
				t.Fatal(err)
			}
			ui := &merchantReaderProbe{want: "poe2/" + id, merchantUI: merchantUI{height: 2}}
			raw, err := (Runner{}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": 7, "region": region}, ui, &fixtureReporter{})
			if err != nil {
				t.Fatal(err)
			}
			var r struct{ NativeX, NativeY, ScaleNumerator, ScaleDenominator, Width, Height int }
			if err = json.Unmarshal(raw, &r); err != nil {
				t.Fatal(err)
			}
			ref := cfg.ReferenceRegion
			num, den := 1, 1
			if cfg.Sampling == "reference" {
				num, den = 4, 3
			}
			if ui.calls != 1 || ui.commands != 0 || r.ScaleNumerator != num || r.ScaleDenominator != den ||
				r.NativeX*3 != ref.X*4 || r.NativeY*3 != ref.Y*4 ||
				r.Width*num*3 != ref.Width*4*den || r.Height*num*3 != ref.Height*4*den ||
				uint64(r.Width*r.Height) > cfg.MaxPixels {
				t.Fatalf("reader %+v / %s, result %+v", ref, cfg.Sampling, r)
			}
		})
	}
}

// Feed synthetic detections into the real listing and OCR adapters. A
// confident currency word in the wrong place is not a menu selection.
type merchantQuoteProbe struct {
	quickEditorUI
	probe   string
	choices int
}

func (u *merchantQuoteProbe) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	switch id {
	case "poe2/merchant-ocr":
		pkg, err := Load(filepath.Join(u.root, "merchant-ocr"))
		if err != nil {
			return nil, err
		}
		return (Runner{}).Run(ctx, pkg, in, u, &fixtureReporter{})
	case "poe2/merchant-editor", "poe2/merchant-menu":
		raw, err := u.merchantUI.Call(ctx, id, in)
		if err != nil {
			return nil, err
		}
		var report snapshotObject
		if err = json.Unmarshal(raw, &report); err != nil {
			return nil, err
		}
		if id == "poe2/merchant-editor" {
			label := "神聖石"
			if u.choices != 0 && u.probe != "unchanged" {
				label = "混沌石"
			}
			currency := textBox(96, 296, 56, label)
			button := textBox(352, 296, 80, "列出物品")
			small := textBox(10, 296, 24, "50")
			small["detectionConfidence"] = .45
			boxes := []snapshotObject{currency, button, small}
			switch u.probe {
			case "currency-confidence":
				currency["recognitionConfidence"] = .84
			case "split":
				boxes = []snapshotObject{button, textBox(96, 296, 34, "神聖"), textBox(131, 296, 18, "石")}
			case "duplicate":
				boxes = append(boxes, currency)
			case "button":
				button["detectionConfidence"] = .64
			case "shift":
				boxes[0] = textBox(160, 296, 56, label)
			case "provider":
				report["models"].(snapshotObject)["provider"] = "CPU"
			case "crop":
				report["evidence"].(snapshotObject)["image"].(snapshotObject)["width"] = 467
			case "no-number":
				boxes = boxes[:2]
			}
			report["regions"] = boxes
		} else {
			u.menu++
			option := textBox(31, 362, 56, "混沌石")
			boxes := []snapshotObject{textBox(30, 211, 56, "神聖石"), textBox(31, 332, 56, "神聖石"), textBox(29, 392, 94, "高階混沌石"), textBox(29, 422, 94, "完美混沌石")}
			switch u.probe {
			case "prefix-only":
				option["text"] = "高階混沌石"
			case "weak-option":
				option["detectionConfidence"] = .64
			case "two-options":
				boxes = append(boxes, textBox(31, 302, 56, "混沌石"))
			case "no-context":
				boxes = boxes[:1]
			case "drift":
				if u.menu == 2 {
					option = textBox(31, 366, 56, "混沌石")
				}
			case "second-frame":
				if u.menu == 2 {
					option["text"] = "混沌"
				}
			}
			report["regions"] = append(boxes, option)
		}
		return json.Marshal(report)
	case "poe2/merchant-click":
		if in["x"] == int64(851) && in["y"] == int64(797) {
			if u.menu != 2 || u.choices != 0 {
				return nil, fmt.Errorf("unverified menu input")
			}
			u.choices++
			u.currency = "chaos"
			return json.RawMessage("{}"), nil
		}
		if in["x"] == int64(1026) && u.menu != 0 {
			return nil, fmt.Errorf("menu replay")
		}
	case "poe2/merchant-digit", "poe2/merchant-quick-click", "poe2/gear-copy":
		return nil, fmt.Errorf("unexpected input %s", id)
	}
	return u.quickEditorUI.Call(ctx, id, in)
}

func TestMerchantOCRQuoteDecisions(t *testing.T) {
	root, err := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	if err != nil {
		t.Fatal(err)
	}
	pkg := loadPoE2Stream(t, "merchant-list")
	for _, tc := range []struct {
		fault, reason      string
		choices, confirmed int
	}{
		{"weak-number", "SUBMITTED", 1, 1}, {"no-number", "SUBMITTED", 1, 1},
		{"currency-confidence", "OCR_CURRENCY", 0, 0}, {"split", "OCR_CURRENCY", 0, 0}, {"duplicate", "OCR_CURRENCY", 0, 0}, {"shift", "OCR_CURRENCY", 0, 0},
		{"button", "OCR_BUTTON", 0, 0}, {"provider", "MERCHANT_OCR_SOURCE", 0, 0}, {"crop", "MERCHANT_OCR_SOURCE", 0, 0},
		{"prefix-only", "MENU_OPTION", 0, 0}, {"weak-option", "MENU_OPTION", 0, 0}, {"two-options", "MENU_OPTION", 0, 0}, {"second-frame", "MENU_OPTION", 0, 0},
		{"no-context", "MENU_CONTEXT", 0, 0}, {"drift", "MENU_CHANGED", 0, 0},
		{"unchanged", "OCR_CURRENCY", 1, 0}, {"native-mismatch", "EXPECTED_50_GOT_55", 0, 0},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			u := &merchantQuoteProbe{probe: tc.fault}
			u.merchantUI = merchantUI{root: root, height: 1, amount: 50, commands: 2}
			u.currency, u.want, u.typed = "divine", "chaos", "50"
			if tc.fault == "native-mismatch" {
				u.typed = "55"
			}
			base := make([]any, 60)
			for i := range base {
				base[i] = "EMPTY"
			}
			base[59] = "OCCUPIED"
			input := snapshotObject{
				"mode": "QUICK", "confirmation": "CONFIRM_FILLED_QUICK_EDITOR", "modifier": "CTRL", "expectedProcessId": 7, "failedInvocationId": "act_test",
				"inlineAuditAt": "1970-01-01T00:00:00Z", "reviewedAt": "1970-01-01T00:00:01Z", "originalCurrency": "divine", "bagBaseline": base,
				"sourceItem": snapshotObject{"fields": []any{"腰帶", "傳奇", "item"}, "sections": []any{[]any{"base"}, []any{"mod"}}, "fingerprint": vendorDigest},
				"item":       snapshotObject{"inventoryRow": 1, "inventoryColumn": 1, "width": 2, "height": 1, "fingerprint": vendorDigest},
				"price":      snapshotObject{"amount": 50, "currency": "chaos"},
			}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, input, u, &fixtureReporter{})
			if (err == nil) != (tc.confirmed == 1) || !strings.Contains(string(out)+fmt.Sprint(err), tc.reason) || u.choices != tc.choices || u.confirmed != tc.confirmed {
				t.Fatal(u.choices, u.confirmed, string(out), err)
			}
		})
	}
}
