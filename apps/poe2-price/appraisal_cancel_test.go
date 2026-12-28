package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSmartCancellationRemovesLargeRequest(t *testing.T) {
	t.Parallel()
	e, it := smartFixture(t)
	it.affixes = make([]appraisalLine, 32)
	for i := range it.affixes {
		it.affixes[i] = appraisalLine{Kind: "explicit", Text: "增加 12(8-12)% 你的印記技能效果"}
	}
	var s Session
	gen, ctx := s.start(time.Now(), 123, 456, it)
	done := make(chan Card, 1)
	go func() { done <- e.lookup(ctx, it, func(Card) {}) }()
	q := waitForQuery(t, e.Dir, "")
	path := filepath.Join(e.Dir, "query.json")
	if st, err := os.Stat(path); err != nil || st.Size() <= 2048 || q["mode"] != "appraise" {
		t.Fatal("missing large plan fixture")
	}
	if s.check(time.Now(), 124, 457) {
		t.Fatal("lookup still active")
	}
	select {
	case c := <-done:
		if s.finish(time.Now(), gen, c) || s.Active {
			t.Fatal("lost focus resurrected the old card")
		}
	case <-time.After(time.Second):
		t.Fatal("signed-out request was not cancelled")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("plan file left for bridge after cancellation")
	}
	// New item must use a new identity before any old reply can be read.
	id := q["id"].(string)
	if c, _ := runSmart(t, e, it, 2*time.Second, func(req map[string]any) map[string]any {
		if req["id"] == id {
			t.Fatal("request ID reused")
		}
		return map[string]any{"error": "NO_MATCH"}
	}); c.appraisal == nil || c.appraisal.Reason != "NO_MATCH" {
		t.Fatal(c)
	}
}

func TestSmartScanAndNewItemStopBeforeNextRound(t *testing.T) {
	for _, name := range []string{"scan", "new item"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, it := smartFixture(t)
			var s Session
			gen, ctx := s.start(time.Now(), 123, 456, it)
			defer s.clear()
			waiting := make(chan struct{}, 1)
			done := make(chan Card, 1)
			go func() {
				done <- e.lookup(ctx, it, func(c Card) {
					if c.appraisal != nil && len(c.appraisal.Rounds) > 0 {
						waiting <- struct{}{}
					}
				})
			}()
			id := ""
			for _, response := range []map[string]any{{"plan": samplePlan(3)}, askReply(sampleOffers("chaos", 1, 2, 3, 4, 5), 15)} {
				req := waitForQuery(t, e.Dir, id)
				id = req["id"].(string)
				response["id"], response["at"], response["league"] = id, req["at"], req["league"]
				raw, err := json.Marshal(response)
				dest := filepath.Join(e.Dir, "offer-"+id+".json")
				if err != nil || os.WriteFile(dest+".tmp", raw, 0600) != nil || os.Rename(dest+".tmp", dest) != nil {
					t.Fatal("reply fixture")
				}
			}
			select {
			case <-waiting:
			case <-time.After(2 * time.Second):
				t.Fatal("no progress before next query")
			}
			if name == "new item" {
				s.start(time.Now(), 123, 456, Item{Rarity: "rare", Name: "新物品", Base: "新物品"})
			} else {
				s.clear()
			}
			select {
			case c := <-done:
				if s.finish(time.Now(), gen, c) {
					t.Fatal("stale result accepted")
				}
			case <-time.After(time.Second):
				t.Fatal("cancellation blocked by rate spacing")
			}
			if _, err := os.Stat(filepath.Join(e.Dir, "query.json")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("old round still pending")
			}
			for _, row := range readPriceEvents(t, e) {
				if row.Event == "display" || row.Details["attempt"] == float64(2) {
					t.Fatal("sent a superseded round")
				}
			}
		})
	}
}

func TestSmartUnrangedUniqueKeepsRadarWithF8Prompt(t *testing.T) {
	e, it := smartFixture(t)
	now := time.Now().Unix()
	e.export.Items = []Product{{TW: "月色", BaseTW: "綠寶石", Kind: "stash", Type: "UniqueJewels", Ex: 2, Div: .005, TS: now}}
	e.export.Latest = now
	e.Variants = []Variant{{Rarity: "unique", NameEN: "Moon", NameTW: "月色", BaseEN: "Emerald", BaseTW: "綠寶石"}}
	it.Rarity, it.Name, it.Advanced, it.location = "unique", "月色", false, "stash"
	it.affixes = []appraisalLine{{"plain", "增加12%閃電傷害"}}
	it.trace = e.beginTrace("ocr")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	card := e.lookup(ctx, it, func(Card) {})
	if !card.Notice || !strings.Contains(card.Detail, "F8") || !strings.Contains(card.Reference, "Radar") || !strings.Contains(card.Reference, "2 崇高石") || card.appraisal.SelectedRequestID != "" {
		t.Fatalf("missing OCR guidance: %+v", card)
	}
	for _, row := range readPriceEvents(t, e) {
		if row.Event == "query" && row.Details["provider"] != "Radar" {
			t.Fatal("unverified rolls submitted")
		}
	}
}

func TestSmartIndexBoundaries(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "appraisal.json")
	if _, err := loadModifierIndex(dir); err == nil {
		t.Fatal("missing vocabulary accepted")
	}
	const good = `{"revision":"7df7e0d468a8b220b6aaeb7d6af0507bb4c1290d","sources":{"crafted":{"#最大生命":{}},"fractured":{"#最大生命":{}},"rune":{"#最大生命":{}},"desecrated":{"#最大生命":{}},"enchant":{"#最大生命":{}}},"modifiers":{"#最大生命":{"stat":"explicit.stat_1"},"附加#至#物理傷害":{}}}`
	for _, bad := range []string{strings.Replace(good, "7df", "abc", 1), strings.Replace(good, "#最大生命", "文字", 1), strings.Replace(good, "#最大生命", "#價格:", 1), strings.Replace(good, "#最大生命", "###生命", 1)} {
		if os.WriteFile(p, []byte(bad), 0600) != nil {
			t.Fatal("test dictionary")
		}
		if _, err := loadModifierIndex(dir); err == nil {
			t.Fatal("unsafe modifier dictionary accepted")
		}
	}
	if os.WriteFile(p, []byte(good), 0600) != nil {
		t.Fatal("test dictionary")
	}
	index, err := loadModifierIndex(dir)
	if err != nil || !index.accepts("+188(170-189)最大生命") || !index.accepts("附加 7(1-8) 至 20(15-24) 物理傷害") || index.accepts("+8最大生命，任意訊息") {
		t.Fatal("stat template mismatch", err)
	}
	raw := "物品種類: 頭部\n稀有度: 稀有\n樣本\n頭盔\n--------\n{ 前綴 }\n＋１８０（１７０－１８９）最大生命\n{ 已褻瀆 後綴 }\n+88最大生命"
	it, ok := parseWithIndex(raw, index)
	if !ok || len(it.affixes) != 2 || it.affixes[0].Text != "+180(170-189)最大生命" || it.affixes[1] != (appraisalLine{"desecrated", "+88最大生命"}) {
		t.Fatal(it.affixes)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := (&Engine{Dir: dir}).exchange(ctx, "test", 1, "Sample", strings.Repeat("X", 16385)); err == nil || ctx.Err() != nil {
		t.Fatal("oversized request was sent")
	}
}
