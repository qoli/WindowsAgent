package streamaction

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

type cancelEditorUI struct {
	snapshotUI
	delay                      time.Duration
	staleAt                    int
	fault                      string
	keys, reads, pages, clicks int
}

func (u *cancelEditorUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	r := snapshotObject{"processId": 7, "capturedAt": u.stamp(), "source": "resident-wgc"}
	switch id {
	case "poe2/merchant-ocr":
		u.reads++
		if u.staleAt != 0 {
			u.delay += 2218 * time.Millisecond
			if u.reads == u.staleAt {
				u.delay += 3 * time.Second
			}
		}
		line := func(x, y int, text string) snapshotObject {
			return snapshotObject{"text": text, "detectionConfidence": 0.9, "recognitionConfidence": 0.99, "points": []snapshotObject{{"x": x - 20, "y": y - 10}, {"x": x + 20, "y": y + 10}}}
		}
		r["width"], r["height"], r["region"], r["source"] = 468, 372, in["region"], "PP-OCRv6/DirectML"
		rows := []snapshotObject{line(233, 10, "你必須先選擇一個買斷價"), line(124, 317, "崇高石"), line(392, 317, "列出物品")}
		if in["region"] == "MENU" {
			r["nativeX"], r["nativeY"] = 1056, 560
			rows = []snapshotObject{line(60, 257, "崇高石"), line(60, 317, "完美崇高石")}
			if u.fault == "short" {
				rows = rows[:1]
			}
			if u.fault == "shift" && u.reads == 4 {
				rows[1]["text"] = "混沌石"
			}
		} else if u.fault == "menu" || u.fault == "shift" || u.fault == "short" {
			rows = []snapshotObject{line(233, 110, "你必須先選擇一個買斷價"), line(124, 311, "崇高石"), line(392, 311, "列出物品")}
			if u.clicks == 0 {
				rows = append(rows, line(124, 341, "崇高石"))
			}
		}
		if u.reads == 2 {
			switch u.fault {
			case "pid":
				r["processId"] = 8
			case "missing":
				rows = rows[1:]
			case "ambiguous":
				rows = append(rows, rows[2])
			case "changed":
				rows[1]["text"] = "混沌石"
			}
		}
		r["regions"] = rows
	case "poe2/merchant-click":
		u.clicks++
		r["screenWidth"], r["screenHeight"], r["x"], r["y"] = 2560, 1440, in["x"], in["y"]
	case "poe2/snapshot-key":
		if in["key"] != "ESCAPE" {
			return nil, fmt.Errorf("wrong key")
		}
		u.keys++
	case "poe2/merchant-state":
		if in["mode"] != "PAGE" {
			return nil, fmt.Errorf("wrong mode")
		}
		u.pages++
		r["state"] = "SHOP"
		if u.fault == "notShop" {
			r["state"] = "UNKNOWN"
		}
	default:
		return nil, fmt.Errorf("unexpected call %s", id)
	}
	return json.Marshal(r)
}

func TestMerchantCancelEditor(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, e := Load(filepath.Join(root, "cancel-merchant-editor"))
	if e != nil {
		t.Fatal(e)
	}
	for _, fault := range []string{"", "pid", "missing", "ambiguous", "changed", "notShop"} {
		u := &cancelEditorUI{fault: fault}
		out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": 7, "height": 4}, u, &fixtureReporter{})
		keys := 0
		if fault == "" || fault == "notShop" {
			keys = 1
		}
		if (err == nil) != (fault == "") || u.keys != keys || fault == "" && u.pages != 2 {
			t.Errorf("fault %q keys %d pages %d out %s err %v", fault, u.keys, u.pages, out, err)
		}
	}
}

func TestMerchantCancelEditorMenu(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, e := Load(filepath.Join(root, "cancel-merchant-editor"))
	if e != nil {
		t.Fatal(e)
	}
	for _, fault := range []string{"menu", "shift", "short"} {
		u := &cancelEditorUI{fault: fault}
		out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": 7, "height": 1, "menuOpen": true}, u, &fixtureReporter{})
		n := 0
		if fault == "menu" {
			n = 1
		}
		if (err == nil) != (n == 1) || u.clicks != n || u.keys != n {
			t.Errorf("%s: clicks=%d keys=%d out=%s err=%v", fault, u.clicks, u.keys, out, err)
		}
	}
}

func TestMerchantCancelEditorBudget(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, e := Load(filepath.Join(root, "cancel-merchant-editor"))
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct{ staleAt, clicks, keys, events int }{{-1, 1, 1, 3}, {4, 0, 0, 0}, {6, 1, 0, 1}} {
		u := &cancelEditorUI{fault: "menu", staleAt: tc.staleAt}
		r := &fixtureReporter{}
		_, err := (Runner{Sleep: immediateSleep, Now: func() time.Time { return time.Unix(0, 0).Add(u.delay) }}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": 7, "height": 1, "menuOpen": true}, u, r)
		if (err == nil) != (tc.staleAt < 0) || u.clicks != tc.clicks || u.keys != tc.keys || len(r.types) != tc.events {
			t.Errorf("%v: clicks=%d keys=%d events=%d err=%v", tc, u.clicks, u.keys, len(r.types), err)
		}
	}
}
