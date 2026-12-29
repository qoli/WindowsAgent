package main

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAutomaticPricingBitmap(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	now := time.Now()
	offers := append(sampleOffers("chaos", 2, 5, 8, 10), sampleOffers("divine", 1, 1, 1, 1, 2)...)
	step := referenceSteps()[0]
	r := projectRound(step, appraisalRoundRequest{ID: "a", Round: 1}, Response{
		Strategy: buyerStrategy, Total: 9, Window: 9, Offers: offers, SampledAt: now.Unix(),
	}, map[string]float64{"chaos": .04})
	c := (appraisalView{Rounds: []appraisalRound{r}}).card(Item{Name: "測試樣本", Base: "實用腰帶"}, "", "")
	c.Source += "   ·   進階"
	if !c.Notice || !strings.Contains(c.Price, " C") || !strings.Contains(c.Price, " D") ||
		!strings.Contains(c.Detail, "0.5") || !strings.Contains(summaryLayout(c).caption, "不納入估值") {
		t.Fatal("reference lost conditions, warning or native currencies", c)
	}
	s := Session{Rarity: "magic", Card: c, Until: now.Add(displayTime)}
	for _, scale := range []int32{78, 100, 111, 165} {
		file := ""
		if scale == 111 {
			file = "automatic-reference.png"
		}
		img := writeTestBitmap(t, s, scale, file, now)
		if w, h := dimensions(s); w != panelW || h > 490 || img.Bounds().Dy() != int((canvas{pct: scale}).u(h)) {
			t.Fatal("unexpected reference layout", w, h)
		}
	}
}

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
		offers[0].Better, offers[1].Better, offers[2].Better = true, true, true
		if i == 0 {
			offers[3].Repeat, offers[4].OtherDomain, offers[5].Extra = true, true, true
		}
		r := Response{Strategy: buyerStrategy, Window: 50, Total: 10000, Offers: offers, SampledAt: now.Add(-10 * time.Second).Unix(), Reused: i == 1}
		view.Rounds = append(view.Rounds, projectRound(step, appraisalRoundRequest{ID: string(rune('a' + i)), Round: i + 1}, r, map[string]float64{"exalted": .002887}))
	}
	card := view.card(Item{Name: "測試樣本", Base: "雙手巨劍"}, "", "")
	card.Source += "   ·   進階"
	if card.Price != "≤ 2 E" || card.appraisal.SelectedRequestID != "b" || !strings.Contains(card.Note, "封頂") || !strings.Contains(card.Note, "需複核") {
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

// A second screenshot exercises the source-specific plan and a mixed
// currency sample, with the loose comparison promoted above zero-hit rows.
func TestSourceBitmap(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	now := time.Now()
	item := Item{Name: "測試樣本", Base: "毀滅者之弓"}
	for _, multi := range []bool{false, true} {
		v := sourceView(now)
		file := "source-bow.png"
		if multi {
			file = "source-mixed.png"
			offers := append(sampleOffers("chaos", 10, 15), sampleOffers("divine", 3, 5, 5, 7, 9, 13, 15)...)
			offers[0].Better, offers[1].Better = true, true
			v.Rounds[0] = projectRound(sourceGroups()[0], appraisalRoundRequest{ID: "a", Round: 1}, Response{Strategy: buyerStrategy, Total: 9, Window: 9, Offers: offers, SampledAt: now.Unix()}, map[string]float64{"chaos": .05094, "exalted": .002833})
		}
		c := v.card(item, "", "")
		c.Source += "   ·   進階"
		s := Session{Rarity: "rare", Card: c, Until: now.Add(displayTime)}
		for _, scale := range []int32{78, 100, 111, 165} {
			name := ""
			if scale == 111 {
				name = file
			}
			img := writeTestBitmap(t, s, scale, name, now)
			w, h := dimensions(s)
			if w != panelW || h > 650 || img.Bounds().Dy() != int((canvas{pct: scale}).u(h)) {
				t.Fatal("unexpected native quote layout", w, h)
			}
		}
	}
}
