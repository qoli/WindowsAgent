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

type merchantUI struct {
	copies     int
	focusReads int
	delay      time.Duration
	snapshotUI
	fault                           string
	height, amount, commands, calls int
	root                            string
}

func (u *merchantUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	u.calls++
	o := snapshotObject{"processId": 7, "capturedAt": u.stamp(), "source": "resident-wgc"}
	ocr := func(w, h int, boxes ...snapshotObject) {
		o = snapshotObject{"models": snapshotObject{"provider": "DirectML", "adapterIndex": 0, "detectionArtifactId": "ppocrv6-small-det-onnx-official", "recognitionArtifactId": "ppocrv6-small-rec-onnx-official-w480"}, "evidence": snapshotObject{"capturedAt": u.stamp(), "image": snapshotObject{"width": w, "height": h}, "frame": snapshotObject{"width": 2560, "height": 1440, "foreground": snapshotObject{"processId": 7, "executableName": "PathOfExileSteam.exe"}}}, "regions": boxes}
	}
	switch id {
	case "poe2/merchant-review":
		pkg, err := Load(filepath.Join(u.root, "merchant-review"))
		if err != nil {
			return nil, err
		}
		return (Runner{Sleep: immediateSleep}).Run(ctx, pkg, in, u, &fixtureReporter{})
	case "poe2/merchant-ocr":
		pkg, err := Load(filepath.Join(u.root, "merchant-ocr"))
		if err != nil {
			return nil, err
		}
		return (Runner{}).Run(ctx, pkg, in, u, &fixtureReporter{})
	case "poe2/merchant-shop":
		label := textBox(210, 27, 50, "商入")
		label["recognitionConfidence"] = 0.31
		ocr(464, 128, label, textBox(93, 78, 50, "商店"))
	case "poe2/merchant-editor":
		u.delay += 3 * time.Second
		dy := (u.height - 2) * 24
		cur := "崇高石"
		if u.fault == "currency" || u.fault == "changed" && u.commands == 3 {
			cur = "神聖石"
		}
		ocr(468, 372, textBox(184, 54-dy, 100, "設定物品價格"), textBox(184, 154-dy, 100, "稀有 護冠 天冠"), textBox(96, 302+dy, 60, cur), textBox(353, 302+dy, 80, "列出物品"))
	case "poe2/merchant-tip20", "poe2/merchant-tip21":
		if u.fault == "ambiguous" {
			ocr(580, 448, textBox(200, 362, 90, "詢求價格"), textBox(201, 361, 90, "詢求價格"))
			break
		}
		ocr(580, 448, textBox(200, 362, 90, "詢求價格"), textBox(173, 408, 24, "1x"), textBox(253, 408, 60, "崇高石"))
	case "poe2/merchant-tip00", "poe2/merchant-tip01", "poe2/merchant-tip02", "poe2/merchant-tip10", "poe2/merchant-tip11", "poe2/merchant-tip12":
		if id == "poe2/merchant-tip00" && u.fault == "lower" {
			ocr(580, 448, []snapshotObject{}...)
			break
		}
		price := fmt.Sprintf("%dx", u.amount)
		if u.fault == "ask" {
			price = "9x"
		}
		number := textBox(371, 271, 24, price)
		if u.fault == "jx" || u.fault == "uncertain" {
			number["text"] = "JX"
			number["recognitionConfidence"] = .585
		}
		currency := "崇高石"
		if u.fault == "wrong-ask-currency" {
			currency = "神聖石"
		}
		ocr(580, 448, textBox(398, 225, 90, "詢求價格"), number, textBox(451, 271, 60, currency))
	case "poe2/merchant-amount":
		y := int64(424)
		if u.fault == "lower" {
			y += 356
		}
		x := int64(763)
		if u.fault == "above" {
			x, y = 373, 561
		}
		if in["headingX"] != x || in["headingY"] != y {
			return nil, fmt.Errorf("wrong heading %v", in)
		}
		o["state"], o["reason"] = []string{"", "ONE", "TWO"}[u.amount], "MATCH"
		if u.fault == "uncertain" {
			o["state"], o["reason"] = "UNKNOWN", "GLYPH"
		}
		if u.fault == "wrong-amount" {
			o["state"] = "TWO"
		}
	case "poe2/merchant-state":
		state := "EMPTY"
		if u.commands == 4 || u.fault == "full" || u.fault == "above" || u.fault == "no-copy" || u.fault == "ambiguous" {
			state = "OCCUPIED"
		}
		if in["mode"] == "EDITOR" {
			if u.fault == "slow" {
				u.delay += 1501 * time.Millisecond
			}
			state = "FOCUSED"
			if u.commands == 2 {
				u.focusReads++
				switch u.fault {
				case "blink", "dark", "unstable":
					state = "BLANK"
					if u.fault == "blink" && u.focusReads == 5 {
						state = "CARET"
					}
					if u.fault == "unstable" && u.focusReads == 2 {
						state = "UNKNOWN"
					}
				}
			}
			if u.commands == 3 {
				state = []string{"", "ONE", "TWO"}[u.amount]
			}
			if u.fault == "digit" && u.commands == 3 {
				state = "UNKNOWN"
			}
		}
		o["state"] = state
		if u.fault == "pid" {
			o["processId"] = 8
		}
	case "poe2/inventory-grid":
		cells := make([]string, 60)
		for i := range cells {
			cells[i] = "EMPTY"
			if i/12 < u.height && i%12 < 2 && (u.commands == 0 || u.fault == "bag") {
				cells[i] = "OCCUPIED"
			}
		}
		o["cells"] = cells
		o["times"] = []string{u.stamp(), u.stamp(), u.stamp(), u.stamp(), u.stamp(), u.stamp()}
	case "poe2/stash-footprint":
		o["width"] = 2
		o["height"] = u.height
	case "poe2/gear-copy", "poe2/merchant-copy":
		if id == "poe2/merchant-copy" {
			u.copies++
		}
		if u.fault == "no-copy" {
			return json.Marshal(snapshotObject{"status": "NO_UPDATE"})
		}
		o["status"] = "FRESH"
		o["fields"] = []string{"頭部", "稀有", "稀有 護冠"}
		o["sections"] = [][]string{{"天冠"}, {"護甲: 20"}}
		o["fingerprint"] = vendorDigest
		if u.fault == "note" && id == "poe2/merchant-copy" {
			o["sections"] = [][]string{{"天冠"}, {"護甲: 20"}, {"Note: ~b/o 1 exalted"}}
		}
		if u.fault == "swap" {
			o["fingerprint"] = strings.Repeat("c", 64)
		}
		if u.fault == "other" && id == "poe2/merchant-copy" {
			o["sections"] = [][]string{{"天冠"}, {"護甲: 21"}}
		}
	case "poe2/merchant-digit":
		if u.commands != 2 || in["key"] != []string{"", "ONE", "TWO"}[u.amount] {
			return nil, fmt.Errorf("wrong digit %v", in)
		}
		u.commands++
	case "poe2/inventory-move", "poe2/merchant-move", "poe2/return-item-click", "poe2/merchant-click":
		pkg, err := pointeraction.Load(filepath.Join(u.root, strings.TrimPrefix(id, "poe2/")))
		if err != nil {
			return nil, err
		}
		if err = pkg.ValidateInput(in); err != nil {
			return nil, err
		}
		if strings.HasSuffix(id, "click") {
			u.commands++
			if u.commands == 4 && (in["x"] != int64(1118) || in["y"] != int64(653+24*(u.height-2))) {
				return nil, fmt.Errorf("wrong confirm")
			}
			if u.fault == "lost" && u.commands == 4 {
				return nil, fmt.Errorf("lost receipt")
			}
		}
	default:
		return nil, fmt.Errorf("unexpected %s", id)
	}
	return json.Marshal(o)
}

func TestMerchantList(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(root, "merchant-list"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		fault, want string
		count       int
	}{
		{"", "LISTED", 4}, {"lower", "LISTED", 4}, {"resume", "LISTED", 4}, {"slow", "EXPIRED_DIGIT", 2}, {"blink", "LISTED", 4}, {"dark", "CARET_TIMEOUT", 2}, {"unstable", "GOT_UNKNOWN", 2}, {"note", "LISTED", 4}, {"preview", "PLANNED", 0}, {"swap", "SOURCE_CHANGED", 0}, {"pid", "STALE", 0}, {"full", "EXPECTED_EMPTY", 0}, {"bag", "PICK_DELTA", 1}, {"currency", "OCR_CURRENCY", 2}, {"changed", "OCR_CURRENCY", 3}, {"digit", "EXPECTED_ONE", 3}, {"lost", "lost receipt", 4}, {"other", "TARGET_CONTENT", 4}, {"ask", "ASK_AMOUNT", 4}, {"jx", "LISTED", 4}, {"uncertain", "ASK_AMOUNT_UNKNOWN", 4}, {"wrong-amount", "ASK_AMOUNT_TWO", 4}, {"wrong-ask-currency", "ASK_CURRENCY", 4},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			u := &merchantUI{root: root, fault: tc.fault, height: 2, amount: 1}
			if tc.fault == "lower" {
				u.height = 3
				u.amount = 2
			}
			in := snapshotObject{"mode": "PREVIEW", "expectedProcessId": 7, "modifier": "CTRL", "auditInvocationId": "act_audit", "item": snapshotObject{"inventoryRow": 1, "inventoryColumn": 1, "width": 2, "height": u.height, "fingerprint": vendorDigest}, "target": snapshotObject{"tab": "6", "row": 1, "column": 5}, "price": snapshotObject{"currency": "exalted", "amount": u.amount}}
			if tc.fault != "preview" {
				in["mode"] = "APPLY"
				in["confirmation"] = "LIST_ONE_FOR_EXALTED"
				in["previewInvocationId"] = "act_preview"
				in["reviewedAt"] = "1970-01-01T00:00:00Z"
			}
			if tc.fault == "resume" {
				u.commands = 2
				in["mode"] = "CONFIRM_EDITOR"
				in["failedInvocationId"] = "act_failed"
				in["confirmation"] = "CONFIRM_OPEN_EDITOR"
				bag := make([]any, 60)
				for i := range bag {
					bag[i] = "EMPTY"
				}
				in["bagAfter"] = bag
				in["sourceItem"] = snapshotObject{"fields": []any{"頭部", "稀有", "稀有 護冠"}, "sections": []any{[]any{"天冠"}, []any{"護甲: 20"}}, "fingerprint": vendorDigest}
			}
			out, e := (Runner{Sleep: immediateSleep, Now: func() time.Time { return time.Unix(0, 0).Add(u.delay) }}).Run(context.Background(), pkg, in, u, &fixtureReporter{})
			if want := map[string]int{"blink": 5, "dark": 5, "unstable": 2}[tc.fault]; want > 0 && u.focusReads != want {
				t.Fatalf("focus samples %d want %d", u.focusReads, want)
			}
			ok := tc.want == "LISTED" || tc.want == "PLANNED"
			if (e == nil) != ok || !strings.Contains(string(out)+fmt.Sprint(e), tc.want) || u.commands != tc.count {
				t.Fatalf("commands=%d output=%s err=%v", u.commands, out, e)
			}
		})
	}
}

func TestMerchantOCR(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions/merchant-ocr")
	pkg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		region      string
		x, y, scale int
	}{
		{"SHOP", 208, 56, 1}, {"EDITOR", 968, 448, 4}, {"TIP00", 320, 184, 1}, {"TIP01", 320, 540, 1}, {"TIP02", 320, 896, 1}, {"TIP10", 796, 184, 1}, {"TIP11", 796, 540, 1}, {"TIP12", 796, 896, 1}, {"TIP20", 128, 184, 1}, {"TIP21", 128, 540, 1},
	} {
		for _, pid := range []int{7, 8} {
			u := &merchantUI{height: 2, amount: 1}
			out, err := (Runner{}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": pid, "region": tc.region}, u, &fixtureReporter{})
			if pid == 8 && err != nil && strings.Contains(err.Error(), "MERCHANT_OCR_SOURCE") {
				continue
			}
			var r struct {
				NativeX, NativeY, ScaleNumerator int
				Region                           string
				Regions                          []struct {
					Text                  string
					RecognitionConfidence float64
				}
			}
			if pid != 7 || err != nil || u.commands != 0 || u.calls != 1 || json.Unmarshal(out, &r) != nil || r.NativeX != tc.x || r.NativeY != tc.y || r.ScaleNumerator != tc.scale || r.Region != tc.region || len(r.Regions) == 0 {
				t.Fatal(tc, string(out), err)
			}
			if tc.region == "SHOP" && (r.Regions[0].Text != "商入" || r.Regions[0].RecognitionConfidence != 0.31) {
				t.Fatal("lost weak OCR evidence")
			}
		}
	}
}

func TestMerchantReview(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(root, "merchant-review"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		fault, want         string
		row, amount, copies int
	}{
		{"above", "OBSERVED", 7, 1, 1}, {"full", "OBSERVED", 1, 2, 1}, {"no-copy", "TARGET_IDENTITY", 1, 1, 1}, {"ambiguous", "ASK_AMBIGUOUS", 7, 1, 1}, {"empty", "EXPECTED_OCCUPIED", 7, 1, 0}, {"pid", "LIST_STALE", 7, 1, 0}, {"bounds", "LIST_BOUNDS", 11, 1, 0},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			u := &merchantUI{root: root, fault: tc.fault, height: 3, amount: tc.amount}
			in := snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "target": snapshotObject{"tab": "6", "row": tc.row, "column": 5}, "height": 3}
			out, e := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, u, &fixtureReporter{})
			if u.commands != 0 || u.copies != tc.copies || (e == nil) != (tc.want == "OBSERVED") || !strings.Contains(string(out)+fmt.Sprint(e), tc.want) {
				t.Fatalf("commands=%d copies=%d output=%s err=%v", u.commands, u.copies, out, e)
			}
			if e == nil {
				var r struct {
					Fingerprint string
					Price       struct {
						Amount   int
						Currency string
					}
				}
				if json.Unmarshal(out, &r) != nil || r.Fingerprint != vendorDigest || r.Price.Amount != tc.amount || r.Price.Currency != "exalted" {
					t.Fatal(string(out))
				}
			}
		})
	}
}
