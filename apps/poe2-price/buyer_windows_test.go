package main

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

// Exercise the actual GDI font, suffixes, upper-bound glyph and a long
// refinement on a memory bitmap. No input, hotkeys or visible window.
func TestBuyerBitmap(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	now := time.Now()
	var s Session
	defer s.clear()
	for _, old := range stackExamples(now)[:2] {
		completeQuote(t, &s, old.until.Add(-displayTime), old.rarity, old.card)
	}
	strict := appraisalStep{Detail: "物理DPS≥207  總DPS≥246.6  武器暴擊率≥7.75%", Change: "原值", Filters: []Filter{{"pdps", 207}, {"dps", 246.6}, {"crit", 7.75}}}
	narrow := appraisalStep{Detail: strict.Detail + "  每秒攻擊次數≥1.2", Role: "narrow", Change: "加條件", Filters: append(strict.Filters, Filter{"aps", 1.2})}
	view := appraisalView{}
	for i, step := range []appraisalStep{strict, narrow} {
		offers := sampleOffers("exalted", 1, 1, 2, 5, 12, 17, 17, 17, 17, 17)
		offers[0].Better, offers[1].Better = true, true
		if i == 0 {
			offers[3].Repeat, offers[4].OtherDomain, offers[5].Extra = true, true, true
		}
		r := Response{Strategy: buyerStrategy, Window: 50, Total: 10000, Offers: offers, SampledAt: now.Add(-10 * time.Second).Unix(), Reused: i == 1}
		view.Rounds = append(view.Rounds, projectRound(step, appraisalRoundRequest{ID: string(rune('a' + i)), Round: i + 1}, r, map[string]float64{"exalted": .002887}))
	}
	card := view.card(Item{Name: "測試樣本", Base: "雙手巨劍"}, "", "")
	card.Source += "   ·   進階"
	if card.Price != "≤ 1 E" || card.appraisal.SelectedRequestID != "b" || !strings.Contains(card.Note, "封頂") {
		t.Fatal("expected capped price on narrowed sample", card)
	}
	completeQuote(t, &s, now, "rare", card)
	for _, scale := range []int32{78, 100, 111, 165} {
		file := ""
		if scale == 111 {
			file = "buyer-stack.png"
		}
		img := writeTestBitmap(t, s, scale, file, now)
		if width, height := dimensions(s); width != panelW || height > 700 || img.Bounds().Dy() == 0 {
			t.Fatal("unexpected buyer layout", width, height)
		}
	}
}
