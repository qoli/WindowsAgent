package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

const giftText = "物品種類: 胎贈\n稀有度: 通貨\n奢華之胎贈\n--------\n物品等級: 78\n需要 327 巢裔之血\n--------\n可在創世之樹上成長為通貨\n"

func TestGiftDoesNotUseExchangeOrBareLevel(t *testing.T) {
	e := trialEngine(t)
	e.Bases = append(e.Bases, Base{"奢華之胎贈", "Lavish Wombgift", "wombgift"})
	item, ok := parseItem(giftText)
	if !ok || item.wombgift == nil || item.Metrics["hiveblood"] != 327 || item.Metrics["ilvl"] != 78 {
		t.Fatal(item)
	}
	item.trace = e.beginTrace("clipboard")
	card, _ := runSmart(t, e, item, 3*time.Second, func(q map[string]any) map[string]any {
		g, ok := q["wombgift"].(map[string]any)
		if !ok || q["base"] != "Lavish Wombgift" || g["level"] != float64(78) || g["hiveblood"] != float64(327) || q["filters"] != nil || q["trial"] != nil || q["name"] != nil {
			t.Fatal("wrong lookup", q)
		}
		return map[string]any{"total": 57, "examined": 10, "partial": false, "sampledAt": time.Now().Unix(), "offers": sampleOffers("chaos", 2, 2, 3, 3, 4)}
	})
	if card.Source != "胎贈比價" || card.Price != "≈ 2–3 C" || card.Notice || card.Detail != "物等 78  ·  巢裔之血 327" || card.appraisal == nil || card.appraisal.SelectedRequestID == "" {
		t.Fatal(card)
	}
	for _, raw := range []string{
		strings.Replace(giftText, "物品等級: 78", "物品等級: 101", 1),
		strings.Replace(giftText, "需要 327 巢裔之血", "", 1),
		strings.Replace(giftText, "需要 327", "備註: 1\n需要 327", 1),
		strings.Replace(giftText, "需要 327", "需要 3.27", 1),
		strings.Replace(giftText, "需要 327", "需要 0", 1),
		strings.Replace(giftText, "需要 327", "需要 327 巢裔之血\n需要 327", 1),
		strings.Replace(giftText, "物品種類: 胎贈", "物品種類: 通貨", 1),
		strings.Replace(giftText, "奢華之胎贈", "虛構之胎贈", 1),
		giftText + "已汙染", giftText + "未鑑定", giftText + "堆疊數量: 2/2",
	} {
		it, ok := parseItem(raw)
		if !ok || len(e.plan(it)) > 0 {
			t.Fatal("unsafe gift", it)
		}
		c := e.refresh(context.Background(), it, func(Card) { t.Error("invalid gift queried") })
		if !c.Notice || c.Price != "胎贈資料不完整" {
			t.Fatal(c)
		}
	}
}

func TestGiftTooltipConfirmsBothProperties(t *testing.T) {
	catalog := Catalog{{"奢華之胎贈", "Lavish Wombgift", "wombgift"}}
	tip := Tooltip{Rarity: "currency", Base: "奢華之胎贈", Name: "奢華之胎贈", Action: "stash", Stack: 1, Stats: []string{"物品等級:78", "需要327巢裔之血"}}
	x, ok := tip.item(catalog)
	if !ok || x.wombgift == nil || *x.wombgift != (wombgiftSpec{78, 327}) {
		t.Fatal(x)
	}
	for _, stats := range [][]string{{"物品等級:78"}, {"物品等級:78", "需要32O巢裔之血"}, {"物品等級:78", "需要327巢裔之血", "致命"}} {
		tip.Stats = stats
		if _, ok := tip.item(catalog); ok {
			t.Fatal("unsafe gift OCR", stats)
		}
	}
}
