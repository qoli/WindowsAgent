package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestTimeoutIsBoundToOneManualPress(t *testing.T) {
	now := time.Now()
	fresh := copyAttempt{relay: 1, game: 2, pid: 3, before: 4, at: now}
	for _, test := range []struct {
		after       int
		relay, game uintptr
		pid, seq    uint32
		ok          bool
	}{
		{850, 1, 2, 3, 4, true}, {650, 1, 2, 3, 4, true}, {649, 1, 2, 3, 4, false}, {1501, 1, 2, 3, 4, false},
		{810, 9, 2, 3, 4, false}, {810, 1, 9, 3, 4, false}, {810, 1, 2, 9, 4, false}, {810, 1, 2, 3, 5, false}, {810, 1, 2, 3, 0, false},
	} {
		c := fresh
		if c.consume(now.Add(time.Duration(test.after)*time.Millisecond), test.relay, test.game, test.pid, test.seq) != test.ok || c.consume(now.Add(time.Second), 1, 2, 3, 4) {
			t.Fatal(test)
		}
	}
}

func TestDirectRequestDoesNotDependOnTimeout(t *testing.T) {
	for _, flag := range []string{"F8-double", "timeout"} {
		e := Engine{Dir: t.TempDir(), Config: Settings{League: "test", DirectOCR: flag == "F8-double", TooltipOnTimeout: flag == "timeout"}, Variants: []Variant{{Rarity: "currency", BaseTW: "氣旋合金", BaseEN: "Cyclonic Alloy"}}}
		for _, trigger := range []string{"F8-double", "timeout", "unknown", ""} {
			if trigger == flag {
				continue
			}
			if _, code := e.readFrame(context.Background(), 13, trigger, ""); code != "PROFILE" {
				t.Fatal(code, trigger)
			}
		}
		e.Config.LogQuotes = true
		trace := e.beginTrace("ocr")
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		done := make(chan error, 1)
		go func() {
			for ctx.Err() == nil {
				raw, err := os.ReadFile(filepath.Join(e.Dir, "query.json"))
				if err != nil {
					time.Sleep(time.Millisecond)
					continue
				}
				var req frameRequest
				if err = json.Unmarshal(raw, &req); err != nil {
					done <- err
					return
				}
				if req.Trigger != flag || req.Mode != "tooltip" || req.PID != 13 || req.MS/1000 != req.At || len(req.ID) != 32 || req.ID != trace.check {
					t.Errorf("bad request: %+v", req)
				}
				reply, _ := json.Marshal(map[string]any{"at": req.At, "id": req.ID, "league": req.League, "tooltip": map[string]any{"rarity": "currency", "action": "recipe", "name": "氣旋合金", "base": "氣旋合金", "stack": 1}})
				done <- os.WriteFile(filepath.Join(e.Dir, "offer-"+req.ID+".json"), reply, 0600)
				return
			}
			done <- ctx.Err()
		}()
		item, code := e.readFrame(ctx, 13, flag, trace.check)
		cancel()
		if err := <-done; err != nil || code != "" || item.Stack != 1 || item.Advanced || item.Name != "氣旋合金" {
			t.Fatal(err, code, item)
		}
		if files, err := os.ReadDir(e.Dir); err != nil || len(files) != 0 {
			t.Fatal("left pending request")
		}
	}
}

func TestFrameServiceFailuresAreNotMissingItems(t *testing.T) {
	for _, flag := range []string{directTrigger, "timeout"} {
		for reason, word := range map[string]string{
			"DIRECTML": "DirectML", "OCR_EVIDENCE": "驗證", "OCR_BUSY": "忙碌",
			"OCR_PRESET": "濾鏡", "READER": "讀取失敗", "FOCUS": "切換", "STALE": "過期",
		} {
			e := Engine{Dir: t.TempDir(), Config: Settings{League: "Sample"}}
			it, code := readFrameResponse(t, &e, flag, map[string]any{"error": reason})
			card := frameMiss(code, flag == directTrigger)
			if it.Name != "" || code != reason || !card.Notice || !strings.Contains(card.Price, word) {
				t.Fatal(flag, reason, code, card)
			}
			if files, err := os.ReadDir(e.Dir); err != nil || len(files) != 0 {
				t.Fatal("unexpected pending request", files, err)
			}
		}
	}
}

func TestObservationRequiresMatchingRoleAndQuantity(t *testing.T) {
	for _, role := range []string{"recipe", "ground", "inventory", "stash"} {
		currency := Tooltip{Name: "混沌石", Base: "混沌石", Rarity: "currency", Action: role, Stack: 31}
		if it, ok := currency.item(nil); !ok || it.Stack != 31 || it.Name != "混沌石" || it.Advanced {
			t.Fatal(it)
		}
		for _, change := range []func(*Tooltip){
			func(t *Tooltip) { t.Stack = 0 }, func(t *Tooltip) { t.Stack = 1000001 }, func(t *Tooltip) { t.Base = "崇高石" },
			func(t *Tooltip) { t.Corrupted = new(bool) }, func(t *Tooltip) { t.Action = "uncut" }, func(t *Tooltip) { t.Action = "comparison" },
		} {
			bad := currency
			change(&bad)
			if _, ok := bad.item(nil); ok {
				t.Fatal(bad)
			}
		}
	}
}

func TestUncutGemKeepsItsLevel(t *testing.T) {
	const tw = "未切割的精魂寶石（等級 17）"
	const en = "Uncut Spirit Gem (Level 17)"
	it, ok := parseItem("物品種類: 未切割寶石\n稀有度: 寶石\n" + tw + "\n--------\n")
	if !ok || it.Rarity != "currency" {
		t.Fatal(it)
	}
	var table exchangeTable
	if err := json.Unmarshal([]byte(`{"items":[{"id":"s17","name":"Uncut Spirit Gem (Level 17)"}],"lines":[{"id":"s17","primaryValue":0.02591}]}`), &table); err != nil {
		t.Fatal(err)
	}
	table.Fetched = time.Now()
	e := Engine{Config: Settings{League: "test"}, Variants: []Variant{{Rarity: "currency", BaseEN: en, BaseTW: tw}}, exchanges: map[string]*exchangeTable{"UncutGems": &table}}
	ocr := Tooltip{Rarity: "currency", Name: "未切割的精魂寶石(等級17)", Base: "未切割的精魂寶石(等級17)", Action: "uncut", Stack: 1}
	read, ok := ocr.item(nil)
	if !ok || e.currency(context.Background(), read).Price != "≈ 0.02591 D" {
		t.Fatal(read)
	}
	read.Base = strings.Replace(read.Base, "17", "16", 1)
	if _, ok := e.variant(read); ok {
		t.Fatal("wrong level")
	}
}

func TestObservationSingleAndDoubleHeaders(t *testing.T) {
	e := Engine{Config: Settings{League: "Test"}, Bases: Catalog{{"聖禮箭袋", "Sacral Quiver", "armour"}, {"巫術頭冠", "Sorcerous Tiara", "armour"}, {"高貴鎧靴", "Noble Greaves", "armour"}}}
	for _, test := range []struct {
		rarity, name, base string
		stats              []string
		want               []Filter
	}{
		{"magic", "聖禮箭袋美洲豹之", "聖禮箭袋美洲豹之", []string{"+30點敏捷"}, []Filter{{"dex", 25}}},
		{"normal", "精良的巫術頭冠", "精良的巫術頭冠", []string{"品質:+10%", "能量護盾:107"}, []Filter{{"quality", 10}}},
		{"rare", "樣本", "高貴鎧靴", []string{"+150最大生命", "+35%冰冷抗性", "護甲值:260"}, []Filter{{"life", 127}, {"res", 29}, {"ar", 221}}},
	} {
		tip := Tooltip{Rarity: test.rarity, Name: test.name, Base: test.base, Action: "stash", Stats: test.stats, Corrupted: new(bool)}
		it, ok := tip.item(e.Bases)
		steps := e.plan(it)
		if !ok || it.Advanced || len(steps) == 0 || !reflect.DeepEqual(steps[0].request.Filters, test.want) || len(steps[len(steps)-1].request.Filters) != 0 {
			t.Fatal(it, steps)
		}
		tip.Corrupted = nil
		if _, ok = tip.item(e.Bases); ok {
			t.Fatal("missing corruption state")
		}
	}
}

func TestIncompleteMarketReplyCannotWiden(t *testing.T) {
	for _, raw := range []string{`{}`, `{"total":0,"offers":[]}`, `{"partial":false,"offers":[]}`, `{"total":0,"partial":false,"offers":null}`, `{"total":0,"partial":false,"offers":[{}]}`, `{"error":"LIMIT","offers":[]}`, `{"tooltip":{}}`} {
		r, err := decodeReply([]byte(raw), false)
		if err == nil || canWiden(r) {
			t.Fatal(raw)
		}
	}
	for _, raw := range []string{`{"error":"LIMIT","wait":2}`, `{"error":"LOGIN"}`, `{"total":0,"partial":true,"offers":[]}`, `{"total":40,"partial":false,"offers":[]}`} {
		r, err := decodeReply([]byte(raw), false)
		if err != nil || canWiden(r) {
			t.Fatal(raw)
		}
	}
	r, err := decodeReply([]byte(`{"total":0,"partial":false,"offers":[]}`), false)
	if err != nil || !canWiden(r) {
		t.Fatal("explicit zero rejected")
	}
}

func TestExactHistoryAndOCRSeparation(t *testing.T) {
	e := Engine{Dir: t.TempDir(), Config: Settings{League: "test", LogItems: true, LogQuotes: true}}
	t1 := e.beginTrace("clipboard")
	if err := t1.copy(qualityTiara, time.Now()); err != nil {
		t.Fatal(err)
	}
	t1.report("display", Card{Title: "精良的 巫術頭冠", Price: "1 崇高石"})
	_ = t1.copy("not an item", time.Now())
	_ = e.beginTrace("ocr").copy(qualityTiara, time.Now())
	files, err := os.ReadDir(filepath.Join(e.Dir, "pending"))
	if err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
	var raw, quote bool
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(e.Dir, "pending", f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var item copyRecord
		var record quoteRecord
		if json.Unmarshal(data, &item) != nil || json.Unmarshal(data, &record) != nil {
			t.Fatal("malformed")
		}
		if item.Raw != "" {
			raw = item.Raw == qualityTiara && item.ID == t1.check && item.Source == "clipboard"
		} else {
			quote = record.CheckID == t1.check && record.ID != t1.check && record.Event == "display" && record.Details["price"] == "1 崇高石"
		}
	}
	if !raw || !quote {
		t.Fatal("history identity or text lost")
	}
}
