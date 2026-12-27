package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testJewel = "物品種類: 珠寶\n稀有度: 稀有\n測試樣本\n綠寶石\n--------\n{ 前綴 (階層: 2) }\n增加 12(8-12)% 閃電傷害\n{ 後綴 (階層: 2) }\n增加 14(12-18)% 暴擊傷害加成\n"

func TestJewelMatchingAndWidening(t *testing.T) {
	e := Engine{Bases: Catalog{{"綠寶石", "Emerald", "jewel"}}, Jewels: jewelMods{
		"增加#%閃電傷害":   {"j2231156303", "explicit.stat_2231156303", "閃電傷害"},
		"增加#%暴擊傷害加成": {"j3556824919", "explicit.stat_3556824919", "暴擊傷害加成"},
	}}
	it, ok := parseItem(testJewel)
	if !ok || !it.Advanced {
		t.Fatal("advanced jewel")
	}
	e.identifyJewel(&it, strings.Split(testJewel, "\n"))
	stages := e.plan(it)
	if len(stages) != 3 || len(stages[0].request.Filters) != 2 || stages[0].request.Filters[0] != (Filter{"j2231156303", 10}) || stages[0].request.Filters[1] != (Filter{"j3556824919", 11}) || len(stages[1].request.Filters) != 1 || len(stages[2].request.Filters) != 0 {
		t.Fatal(stages)
	}
	for _, text := range []string{strings.ReplaceAll(strings.ReplaceAll(testJewel, "前綴", "固定"), "後綴", "固定"), testJewel + "--------\n未鑑定", strings.Replace(testJewel, "綠寶石", "皮革腰帶", 1)} {
		it, _ := parseItem(text)
		e.identifyJewel(&it, strings.Split(text, "\n"))
		if len(it.jewel) > 0 {
			t.Error("unverified stat")
		}
	}
}

func TestKeyAndCacheValidity(t *testing.T) {
	if clipboardKey(cash) != "ae3622f7e43fcbca30f550af7dafdbf4b9d84a0e5eed95957cc21181db598c3a" ||
		clipboardKey(strings.TrimSuffix(strings.ReplaceAll(cash, "\r", ""), "\n")) != clipboardKey(cash) ||
		clipboardKey(cash) == clipboardKey(strings.Replace(cash, "6/20", "7/20", 1)) {
		t.Fatal("different canonicalization")
	}
	tip := Tooltip{Name: "stone", Stats: []string{"b", "a"}}
	before := tip.digest()
	if tip.Stats[0] != "b" {
		t.Fatal("mutated order")
	}
	tip.Stats = []string{"a", "b"}
	if before != tip.digest() {
		t.Fatal("stat order affected identity")
	}
	tip.Stats[1] = "c"
	if before == tip.digest() {
		t.Fatal("roll did not affect identity")
	}
	now := time.Now()
	c := cachedPrice{Hit: true, CheckID: strings.Repeat("a", 32), Title: "test", Price: "1 D", DisplayAt: now.Format(time.RFC3339Nano)}
	if _, ok := c.card(now, ""); !ok {
		t.Fatal("cache miss")
	}
	for _, clock := range []time.Time{now.Add(49 * time.Hour), now.Add(-6 * time.Second)} {
		if _, ok := c.card(clock, ""); ok {
			t.Fatal("invalid age")
		}
	}
	if _, ok := c.card(now, c.CheckID); ok {
		t.Fatal("self lookup")
	}
	if _, err := decodeReply([]byte(`{"cache":{"hit":false},"offers":[],"total":0,"partial":false}`), false); err == nil {
		t.Fatal("cache reply allowed as market reply")
	}
}

func TestCacheThenFreshAndRetainedOnFailure(t *testing.T) {
	for _, success := range []bool{true, false} {
		var table exchangeTable
		if err := json.Unmarshal([]byte(`{"core":{"primary":"divine"},"items":[{"id":"chaos","name":"Chaos Orb"}],"lines":[{"id":"chaos","primaryValue":0.04},{"id":"regal","primaryValue":0.002},{"id":"regal","primaryValue":0.003}]}`), &table); err != nil {
			t.Fatal(err)
		}
		table.Fetched = time.Now()
		details := map[string]any{}
		table.addRates(details, nil)
		if rates := details["rates"].(map[string]float64); len(rates) != 1 || rates["chaos"] != .04 {
			t.Fatal("ambiguous rate", details)
		}
		e := Engine{Dir: t.TempDir(), Config: Settings{PriceCache: true, League: "Test"}, exchanges: map[string]*exchangeTable{"Currency": &table}}
		if success {
			e.Variants = []Variant{{Rarity: "currency", BaseTW: "混沌石", BaseEN: "Chaos Orb"}}
		}
		it, _ := parseItem(cash)
		it.itemKey = clipboardKey(cash)
		it.trace = priceTrace{source: "clipboard", check: strings.Repeat("b", 32)}
		before := strings.Repeat("a", 32)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			for ctx.Err() == nil {
				raw, err := os.ReadFile(filepath.Join(e.Dir, "query.json"))
				if err != nil {
					time.Sleep(time.Millisecond)
					continue
				}
				var req cacheRequest
				if json.Unmarshal(raw, &req) != nil || req.ItemKey != it.itemKey || req.Source != "clipboard" || req.Mode != "cache" || req.CheckID != it.trace.check || req.League != "Test" {
					t.Error("wrong cache query")
					return
				}
				reply := Response{ID: req.ID, League: req.League, At: req.At, Cache: &cachedPrice{Hit: true, CheckID: before, DisplayAt: time.Now().Format(time.RFC3339Nano), Title: "混沌石", Price: "0.15 D", Provider: "通貨交易所"}}
				data, _ := json.Marshal(reply)
				if err := os.WriteFile(filepath.Join(e.Dir, "offer-"+req.ID+".json"), data, 0600); err != nil {
					t.Error(err)
				}
				return
			}
		}()
		var preview []Card
		card := e.lookup(ctx, it, func(c Card) { preview = append(preview, c) })
		cancel()
		<-finished
		if len(preview) != 1 || preview[0].CachedFrom != before || !strings.Contains(preview[0].Source, "正在更新") {
			t.Fatal(preview)
		}
		if success && (card.CachedFrom != "" || card.Price != "≈ 0.24 D") {
			t.Fatal(card)
		}
		if !success && (card.CachedFrom != before || card.Price != "0.15 D" || !strings.Contains(card.Note, "未取得報價")) {
			t.Fatal(card)
		}
	}
}

func TestQuestNeverUsesSameNamedTradable(t *testing.T) {
	e := Engine{Config: Settings{PriceCache: true}}
	it, _ := parseItem("物品種類: 任務物品\n稀有度: 任務\n覲見國王\n--------\n")
	card := e.lookup(context.Background(), it, func(Card) { t.Error("unexpected price") })
	if !card.Notice || card.Price != "任務物品" || card.subtotalD != 0 {
		t.Fatal(card)
	}
}
