package streamaction

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type saleNumberFixture struct {
	vendorUI
	action  string
	numbers []string
}

func (v *saleNumberFixture) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	raw, err := v.vendorUI.Call(ctx, id, in)
	if err != nil || id != v.action {
		return raw, err
	}
	var o snapshotObject
	if err = json.Unmarshal(raw, &o); err != nil {
		return nil, err
	}
	var boxes []snapshotObject
	for _, number := range v.numbers {
		box := textBox(335, 34, 28, number)
		if id == "poe2/vendor-gold" {
			box = textBox(27, 11, 60, number)
		}
		boxes = append(boxes, box)
	}
	o["regions"] = boxes
	return json.Marshal(o)
}

func TestPoE2SaleNumeric(t *testing.T) {
	pkg := loadPoE2Stream(t, "vendor-sale")
	for _, tc := range []struct {
		name, action string
		numbers      []string
		want         string
	}{
		{"grouped", "vendor-gold", []string{"81,445"}, ""},
		{"fullwidth", "vendor-price-top", []string{"８２"}, ""},
		{"mixed", "vendor-price-top", []string{"8２"}, ""},
		{"other decimal script", "vendor-price-top", []string{"٨٢"}, "VENDOR_NUMBER_UNCERTAIN"},
		{"fullwidth balance", "vendor-gold", []string{"８１,４４５"}, ""},
		{"conflict", "vendor-price-top", []string{"82", "８３"}, "VENDOR_NUMBER_AMBIGUOUS"},
		{"same amount twice", "vendor-price-top", []string{"８２", "82"}, "VENDOR_NUMBER_AMBIGUOUS"},
		{"fullwidth thousands", "vendor-gold", []string{"８１，４４５"}, ""},
		{"mixed thousands", "vendor-gold", []string{"8１，４4５"}, ""},
		{"malformed thousands", "vendor-gold", []string{"８１，４５"}, "VENDOR_NUMBER_UNCERTAIN"},
		{"empty group", "vendor-gold", []string{"８１，，４４５"}, "VENDOR_NUMBER_UNCERTAIN"},
		{"other script alongside valid", "vendor-price-top", []string{"８２", "٨٣"}, "VENDOR_NUMBER_UNCERTAIN"},
		{"letter O", "vendor-price-top", []string{"８O"}, "VENDOR_NUMBER_AMBIGUOUS"},
		{"wrong currency", "vendor-price-top", []string{"８２元"}, "VENDOR_NUMBER_AMBIGUOUS"},
		{"fullwidth leading zero", "vendor-price-top", []string{"０８２"}, "VENDOR_NUMBER_UNCERTAIN"},
		{"fullwidth zero", "vendor-price-top", []string{"０"}, "VENDOR_PRICE_RANGE"},
		{"fullwidth cap", "vendor-price-top", []string{"１０，０００，０００"}, "VENDOR_PRICE_RANGE"},
		{"duplicate", "vendor-price-top", []string{"82", "82"}, "VENDOR_NUMBER_AMBIGUOUS"},
		{"bad grouping", "vendor-gold", []string{"81,44"}, "VENDOR_NUMBER_UNCERTAIN"},
		{"leading zero", "vendor-price-top", []string{"082"}, "VENDOR_NUMBER_UNCERTAIN"},
		{"cap", "vendor-price-top", []string{"10000000"}, "VENDOR_PRICE_RANGE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := &saleNumberFixture{vendorUI: vendorUI{state: "SHOP"}, action: "poe2/" + tc.action, numbers: tc.numbers}
			in := snapshotObject{"expectedProcessId": 7, "mode": "PREVIEW", "item": snapshotObject{"inventoryRow": 1, "inventoryColumn": 1, "width": 1, "height": 1, "fingerprint": vendorDigest}, "auditInvocationId": "act_audit", "openInvocationId": "act_open", "modifier": "WIN_AS_CTRL"}
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, v, &fixtureReporter{})
			if v.sales != 0 || v.clicks != 0 {
				t.Fatal("preview dispatched a click")
			}
			if tc.want == "" {
				var quote struct {
					Result                       string
					Price, GoldBefore, GoldAfter int
				}
				if err != nil || json.Unmarshal(out, &quote) != nil || quote.Result != "QUOTED" || quote.Price != 82 || quote.GoldBefore != 81445 || quote.GoldAfter != 81445 {
					t.Fatalf("preview: %s %v", out, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %s, got %v", tc.want, err)
			}
		})
	}
}

// Both stash workflows use DIRECT. Check the embedded parser without
// introducing a price read into those workflows.
func TestPoE2SaleNumericCopies(t *testing.T) {
	var reference string
	for _, name := range []string{"vendor-sale", "stash-sale", "stash-sale-batch"} {
		loadPoE2Stream(t, name)
		data, err := os.ReadFile(filepath.Join("../../Rules/PathOfExileSteam.exe/Actions", name, "main.star"))
		if err != nil {
			t.Fatal(err)
		}
		_, rest, ok := strings.Cut(string(data), "def sale_numeric(")
		body, end, found := strings.Cut(rest, "def sale_balance(")
		if !ok || !found || end == "" || body == "" {
			t.Fatalf("%s missing numeric parser", name)
		}
		if reference != "" && body != reference {
			t.Fatalf("%s numeric parser differs from vendor-sale", name)
		}
		reference = body
	}
}
