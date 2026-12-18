package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/qoli/WindowsAgent/internal/pointeraction"
	"path/filepath"
	"strings"
	"testing"
)

type quickShop struct {
	snapshotUI
	click         *pointeraction.Package
	item          snapshotObject
	fault         string
	clicks, pages int
}

func (q *quickShop) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if q.clicks > 0 {
		return nil, fmt.Errorf("input after handoff")
	}
	o := snapshotObject{"processId": 7, "source": "resident-wgc", "capturedAt": q.stamp()}
	switch id {
	case "poe2/merchant-state":
		if in["mode"] != "PAGE" {
			return nil, fmt.Errorf("unexpected space scan")
		}
		q.pages++
		o["state"] = "SHOP"
		if q.fault == "page" && q.pages == 2 {
			o["state"] = "UNKNOWN"
		}
	case "poe2/backpack-audit":
		o["verifiedAt"], o["result"], o["modifier"], o["unresolved"], o["soleItem"], o["items"] = q.stamp(), "COMPLETE", in["modifier"], []any{}, q.fault != "extra", []snapshotObject{q.item}
		if q.fault == "pid" {
			o["processId"] = 8
		}
	case "poe2/inventory-move":
	case "poe2/stash-footprint":
		if in["checkOrigin"] != true || in["layout"] != "BACKPACK" {
			return nil, fmt.Errorf("unguarded")
		}
		o["width"], o["height"] = q.item["width"], q.item["height"]
		if q.fault == "shape" {
			o["height"] = 0
		}
	case "poe2/gear-copy":
		o["status"], o["fingerprint"] = "FRESH", vendorDigest
		if q.fault == "swap" {
			o["fingerprint"] = strings.Repeat("d", 64)
		}
	case "poe2/merchant-quick-click":
		if e := q.click.ValidateInput(in); e != nil {
			return nil, e
		}
		q.clicks++
		if q.fault == "lost" {
			return nil, fmt.Errorf("lost receipt")
		}
		o = snapshotObject{"schemaVersion": 1, "button": "LEFT", "backend": "sendinput-pointer", "operation": "ctrl-click-current", "holdMs": 40, "screenWidth": 2560, "screenHeight": 1440, "screenX": in["x"], "screenY": in["y"], "modifier": in["modifier"], "ctrlVerified": true, "released": true}
		if e := q.click.ValidateOutput(o); e != nil {
			return nil, e
		}
	default:
		return nil, fmt.Errorf("unexpected %s", id)
	}
	return json.Marshal(o)
}
func TestMerchantQuickPlace(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, e := Load(filepath.Join(root, "merchant-quick-place"))
	if e != nil {
		t.Fatal(e)
	}
	click, e := pointeraction.Load(filepath.Join(root, "merchant-quick-click"))
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		fault, want string
		clicks      int
	}{
		{"gloom", "UNVERIFIED", 1}, {"ring", "UNVERIFIED", 1}, {"extra", "QUICK_SOURCE", 0}, {"shape", "QUICK_SHAPE", 0}, {"swap", "QUICK_IDENTITY", 0}, {"page", "QUICK_PAGE", 0}, {"pid", "QUICK_STALE", 0}, {"lost", "lost receipt", 1},
	} {
		item := snapshotObject{"inventoryRow": 1, "inventoryColumn": 1, "width": 2, "height": 3, "fingerprint": vendorDigest}
		if tc.fault == "ring" {
			item["width"], item["height"] = 1, 1
		}
		q := &quickShop{click: click, item: item, fault: tc.fault}
		args := snapshotObject{"item": item, "confirmation": "QUICK_PLACE_ONCE", "modifier": "CTRL", "expectedProcessId": 7}
		out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, args, q, &fixtureReporter{})
		if (err == nil) != (tc.want == "UNVERIFIED") || q.clicks != tc.clicks || !strings.Contains(string(out)+fmt.Sprint(err), tc.want) {
			t.Fatal(tc, string(out), err, q.clicks)
		}
	}
}
