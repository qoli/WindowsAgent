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
	uniqueClass, uniqueName, uniqueBase  string
	note                                 string
	copies                               int
	focusReads, vacancyReads, digitReads int
	delay                                time.Duration
	snapshotUI
	fault                           string
	height, amount, commands, calls int
	root                            string
}

func (u *merchantUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if id == "poe2/stash-page-read" {
		raw, err := u.Call(ctx, "poe2/inventory-grid", snapshotObject{"layout": "KEYBOARD_FRAME", "expectedProcessId": 7})
		if err != nil {
			return nil, err
		}
		return merchantPatchGrid(raw, u.stamp)
	}
	u.calls++
	width := 2
	if u.fault == "narrow" || u.height == 1 && !strings.Contains(u.fault, "belt") {
		width = 1
	}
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
	case "poe2/merchant-menu":
		ocr(320, 480, textBox(32, 250, 50, "混沌石"))
	case "poe2/merchant-editor-tall":
		y := 302
		if u.fault == "drift-bow" && u.commands == 3 {
			y += 9
		}
		ocr(468, 372, textBox(96, y, 60, "崇高石"), textBox(353, y, 80, "列出物品"))
	case "poe2/merchant-editor":
		u.delay += 3 * time.Second
		dy := []int{0, -6, 0, 24}[u.height]
		cur := "崇高石"
		if u.fault == "currency" || u.fault == "changed" && u.commands == 3 {
			cur = "神聖石"
		}
		ocr(468, 372, textBox(184, 54-dy, 100, "設定物品價格"), textBox(96, 302+dy, 60, cur), textBox(353, 302+dy, 80, "列出物品"))
	case "poe2/merchant-tip20", "poe2/merchant-tip21", "poe2/merchant-tip00", "poe2/merchant-tip01", "poe2/merchant-tip02", "poe2/merchant-tip10", "poe2/merchant-tip11", "poe2/merchant-tip12":
		if u.root != "" {
			return nil, fmt.Errorf("unexpected tooltip OCR")
		}
		ocr(580, 448, textBox(200, 362, 90, "詢求價格"))
	case "poe2/merchant-state":
		state := "EMPTY"
		if u.commands == 4 || u.fault == "r1c7" || u.fault == "left" || u.fault == "full" || u.fault == "above" || u.fault == "no-copy" || u.fault == "ambiguous" {
			state = "OCCUPIED"
		}
		if in["mode"] == "PAGE" || in["mode"] == "QUICK_PAGE" {
			if len(in) != 1 {
				return nil, fmt.Errorf("unexpected footprint %v", in)
			}
			state = "SHOP"
			if u.fault == "wrong-page" {
				state = "UNKNOWN"
			}
		}
		if in["mode"] == "SHOP" && u.commands == 0 {
			u.vacancyReads++
			if u.fault == "vacancy-stuck" || u.fault == "settle" && u.vacancyReads < 3 {
				state = "UNKNOWN"
			}
		}
		if in["mode"] == "EDITOR_BAG" && u.fault == "modal-bag" {
			state = "UNKNOWN"
		}
		if in["mode"] == "EDITOR" {
			if u.fault == "slow" {
				u.delay += 1501 * time.Millisecond
			}
			state = "FOCUSED"
			if u.commands == 2 {
				u.focusReads++
				switch u.fault {
				case "settle", "focus-stuck":
					if u.focusReads < 3 || u.fault == "focus-stuck" {
						state = "UNKNOWN"
					}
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
				state = []string{"", "ONE", "TWO", "THREE"}[u.amount]
			}
			if u.commands == 3 {
				u.digitReads++
			}
			if (u.fault == "digit" || u.fault == "settle" && u.digitReads < 3) && u.commands == 3 {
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
			if i/12 < u.height && i%12 < width && (u.commands == 0 || u.fault == "bag") {
				cells[i] = "OCCUPIED"
			}
		}
		if u.commands == 0 {
			switch u.fault {
			case "inside", "bad-shape", "bad-fingerprint":
				cells[13] = "UNKNOWN"
			case "outside":
				cells[59] = "UNKNOWN"
			case "empty-inside":
				cells[13] = "EMPTY"
			}
		} else if u.fault == "after-pick" || u.fault == "after-list" && u.commands == 4 {
			cells[13] = "UNKNOWN"
		}
		if u.fault == "extra" {
			cells[59] = "OCCUPIED"
		}
		o["cells"] = cells
		o["times"] = []string{u.stamp()}
	case "poe2/stash-footprint":
		o["width"] = width
		o["height"] = u.height
		if u.fault == "bad-shape" {
			o["height"] = 1
		}
	case "poe2/gear-copy", "poe2/merchant-copy":
		if id == "poe2/merchant-copy" {
			u.copies++
			if u.fault == "r1c7" && (in["x"] != int64(478) || in["y"] != int64(250) || in["modifier"] != "WIN_AS_CTRL") {
				return nil, fmt.Errorf("wrong readback origin %v", in)
			}
		}
		if u.fault == "no-copy" || u.fault == "empty" {
			return json.Marshal(snapshotObject{"status": "NO_UPDATE"})
		}
		o["status"] = "FRESH"
		o["fields"] = []string{"頭部", "稀有", "稀有 護冠"}
		o["sections"] = [][]string{{"天冠"}, {"護甲: 20"}}
		if u.height == 1 && u.fault != "unsupported" {
			o["fields"] = []string{"戒指", "稀有", "稀有 戒指"}
			o["sections"] = [][]string{{"金光戒指"}, {"閃電抗性: 20"}}
		}
		if u.uniqueClass != "" {
			o["fields"] = []string{u.uniqueClass, "傳奇", u.uniqueName}
			o["sections"].([][]string)[0][0] = u.uniqueBase
		}
		switch u.fault {
		case "narrow":
			o["fields"] = []string{"未來類別", "未知品質", "測試"}
			o["sections"] = [][]string{{}, {"屬性"}}
		case "rare-bow", "drift-bow", "ten-bow", "wrong-price-bow":
			o["fields"] = []string{"弓", "稀有", "測試 弓"}
			o["sections"] = [][]string{{"重弓"}, {"物理傷害: 20"}}
		case "unique-belt", "missing-base-belt":
			o["fields"] = []string{"腰帶", "傳奇", "測試傳奇"}
			o["sections"] = [][]string{{"皮革腰帶"}, {"護甲: 20"}}
			if u.fault == "missing-base-belt" {
				o["sections"].([][]string)[0] = []string{}
			}
		case "magic-ring", "magic-amulet", "bad-ring", "copy-jewel":
			kind := "戒指"
			if u.fault == "magic-amulet" {
				kind = "項鍊"
			}
			if u.fault == "copy-jewel" {
				kind = "珠寶"
			}
			o["fields"] = []string{kind, "魔法", "測試的" + kind}
			if u.fault != "bad-ring" {
				o["sections"] = [][]string{{}, {"閃電抗性: 20"}}
			}
		case "rare-belt":
			o["fields"] = []string{"腰帶", "稀有", "測試 腰帶"}
		case "magic-belt", "magic-body", "bad-belt":
			kind := "腰帶"
			if u.fault == "magic-body" {
				kind = "胸甲"
			}
			o["fields"] = []string{kind, "魔法", "測試的裝備"}
			if u.fault != "bad-belt" {
				o["sections"] = [][]string{{}, {"護甲: 20"}}
			}
		}
		o["fingerprint"] = vendorDigest
		if u.fault == "bad-fingerprint" {
			o["fingerprint"] = strings.Repeat("b", 64)
		}
		if u.fault == "existing-note" {
			o["sections"] = append(o["sections"].([][]string), []string{"Note: old"})
		}
		if id == "poe2/merchant-copy" && u.fault != "missing" {
			o["fingerprint"] = strings.Repeat("d", 64)
			note := fmt.Sprintf("備註: ~b/o %d exalted", u.amount)
			if u.note != "" {
				note = u.note
			}
			switch u.fault {
			case "note":
				note = "Note: ~b/o 1 exalted"
			case "ask":
				note = "備註: ~b/o 9 exalted"
			case "wrong-amount":
				note = "備註: ~b/o 2 exalted"
			case "wrong-ask-currency":
				note = "備註: ~b/o 1 divine"
			case "suffix":
				note += " extra"
			case "ambiguous":
				o["sections"] = append(o["sections"].([][]string), []string{note})
			case "post-swap":
				o["fingerprint"] = vendorDigest
			}
			o["sections"] = append(o["sections"].([][]string), []string{note})
			if u.fault == "multi" {
				o["sections"].([][]string)[2] = []string{note, note}
			}
		}
		if u.fault == "note-changed" && id == "poe2/merchant-copy" {
			o["sections"].([][]string)[1][0] = "護甲: 21"
		}
		if u.fault == "note-extra" && id == "poe2/merchant-copy" {
			o["sections"] = append(o["sections"].([][]string), []string{"extra"})
		}
		if u.fault == "swap" {
			o["fingerprint"] = strings.Repeat("c", 64)
		}
		if u.fault == "other" && id == "poe2/merchant-copy" {
			o["sections"] = [][]string{{"天冠"}, {"護甲: 21"}}
		}
	case "poe2/merchant-digit":
		if u.amount == 10 {
			if (u.commands != 2 || in["key"] != "ONE") && (u.commands != 3 || in["key"] != "ZERO") {
				return nil, fmt.Errorf("wrong prefix %v", in)
			}
		} else if u.commands != 2 || in["key"] != []string{"", "ONE", "TWO", "THREE"}[u.amount] {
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
			if u.height == 1 && u.commands == 2 && (in["x"] != int64(254) || in["y"] != int64(188)) {
				return nil, fmt.Errorf("wrong one-cell placement")
			}
			if u.commands == 3+len(fmt.Sprint(u.amount)) && (in["x"] != int64(1118) || in["y"] != []int64{0, 647, 653, 677, 701}[u.height]) {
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
		{"", "LISTED", 4}, {"lower", "LISTED", 4}, {"small", "LISTED", 4}, {"magic-ring", "LISTED", 4}, {"magic-amulet", "PLANNED", 0}, {"unique-belt", "LIST_BOUNDS", 0}, {"unsupported", "LISTED", 4}, {"three", "LISTED", 4}, {"inside", "LISTED", 4}, {"bad-shape", "LIST_SHAPE", 0}, {"bad-fingerprint", "SOURCE_CHANGED", 0}, {"outside", "LIST_BAG_UNCERTAIN", 0}, {"empty-inside", "LIST_SOURCE_EMPTY", 0}, {"after-pick", "LIST_BAG_UNCERTAIN", 1}, {"after-list", "LIST_BAG_UNCERTAIN", 4},
		{"extra", "LIST_BAG_NOT_SINGLE", 0}, {"modal-bag", "LIST_EDITOR_BAG", 2}, {"post-swap", "LIST_TARGET_CONTENT", 4}, {"resume", "LISTED", 4}, {"slow", "EXPIRED_DIGIT", 2}, {"settle", "LISTED", 4}, {"vacancy-stuck", "EXPECTED_EMPTY_GOT_UNKNOWN", 0}, {"focus-stuck", "EXPECTED_FOCUSED_GOT_UNKNOWN", 2}, {"blink", "LISTED", 4}, {"dark", "CARET_TIMEOUT", 2}, {"unstable", "GOT_UNKNOWN", 2}, {"note", "LISTED", 4}, {"note-changed", "TARGET_CONTENT", 4}, {"note-extra", "TARGET_CONTENT", 4}, {"preview", "PLANNED", 0}, {"swap", "SOURCE_CHANGED", 0}, {"pid", "STALE", 0}, {"full", "EXPECTED_EMPTY", 0}, {"bag", "PICK_DELTA", 1}, {"currency", "OCR_CURRENCY", 2}, {"changed", "OCR_CURRENCY", 3}, {"digit", "EXPECTED_ONE", 3}, {"lost", "lost receipt", 4}, {"other", "TARGET_CONTENT", 4}, {"ask", "REVIEW_MISMATCH", 4}, {"multi", "NOTE_MISSING", 4}, {"missing", "TARGET_CONTENT", 4}, {"existing-note", "UNSUPPORTED_ITEM", 0}, {"suffix", "NOTE_INVALID", 4}, {"wrong-amount", "REVIEW_MISMATCH", 4}, {"wrong-ask-currency", "REVIEW_MISMATCH", 4},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			u := &merchantUI{root: root, fault: tc.fault, height: 2, amount: 1}
			width := 2
			if tc.fault == "unique-belt" {
				u.height = 1
			}
			if tc.fault == "small" || tc.fault == "unsupported" || tc.fault == "magic-ring" || tc.fault == "magic-amulet" {
				u.height = 1
				u.amount = 3
				width = 1
			}
			if tc.fault == "three" {
				u.amount = 3
			}
			if tc.fault == "lower" {
				u.height = 3
				u.amount = 2
			}
			in := snapshotObject{"mode": "PREVIEW", "expectedProcessId": 7, "modifier": "CTRL", "auditInvocationId": "act_audit", "item": snapshotObject{"inventoryRow": 1, "inventoryColumn": 1, "width": width, "height": u.height, "fingerprint": vendorDigest}, "target": snapshotObject{"tab": "6", "row": 1, "column": 5}, "price": snapshotObject{"currency": "exalted", "amount": u.amount}}
			if tc.fault != "preview" && tc.fault != "magic-amulet" {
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
			if tc.fault == "settle" && (u.focusReads != 3 || u.digitReads != 3 || u.copies != 1) || tc.fault == "vacancy-stuck" && u.vacancyReads != 3 || tc.fault == "focus-stuck" && u.focusReads != 3 || tc.fault == "digit" && u.digitReads != 3 {
				t.Fatal("unexpected read counts", u.vacancyReads, u.focusReads, u.digitReads, u.copies)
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
		{"MENU", 1056, 560, 4}, {"SHOP", 208, 56, 1}, {"EDITOR", 968, 448, 4}, {"TIP00", 320, 184, 1}, {"TIP01", 320, 540, 1}, {"TIP02", 320, 896, 1}, {"TIP10", 796, 184, 1}, {"TIP11", 796, 540, 1}, {"TIP12", 796, 896, 1}, {"TIP20", 128, 184, 1}, {"TIP21", 128, 540, 1},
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
		{"r1c7", "OBSERVED", 1, 1, 1}, {"left", "OBSERVED", 1, 3, 1}, {"above", "OBSERVED", 7, 1, 1}, {"full", "OBSERVED", 1, 2, 1}, {"no-copy", "TARGET_IDENTITY", 1, 1, 1}, {"ambiguous", "NOTE_DUPLICATE", 7, 1, 1}, {"empty", "LIST_TARGET_IDENTITY", 7, 1, 1}, {"wrong-page", "LIST_PAGE_EXPECTED_SHOP", 7, 1, 0}, {"pid", "LIST_STALE", 7, 1, 0}, {"bounds", "LIST_BOUNDS", 11, 1, 0},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			u := &merchantUI{root: root, fault: tc.fault, height: 3, amount: tc.amount}
			column := 5
			if tc.fault == "r1c7" {
				column, u.height = 7, 1
			}
			if tc.fault == "left" {
				column = 11
			}
			in := snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "target": snapshotObject{"tab": "6", "row": tc.row, "column": column}, "height": u.height}
			if tc.fault == "r1c7" {
				in["modifier"] = "WIN_AS_CTRL"
				delete(in, "height")
			}
			out, e := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, u, &fixtureReporter{})
			if tc.fault == "r1c7" && strings.Contains(string(out), `"height"`) {
				t.Fatal("invented dimensions")
			}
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
				if json.Unmarshal(out, &r) != nil || r.Fingerprint != strings.Repeat("d", 64) || r.Price.Amount != tc.amount || r.Price.Currency != "exalted" {
					t.Fatal(string(out))
				}
			}
		})
	}
}

type merchantCloseUI struct {
	dialogue      string
	delay, native time.Duration
	slowSecond    bool
	snapshotUI
	root           string
	states         []string
	clicks, panels int
}

func (u *merchantCloseUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	o := snapshotObject{"processId": 7, "source": "resident-wgc", "capturedAt": u.stamp()}
	switch id {
	case "poe2/merchant-sign":
		if in["kind"] != "DIALOGUE" {
			return nil, fmt.Errorf("unexpected sign")
		}
		o["matched"], o["reason"] = u.dialogue == "MATCH", u.dialogue
	case "poe2/merchant-state":
		if in["mode"] != "CONTEXT" || len(u.states) == 0 {
			return nil, fmt.Errorf("unexpected observation %v", in)
		}
		u.delay += u.native
		if u.slowSecond && len(u.states) == 4 {
			u.delay += 2100 * time.Millisecond
		}
		state := u.states[0]
		u.states = u.states[1:]
		o["state"], o["panel"], o["inputMode"] = state, state, "KEYBOARD"
		if state == "SHOP" {
			o["panel"] = "INVENTORY"
		}
		if state == "CONFLICT" {
			o["state"], o["panel"] = "SHOP", "HUD"
		}
		if state == "PAD" {
			o["state"], o["panel"], o["inputMode"] = "SHOP", "INVENTORY", "CONTROLLER"
		}
	case "poe2/merchant-dismiss":
		u.clicks++
		pkg, e := pointeraction.Load(filepath.Join(u.root, "merchant-dismiss"))
		if e != nil {
			return nil, e
		}
		if e = pkg.ValidateInput(in); e != nil {
			return nil, e
		}
		o["screenWidth"], o["screenHeight"], o["screenX"], o["screenY"] = 2560, 1440, 839, 91
	case "poe2/close-panel":
		if in["panel"] != "INVENTORY" || in["after"] == nil {
			return nil, fmt.Errorf("unbound panel")
		}
		u.panels++
		o["panel"] = "HUD"
	default:
		return nil, fmt.Errorf("unexpected %s", id)
	}
	return json.Marshal(o)
}
func TestMerchantClose(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, e := Load(filepath.Join(root, "close-merchant"))
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		states         string
		clicks, panels int
		ok             bool
	}{
		{"SHOP CONFLICT", 0, 0, false}, {"SHOP PAD", 0, 0, false}, {"SHOP SHOP HUD HUD", 1, 0, true}, {"SHOP SHOP INVENTORY INVENTORY HUD HUD", 1, 1, true}, {"UNKNOWN", 0, 0, false}, {"SHOP UNKNOWN", 0, 0, false}, {"INVENTORY INVENTORY", 0, 0, false}, {"SHOP SHOP SHOP SHOP", 1, 0, false}, {"SHOP SHOP INVENTORY HUD", 1, 0, false}, {"SHOP SHOP INVENTORY INVENTORY INVENTORY INVENTORY", 1, 1, false},
	} {
		u := &merchantCloseUI{states: strings.Fields(tc.states), root: root}
		out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": 7, "after": "1970-01-01T00:16:40Z", "cursor": "CLEAR_FOOTER"}, u, &fixtureReporter{})
		if (err == nil) != tc.ok || u.clicks != tc.clicks || u.panels != tc.panels {
			t.Errorf("%s %s %v clicks %d panels %d", tc.states, out, err, u.clicks, u.panels)
		}
	}
}

func TestMerchantCloseRejectsDialogue(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg := loadPoE2Stream(t, "close-merchant")
	for _, reason := range []string{"MATCH", "AMBIGUOUS"} {
		u := &merchantCloseUI{states: strings.Fields("SHOP SHOP HUD HUD"), root: root, dialogue: reason}
		_, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": 7, "after": "1970-01-01T00:16:40Z", "cursor": "CLEAR_FOOTER"}, u, &fixtureReporter{})
		if err == nil || !strings.Contains(err.Error(), "MERCHANT_CLOSE_DIALOGUE") || u.clicks != 1 || u.panels != 0 {
			t.Fatal(err, u.clicks, u.panels)
		}
	}
}

func TestMerchantCloseDeadline(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, e := Load(filepath.Join(root, "close-merchant"))
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		after  string
		native int
		clicks int
	}{
		{"1970-01-01T00:16:39.726Z", 280, 1},
		{"1970-01-01T00:16:40Z", 2001, 0},
		{"1970-01-01T00:16:38.279Z", 280, 1},
		{"1970-01-01T00:16:34Z", 280, 0},
		{"1970-01-01T00:16:40Z", 281, 1},
	} {
		states := "SHOP SHOP HUD HUD"
		if tc.native == 2001 {
			states = "SHOP SHOP SHOP SHOP HUD HUD"
		}
		if tc.native == 281 {
			states = "SHOP SHOP SHOP HUD HUD"
		}
		u := &merchantCloseUI{states: strings.Fields(states), slowSecond: tc.native == 281, root: root, native: time.Duration(tc.native) * time.Millisecond}
		_, err := (Runner{Sleep: immediateSleep, Now: func() time.Time { return time.Unix(0, 0).Add(u.delay) }}).Run(context.Background(), pkg, snapshotObject{"expectedProcessId": 7, "after": tc.after, "cursor": "CLEAR_FOOTER"}, u, &fixtureReporter{})
		if u.clicks != tc.clicks || (err == nil) != (tc.clicks == 1) || err != nil && !strings.Contains(err.Error(), "MERCHANT_CLOSE_EXPIRED") {
			t.Error(tc, u.clicks, err)
		}
	}
}

type priceUI struct {
	merchantUI
	typed, currency, want     string
	menu, selected, confirmed int
}

func (u *priceUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	labels := map[string]string{"chaos": "混沌石", "exalted": "崇高石", "divine": "神聖石"}
	switch id {
	case "poe2/merchant-review", "poe2/merchant-ocr":
		pkg, e := Load(filepath.Join(u.root, strings.TrimPrefix(id, "poe2/")))
		if e != nil {
			return nil, e
		}
		return (Runner{Sleep: immediateSleep}).Run(ctx, pkg, in, u, &fixtureReporter{})
	case "poe2/merchant-menu", "poe2/merchant-editor", "poe2/merchant-editor-tall":
		raw, e := u.merchantUI.Call(ctx, id, in)
		if e != nil {
			return nil, e
		}
		var r snapshotObject
		if e = json.Unmarshal(raw, &r); e != nil {
			return nil, e
		}
		if id == "poe2/merchant-menu" {
			u.menu++
			u.delay += 2218 * time.Millisecond
			if u.fault == "expired-menu" && u.menu == 2 {
				u.delay += 2783 * time.Millisecond
			}
			boxes := []snapshotObject{textBox(30, 130, 50, labels[u.want]), textBox(30, 175, 50, "崇高石")}
			if u.fault == "down-menu" || u.fault == "belt-filled" {
				boxes = []snapshotObject{textBox(34, 362, 50, "混沌石"), textBox(34, 332, 50, "神聖石"), textBox(34, 212, 50, "崇高石"), textBox(215, 362, 50, "混沌石")}
			}
			if u.fault == "duplicate-menu" {
				boxes = append(boxes, textBox(30, 220, 50, labels[u.want]))
			}
			if u.fault == "jitter" && u.menu == 2 {
				boxes[0] = textBox(31, 131, 50, labels[u.want])
			}
			if u.fault == "drift-menu" && u.menu == 2 {
				boxes[0] = textBox(30, 138, 50, labels[u.want])
			}
			r["regions"] = boxes
		} else {
			text := u.typed
			if len(text) == 1 && u.fault != "wrong-native" {
				text = "?"
			}
			if u.fault == "bad-prefix" && text == "15" {
				text = "16"
			}
			r["regions"] = []snapshotObject{textBox(96, 302, 60, labels[u.currency]), textBox(353, 302, 80, "列出物品"), textBox(10, 302, 40, text)}
		}
		return json.Marshal(r)
	case "poe2/merchant-state":
		if in["mode"] == "EDITOR_BAG" && u.menu == 2 && u.fault == "expired-after-menu" {
			u.delay += 1501 * time.Millisecond
		}
		if in["mode"] == "NUMBER" || in["mode"] == "EDITOR" && u.typed != "" {
			state := fmt.Sprintf("LEN%d", len(u.typed))
			if len(u.typed) == 1 && in["mode"] == "EDITOR" {
				state = strings.Fields("ZERO ONE TWO THREE FOUR FIVE SIX SEVEN EIGHT NINE")[u.typed[0]-'0']
				if u.fault == "wrong-native" {
					state = "NINE"
				}
				if u.fault == "unknown-native" {
					state = "UNKNOWN"
				}
			}
			return json.Marshal(snapshotObject{"processId": 7, "capturedAt": u.stamp(), "source": "resident-wgc", "state": state})
		}
	case "poe2/merchant-digit":
		for i, k := range strings.Fields("ZERO ONE TWO THREE FOUR FIVE SIX SEVEN EIGHT NINE") {
			if in["key"] == k {
				u.typed += fmt.Sprint(i)
				return json.RawMessage("{}"), nil
			}
		}
		return nil, fmt.Errorf("bad digit")
	case "poe2/merchant-click":
		if u.commands >= 2 {
			pkg, e := pointeraction.Load(filepath.Join(u.root, "merchant-click"))
			if e != nil {
				return nil, e
			}
			if e = pkg.ValidateInput(in); e != nil {
				return nil, e
			}
			switch in["x"] {
			case int64(1026):
				if u.menu != 0 || in["y"] != int64(map[int]int{1: 647, 2: 653, 4: 701}[u.height]) {
					return nil, fmt.Errorf("wrong dropdown")
				}
			case int64(847), int64(851):
				x, y := int64(847), int64(565)
				if u.fault == "down-menu" || u.fault == "belt-filled" {
					x, y = 851, 797
				}
				if u.menu != 2 || in["x"] != x || in["y"] != y {
					return nil, fmt.Errorf("wrong option")
				}
				u.selected++
				if u.fault != "unchanged" {
					u.currency = u.want
				}
			case int64(1118):
				if u.currency != u.want || u.typed != fmt.Sprint(u.amount) {
					return nil, fmt.Errorf("unsafe confirmation")
				}
				u.confirmed++
				u.commands = 4
			default:
				return nil, fmt.Errorf("unexpected click")
			}
			return json.RawMessage("{}"), nil
		}
	case "poe2/merchant-copy":
		raw, e := u.merchantUI.Call(ctx, id, in)
		if e != nil {
			return nil, e
		}
		return json.RawMessage(strings.ReplaceAll(string(raw), " exalted", " "+u.currency)), nil
	}
	return u.merchantUI.Call(ctx, id, in)
}

func TestMerchantPrices(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, e := Load(filepath.Join(root, "merchant-list"))
	if e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct {
		currency             string
		amount               int
		fault, typed, result string
		selected, confirmed  int
	}{
		{"chaos", 1, "", "1", "LISTED", 1, 1},
		{"chaos", 2, "down-menu", "2", "LISTED", 1, 1},
		{"exalted", 4, "", "4", "LISTED", 0, 1},
		{"chaos", 4, "", "4", "LISTED", 1, 1},
		{"exalted", 4, "wrong-native", "4", "LIST_EDITOR_EXPECTED_FOUR_GOT_NINE", 0, 0},
		{"exalted", 45, "unknown-native", "4", "LIST_EDITOR_EXPECTED_FOUR_GOT_UNKNOWN", 0, 0},
		{"exalted", 90, "", "90", "LISTED", 0, 1},
		{"divine", 150, "", "150", "LISTED", 1, 1},
		{"exalted", 9876, "", "9876", "LISTED", 0, 1},
		{"exalted", 45, "", "45", "LISTED", 0, 1},
		{"divine", 150, "bad-prefix", "15", "LIST_OCR_NUMBER", 0, 0},
		{"chaos", 2, "expired-menu", "2", "LIST_EXPIRED_CURRENCY_PENDING", 0, 0},
		{"chaos", 2, "expired-after-menu", "2", "LIST_EXPIRED_CURRENCY_PENDING", 0, 0},
		{"chaos", 1, "duplicate-menu", "1", "LIST_MENU_OPTION", 0, 0},
		{"chaos", 1, "jitter", "1", "LISTED", 1, 1},
		{"chaos", 1, "drift-menu", "1", "LIST_MENU_CHANGED", 0, 0},
		{"divine", 150, "unchanged", "150", "LIST_OCR_CURRENCY", 1, 0},
	} {
		t.Run(fmt.Sprint(tc.currency, tc.amount, tc.fault), func(t *testing.T) {
			u := &priceUI{merchantUI: merchantUI{root: root, height: 2, amount: tc.amount, fault: tc.fault}, currency: "exalted", want: tc.currency}
			in := snapshotObject{"mode": "APPLY", "modifier": "CTRL", "confirmation": "LIST_ONE_AT_PRICE", "previewInvocationId": "act_preview", "reviewedAt": "1970-01-01T00:00:00Z", "auditInvocationId": "act_audit", "expectedProcessId": 7, "item": snapshotObject{"inventoryRow": 1, "inventoryColumn": 1, "width": 2, "height": 2, "fingerprint": vendorDigest}, "target": snapshotObject{"tab": "6", "row": 1, "column": 5}, "price": snapshotObject{"amount": tc.amount, "currency": tc.currency}}
			reporter := &fixtureReporter{}
			out, err := (Runner{Sleep: immediateSleep, Now: func() time.Time { return time.Unix(0, 0).Add(u.delay) }}).Run(context.Background(), pkg, in, u, reporter)
			if strings.HasPrefix(tc.fault, "expired-") {
				for _, event := range reporter.payloads {
					if strings.Contains(string(event), "CURRENCY_PENDING") {
						t.Fatalf("premature intent %s", event)
					}
				}
			}
			if !strings.Contains(string(out)+fmt.Sprint(err), tc.result) || (err == nil) != (tc.confirmed == 1) || u.typed != tc.typed || u.selected != tc.selected || u.confirmed != tc.confirmed {
				t.Fatal(u.typed, u.selected, u.confirmed, string(out), err)
			}
		})
	}
}

func TestMerchantExactNote(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(root, "merchant-review"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ note, amount, currency string }{
		{"備註: ~b/o 99999 exalted", "99999", "exalted"},
		{"Note: ~price 0.12345678901234567890 mirror", `"0.12345678901234567890"`, "mirror"},
		{"Note: ~b/o 2/3 greater-chaos", `"2/3"`, "greater-chaos"},
		{"Note: ~b/o 9007199254740993 other_2", `"9007199254740993"`, "other_2"},
		{"Note: ~b/o 0/2 chaos", "", ""}, {"Note: ~b/o 2/0 chaos", "", ""}, {"Note: ~b/o 0.000 chaos", "", ""},
		{"Note: ~price 01.50 divine", "", ""}, {"Note: ~b/o 1e3 divine", "", ""}, {"Note: ~b/o -1 divine", "", ""},
		{"Note: ~b/o 1 divine extra", "", ""}, {"Note: ~b/o 1  divine", "", ""}, {"Note: ~b/o 1 bad!", "", ""},
	} {
		t.Run(tc.note, func(t *testing.T) {
			u := &merchantUI{root: root, fault: "full", height: 1, amount: 1, note: tc.note}
			in := snapshotObject{"expectedProcessId": 7, "modifier": "CTRL", "target": snapshotObject{"tab": "6", "row": 1, "column": 7}, "height": 1}
			out, e := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, u, &fixtureReporter{})
			if u.commands != 0 || u.copies != 1 {
				t.Fatal("unexpected input")
			}
			if tc.amount == "" {
				if e == nil || !strings.Contains(e.Error(), "LIST_NOTE_INVALID") {
					t.Fatal(string(out), e)
				}
				return
			}
			var r struct {
				Note  string
				Price struct {
					Amount   json.RawMessage
					Currency string
				}
			}
			if e != nil || json.Unmarshal(out, &r) != nil || r.Note != tc.note || string(r.Price.Amount) != tc.amount || r.Price.Currency != tc.currency {
				t.Fatal(string(out), e)
			}
		})
	}
}

type listingReads struct {
	merchantUI
	states []string
	reads  int
}

func (u *listingReads) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if id == "poe2/merchant-state" && in["mode"] == "PAGE" {
		if u.reads >= len(u.states) {
			return nil, fmt.Errorf("extra observation")
		}
		state := u.states[u.reads]
		u.reads++
		stamp := u.stamp()
		if state == "STALE" {
			stamp = "1970-01-01T00:00:00Z"
			state = "SHOP"
		}
		return json.Marshal(snapshotObject{"processId": 7, "source": "resident-wgc", "capturedAt": stamp, "state": state})
	}
	return u.merchantUI.Call(ctx, id, in)
}
func TestMerchantReviewBoundedReads(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg, err := Load(filepath.Join(root, "merchant-review"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		states, want string
		copies       int
	}{
		{"UNKNOWN UNKNOWN SHOP UNKNOWN UNKNOWN SHOP", "OBSERVED", 1},
		{"UNKNOWN UNKNOWN UNKNOWN", "GOT_UNKNOWN", 0},
		{"SHOP UNKNOWN UNKNOWN UNKNOWN", "GOT_UNKNOWN", 1},
		{"UNKNOWN EMPTY", "GOT_EMPTY", 0}, {"SHOP UNKNOWN STALE", "LIST_STALE", 1},
	} {
		u := &listingReads{merchantUI: merchantUI{root: root, height: 2, amount: 4}, states: strings.Fields(tc.states)}
		in := snapshotObject{"expectedProcessId": 7, "height": 2, "modifier": "CTRL", "target": snapshotObject{"tab": "6", "row": 2, "column": 11}}
		out, e := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, u, &fixtureReporter{})
		if (e == nil) != (tc.want == "OBSERVED") || !strings.Contains(string(out)+fmt.Sprint(e), tc.want) || u.copies != tc.copies || u.reads != len(u.states) || u.commands != 0 {
			t.Fatal(tc, u.reads, u.copies, string(out), e)
		}
	}
}

type quickEditorUI struct{ priceUI }

func (u *quickEditorUI) Call(ctx context.Context, id string, in snapshotObject) (json.RawMessage, error) {
	if id == "poe2/stash-page-read" {
		raw, err := u.Call(ctx, "poe2/inventory-grid", snapshotObject{"layout": "KEYBOARD_FRAME", "expectedProcessId": 7})
		if err != nil {
			return nil, err
		}
		return merchantPatchGrid(raw, u.stamp)
	}
	switch id {
	case "poe2/merchant-state":
		mode := in["mode"]
		if mode == "QUICK_EDITOR" {
			in["mode"] = "EDITOR"
			break
		}
		state := "UNKNOWN"
		switch mode {
		case "QUICK_BAG":
			mask := in["expected"].([]any)
			if mask[0] == "OCCUPIED" && mask[59] == "OCCUPIED" && u.fault != "grid" {
				state = "OCCUPIED"
			}
		case "QUICK_BIND_NUMBER":
			digits := u.typed
			if u.fault == "changed-number" && u.selected == 1 {
				digits = "6"
			}
			return json.Marshal(snapshotObject{"processId": 7, "source": "resident-wgc", "capturedAt": u.stamp(), "state": fmt.Sprintf("LEN%d", len(digits)), "digits": digits})
		case "QUICK_BIND":
			if u.height == 4 && in["editorY"] != int64(701) {
				return nil, fmt.Errorf("unbound height")
			}
			if in["row"] == int64(1) && in["column"] == int64(1) && u.fault != "icon" {
				state = "CARET"
			}
		case "QUICK_PAGE":
			state = "SHOP"
		}
		return json.Marshal(snapshotObject{"processId": 7, "source": "resident-wgc", "capturedAt": u.stamp(), "state": state})
	case "poe2/inventory-grid":
		raw, err := u.priceUI.Call(ctx, id, in)
		if err != nil {
			return nil, err
		}
		var r snapshotObject
		if err = json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		if u.fault != "post" {
			r["cells"].([]any)[59] = "OCCUPIED"
		}
		return json.Marshal(r)
	case "poe2/merchant-quick-click", "poe2/gear-copy", "poe2/stash-withdraw", "poe2/stash-footprint":
		return nil, fmt.Errorf("unexpected replay %s", id)
	}
	return u.priceUI.Call(ctx, id, in)
}

func TestMerchantQuickEditorContinuation(t *testing.T) {
	root, _ := filepath.Abs("../../Rules/PathOfExileSteam.exe/Actions")
	pkg := loadPoE2Stream(t, "merchant-list")
	for _, tc := range []struct {
		fault, want string
		confirmed   int
	}{{"tall", "SUBMITTED", 1}, {"", "SUBMITTED", 1}, {"icon", "EXPECTED_FOCUSED", 0}, {"grid", "LIST_EDITOR_BAG", 0}, {"currency", "LIST_OCR_CURRENCY", 0}, {"post", "LIST_BAG_POST", 1}, {"fingerprint", "LIST_EDITOR_BINDING", 0}, {"filled", "SUBMITTED", 1}, {"belt-filled", "SUBMITTED", 1}, {"same-price", "SUBMITTED", 1}, {"changed-number", "EXPECTED_5_GOT_6", 0}, {"wrong-filled", "EXPECTED_5_GOT_6", 0}} {
		t.Run(tc.fault, func(t *testing.T) {
			u := &quickEditorUI{priceUI: priceUI{merchantUI: merchantUI{root: root, height: 2, amount: 5, commands: 2, fault: tc.fault}, currency: "exalted", want: "divine"}}
			base := make([]any, 60)
			for i := range base {
				base[i] = "EMPTY"
			}
			base[59] = "OCCUPIED"
			source := snapshotObject{"fields": []any{"鞋子", "稀有", "name"}, "sections": []any{[]any{"base"}, []any{"mod"}}, "fingerprint": vendorDigest}
			in := snapshotObject{"mode": "QUICK", "confirmation": "CONFIRM_QUICK_EDITOR", "modifier": "CTRL", "expectedProcessId": 7, "failedInvocationId": "act_failure", "inlineAuditAt": "1970-01-01T00:00:00Z", "reviewedAt": "1970-01-01T00:00:00Z", "originalCurrency": "exalted", "bagBaseline": base, "sourceItem": source, "item": snapshotObject{"inventoryRow": 1, "inventoryColumn": 1, "width": 2, "height": 2, "fingerprint": vendorDigest}, "price": snapshotObject{"amount": 5, "currency": "divine"}}
			if tc.fault == "tall" {
				u.height = 4
				u.amount = 3
				in["item"].(snapshotObject)["height"] = 4
				in["price"].(snapshotObject)["amount"] = 3
			}
			if tc.fault == "currency" {
				in["originalCurrency"] = "chaos"
			}
			if tc.fault == "fingerprint" {
				source["fingerprint"] = strings.Repeat("b", 64)
			}
			filled := tc.fault == "filled" || tc.fault == "changed-number" || tc.fault == "wrong-filled" || tc.fault == "same-price"
			if filled {
				u.typed = "5"
				in["confirmation"] = "CONFIRM_FILLED_QUICK_EDITOR"
				if tc.fault == "wrong-filled" {
					u.typed = "6"
				}
				if tc.fault == "same-price" {
					u.currency = "divine"
					in["originalCurrency"] = "divine"
				}
			}
			if tc.fault == "belt-filled" {
				filled = true
				u.typed = "50"
				u.amount = 50
				u.height = 1
				u.currency = "divine"
				u.want = "chaos"
				in["confirmation"] = "CONFIRM_FILLED_QUICK_EDITOR"
				in["originalCurrency"] = "divine"
				in["price"] = snapshotObject{"amount": 50, "currency": "chaos"}
				source["fields"] = []any{"腰帶", "傳奇", "name"}
				in["item"].(snapshotObject)["height"] = 1
			}
			before := u.typed
			out, err := (Runner{Sleep: immediateSleep}).Run(context.Background(), pkg, in, u, &fixtureReporter{})
			if !strings.Contains(string(out)+fmt.Sprint(err), tc.want) || u.confirmed != tc.confirmed || ((filled || tc.confirmed == 0) && u.typed != before) || (tc.fault == "same-price" && u.menu != 0) || (err == nil) != (tc.want == "SUBMITTED") {
				t.Fatal(string(out), err, u.typed, u.confirmed)
			}
		})
	}
}

func merchantPatchGrid(raw json.RawMessage, stamp func() string) (json.RawMessage, error) {
	var data struct {
		Cells     []string
		ProcessID int
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, err
	}
	states := ""
	for _, c := range data.Cells {
		states += c[:1]
	}
	return json.Marshal(snapshotObject{"surface": "BACKPACK", "processId": data.ProcessID, "source": "resident-wgc", "status": "OCCUPANCY_ONLY", "before": stamp(), "times": []string{stamp()}, "after": stamp(), "states": states})
}
