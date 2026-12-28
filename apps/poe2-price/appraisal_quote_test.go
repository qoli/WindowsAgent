package main

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func sampleOffers(currency string, amounts ...float64) []Offer {
	out := make([]Offer, 0, len(amounts))
	for _, n := range amounts {
		out = append(out, Offer{Amount: n, Currency: currency})
	}
	return out
}

func TestSmartBandRawOrderAndUnits(t *testing.T) {
	rates := map[string]float64{"exalted": .002814, "regal": .002668, "chaos": .04285, "vaal": .01405, "aug": .0007733, "alch": .003886, "transmute": .0007521}
	mixed := []Offer{{Amount: 1, Currency: "divine"}, {Amount: 2, Currency: "chaos"}, {Amount: 1, Currency: "vaal"}, {Amount: 40, Currency: "exalted"}, {Amount: 1, Currency: "chaos"}}
	project := func(offers []Offer, rates map[string]float64) appraisalRound {
		t.Helper()
		prev := append([]Offer(nil), offers...)
		r := projectRound(appraisalStep{}, appraisalRoundRequest{ID: "q", Round: 1}, Response{Offers: offers, Total: 5}, rates)
		if !reflect.DeepEqual(prev, offers) {
			t.Fatal("overwrote original offer order")
		}
		return r
	}
	r := project(mixed, rates)
	if math.Abs(r.LowD-.04285) > 1e-9 || math.Abs(r.HighD-.11256) > 1e-9 || r.Price != "1 D  (1 筆)\n2 C、1 C  (2 筆)\n1 V  (1 筆)\n40 E  (1 筆)" {
		t.Fatal(r)
	}
	crown := append(sampleOffers("regal", 1, 1), sampleOffers("exalted", 1, 1, 1)...)
	r = project(crown, rates)
	if r.Price != "1 R  (2 筆)\n1 E  (3 筆)" || r.LowD != .002668 || r.HighD != .002814 {
		t.Fatal("E display lost D", r)
	}
	r = project(sampleOffers("divine", .4, .7, .8, 1, 200), rates)
	if r.Price != "≈ 0.7–1 D" || r.LowD != .7 || r.HighD != 1 {
		t.Fatal("D threshold", r)
	}
	r = project(sampleOffers("exalted", 1, 1, 1, 1, 9999), rates)
	if r.Price != "≈ 1 E" || r.LowD != r.HighD {
		t.Fatal("outlier included", r)
	}
	r = project(sampleOffers("regal", 1, 1, 1, 1, 20), map[string]float64{"regal": .002668})
	if r.Price != "≈ 1 R" || r.LowD <= 0 {
		t.Fatal("unverified E rate used")
	}
	r = project(mixed, nil)
	if r.LowD != 0 || len(r.Versions) != 4 || !strings.Contains(r.Price, "2 C、1 C") || !strings.Contains(r.caption(), "缺匯率") {
		t.Fatal("missing FX", r)
	}
	mixed[0].Extra = true
	r = project(mixed, rates)
	if r.Comparable != 4 || r.Sampled != 5 || r.LowD != 0 || strings.Contains(r.Price, "1 D") || !strings.Contains(r.caption(), "強詞 1") || !strings.Contains(r.Price, "40 E") {
		t.Fatal("stronger item skewed result", r)
	}
	for i := range mixed {
		mixed[i].Extra = true
	}
	r = project(mixed, rates)
	if r.Comparable != 0 || selectedRound([]appraisalRound{r}) != nil || !strings.Contains(r.Price, "未採用") {
		t.Fatal("incomparable sample", r)
	}
	for _, id := range []string{"aug", "alch", "transmute"} {
		r = project(sampleOffers(id, 1, 1, 1, 1, 1), rates)
		if r.LowD != rates[id] || r.HighD != rates[id] || !strings.HasSuffix(r.Price, " "+shortCurrencies[id]) {
			t.Error("exact ID not retained", r)
		}
	}
}

func TestSmartSelectionIsByComparability(t *testing.T) {
	rows := []appraisalRound{
		{RequestID: "sparse", Comparable: 2, Sampled: 2, Price: "1 C、4 C"},
		{RequestID: "first", Comparable: 5, Sampled: 5, Price: "2 E"},
		{RequestID: "expensive", Comparable: 5, Sampled: 5, Price: "5 D"},
	}
	first := appraisalView{Rounds: rows}
	c := first.card(Item{Name: "測試", Base: "測試"}, "", "")
	if c.appraisal.SelectedRequestID != "first" || c.Price != "2 E" || c.Notice {
		t.Fatal(c)
	}
	rows[1].Partial = true
	rows[2].Error = "LIMIT"
	if selectedRound(rows).RequestID != "sparse" || c.appraisal.Rounds[1].Partial {
		t.Fatal("partial selection or mutation across frame")
	}
	rows[0].Comparable = 0
	if selectedRound(rows) != nil {
		t.Fatal("selected unusable round")
	}
}

func TestSmartMarkJewelBeatsBroadPrice(t *testing.T) {
	plan := samplePlan(3)
	rates := map[string]float64{"exalted": .002814, "chaos": .04285, "vaal": .01405}
	similar := []Offer{{Amount: 1, Currency: "vaal"}, {Amount: 1, Currency: "chaos"}, {Amount: 2, Currency: "chaos"}, {Amount: 40, Currency: "exalted"}, {Amount: 1, Currency: "divine", Extra: true}}
	v := appraisalView{Rounds: []appraisalRound{
		projectRound(plan[0], appraisalRoundRequest{ID: "strict", Round: 1}, Response{Total: 0, Offers: []Offer{}}, rates),
		projectRound(plan[1], appraisalRoundRequest{ID: "mark", Round: 2}, Response{Total: 5, Offers: similar}, rates),
		projectRound(plan[2], appraisalRoundRequest{ID: "broad", Round: 3}, Response{Total: 3902, Offers: sampleOffers("exalted", 1, 1, 1, 1, 2)}, rates),
	}}
	c := v.card(Item{}, "", "")
	if c.Notice || c.appraisal.SelectedRequestID != "mark" || c.Price != "1 V  (1 筆)\n1 C、2 C  (2 筆)\n40 E  (1 筆)" || !strings.Contains(c.Detail, "印記效果") {
		t.Fatal("a cheaper group replaced the original comparison", c)
	}
	for _, n := range []int{1, 2, 3, 4} {
		v.Rounds[1].Comparable = n
		if r := selectedRound(v.Rounds); r == nil || r.RequestID != "mark" {
			t.Fatal("full combination lost", n)
		}
	}
	v.Rounds[1] = projectRound(plan[1], appraisalRoundRequest{ID: "mark", Round: 2}, Response{Total: 0, Offers: []Offer{}}, rates)
	c = v.card(Item{}, "", "")
	if !c.Notice || c.appraisal.SelectedRequestID != "" || c.appraisal.ComparisonOnlyID != "broad" || !strings.Contains(c.Note, "缺同組掛單") {
		t.Fatal("loose group entered valuation", c)
	}
	e, _ := smartFixture(t)
	e.beginTrace("clipboard").report("display", c)
	events := readPriceEvents(t, e)
	if len(events) != 1 || events[0].Details["selectedRequestId"] != nil || events[0].Details["notice"] != true ||
		events[0].Details["comparisonOnlyRequestId"] != "broad" {
		t.Fatal("loose price linked", events)
	}
}

func TestSmartClosestWithinSampleTier(t *testing.T) {
	for _, pair := range []struct{ a, b, want int }{{1, 2, 1}, {2, 3, 2}, {3, 4, 1}, {4, 5, 2}, {5, 5, 1}, {5, 3, 1}, {3, 1, 1}} {
		rows := []appraisalRound{{Attempt: 1, Comparable: pair.a}, {Attempt: 2, Comparable: pair.b}}
		if r := selectedRound(rows); r == nil || r.Attempt != pair.want {
			t.Error(pair, r)
		}
	}
}

func TestSmartLayoutKeepsEveryCurrencyAndCondition(t *testing.T) {
	r := appraisalRound{appraisalStep: appraisalStep{
		Change: "原值", Detail: "閃電傷害≥12%  暴傷≥14%  印記效果≥8%"},
		Price: "≈ 0.95–1 E", SampledAt: 1350000000, Reused: true}
	r.Comparable = 5
	l := r.layout(true)
	secondary := r.layout(false)
	if len(l.prices) != 1 || len(l.conditions) != 1 || !strings.HasPrefix(r.sampledTime(), "快取 ") ||
		l.priceSize < 40 || secondary.priceSize < 30 || l.height() <= secondary.height() ||
		l.priceHeight < l.priceSize+8 || secondary.priceHeight < secondary.priceSize+8 {
		t.Fatal(l)
	}
	errRow := appraisalRound{Price: "暫無可用估值"}.layout(false)
	if errRow.quoted || errRow.priceSize >= secondary.priceSize {
		t.Fatal("status competes with a price", errRow)
	}
	r.Price = "1 神聖石、20 崇高石、4 混沌石、30 點金石、12 蛻變石"
	r.Detail = strings.Repeat("測試", 40)
	r.Change = strings.Repeat("條件", 12)
	l = r.layout(true)
	for i, line := range l.prices {
		if i+1 < len(l.prices) && !strings.HasSuffix(line, "、") {
			t.Fatal("split the amount from its currency", line)
		}
	}
	if len(l.prices) < 2 || len(l.conditions) < 3 || strings.Join(l.prices, "") != r.Price ||
		!strings.HasSuffix(strings.Join(l.conditions, ""), r.Detail) {
		t.Fatal("truncated or malformed rows", l)
	}
	for _, v := range append(l.prices, l.conditions...) {
		if !utf8.ValidString(v) {
			t.Fatal("broken Unicode")
		}
	}
}
