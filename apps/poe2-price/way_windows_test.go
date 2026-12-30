package main

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

// A memory DC only. No desktop capture, app window or input is involved.
func TestWayOffscreen(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	now := time.Now()
	it, q, w := waySample(t)
	zero := 0
	lo, hi := 50., 74.
	r := w.Rows[1]
	ward := wayCondition{&zero, "explicit.stat_23", &lo, &hi}
	w.Rows = append(w.Rows, wayRow{1440, 10, 900, 1800, r.First, r.Last, []wayCondition{r.Conditions[1], ward}},
		wayRow{680, 8, 500, 890, r.First, r.Last, []wayCondition{r.Conditions[0], ward}})
	failed := appraisalView{Reason: "LIMIT"}
	card := wayResult{req: q, quote: &w}.merge(it, failed.card(it, "", "Radar  ·  3.25 神聖石"), true)
	card.Source += "   ·   進階"
	gem, _ := parseItem(waySupport)
	gq, _ := wayFixture(t).wayInput(gem)
	gw := wayQuote{Kind: "lineage", Base: gq.Base, Hour: now.Truncate(time.Hour).Unix(), Volume: 5863, ExPerDiv: 350, Rows: []wayRow{{Ex: 15.6}}}
	gc := wayResult{req: gq, quote: &gw}.merge(gem, Card{Source: "通貨交易所", Title: gem.title(), Price: "≈ 0.00445 D", Detail: "每個 0.00445 D   ·   1 D ≈ 224.72 個", Note: "poe.ninja  ·  08:00:00 讀取", unitD: .00445}, true)
	bq := wayRequest{Kind: "base", Base: "Test", Level: 81, Variant: "normal"}
	bw := wayQuote{Kind: "base", Base: "Test", Day: w.Day, Rows: []wayRow{{5, 47, 3, 6, r.First, r.Last, nil}}, ExPerDiv: 350}
	bc := wayResult{req: bq, quote: &bw}.merge(Item{Rarity: "rare", Name: "測試樣本", Base: "坎達劍"}, failed.card(it, "", ""), true)
	s := Session{Rarity: "unique", Card: card, Until: now.Add(displayTime), recent: []notification{{bc, "rare", now.Add(49 * time.Second)}, {gc, "gem", now.Add(29 * time.Second)}}}
	if !strings.Contains(summaryLayout(bc).caption, "未計詞綴") || !strings.Contains(summaryLayout(gc).caption, "需複核") || !strings.Contains(summaryLayout(card).caption, "3 組") {
		t.Fatal("summary lost scope")
	}
	writeTestBitmap(t, s, 111, "way-groups.png", now)
	s.Card, s.Rarity, s.recent = gc, "gem", []notification{{card, "unique", now.Add(30 * time.Second)}}
	writeTestBitmap(t, s, 111, "way-exchange.png", now)
	s.Card, s.Rarity, s.recent = bc, "rare", nil
	writeTestBitmap(t, s, 111, "way-base.png", now)
	primary := Card{Title: it.title(), Source: "同類掛價   ·   進階", Price: "6–7 D", Detail: "同名同基底，未限定詞綴數值", Note: "官方市集  ·  取 5 / 213 筆  ·  非成交價"}
	s.Card, s.Rarity = wayResult{req: q, quote: &w}.merge(it, primary, true), "unique"
	writeTestBitmap(t, s, 111, "way-secondary.png", now)
	for _, pct := range []int32{78, 100, 165} {
		writeTestBitmap(t, s, pct, "", now)
	}
}
