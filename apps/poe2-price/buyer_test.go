package main

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestBuyerWeaponPanel(t *testing.T) {
	raw := `物品種類: 雙手劍
稀有度: 稀有
測試物品
測試巨劍
--------
物理傷害: 130-215
元素傷害: 8-25, 10-23
暴擊率: 7.75%
每秒攻擊次數: 1.20
--------
物品等級: 80
--------
{ 前綴 "範例" (階層：1) }
附加 8 至 20 物理傷害
--------
備註: 測試`
	it, ok := parseWithIndex(raw, sampleIndex)
	if !ok {
		t.Fatal("fixture")
	}
	q := planningInput(it, Request{Base: "Test Sword", Rarity: "rare"})
	for k, n := range map[string]float64{"aps": 1.2, "dps": 246.6, "pdps": 207, "edps": 39.6, "crit": 7.75} {
		if q.Strategy != buyerStrategy || q.Metrics[k] != n {
			t.Errorf("%s expected %g, got %v", k, n, q.Metrics)
		}
	}
	chaos, ok := parseWithIndex(strings.Replace(raw, "元素傷害", "混沌傷害", 1), sampleIndex)
	if !ok || chaos.Metrics["edps"] != 0 || chaos.Metrics["dps"] != 246.6 {
		t.Fatal("elemental and chaos damage conflated")
	}
	step := appraisalStep{Detail: "武器實值", Change: "原值", Filters: []Filter{{"dps", 246.6}, {"pdps", 207}, {"crit", 7.75}, {"aps", 1.2}}}
	if !step.valid(true) || step.valid(false) {
		t.Fatal("wrong strategy limits")
	}
	for _, invalid := range []Filter{{"es", 135.5}, {"x12", 1.2}, {"dps", 123.0001}, {"crit", 107}, {"aps", 0}, {"freeform", 2}} {
		step.Filters = []Filter{invalid}
		if step.valid(true) {
			t.Fatal("unchecked bound", invalid)
		}
	}
}

func spreadReply(offers []Offer, total int) map[string]any {
	r := askReply(offers, total)
	ranks := []int{1, 2, 8, 14, 20, 26, 32, 38, 44, 50}
	if total <= 10 {
		ranks = make([]int, total)
		for i := range ranks {
			ranks[i] = i + 1
		}
	}
	r["strategy"], r["window"], r["ranks"] = buyerStrategy, min(total, 50), ranks
	return r
}

func TestBuyerProjectionKeepsOrderExclusionsAndCeiling(t *testing.T) {
	raw := sampleOffers("divine", 1, 2, 3, 4, 5, 6, 7, 8, 9, 10)
	raw[2].Repeat, raw[3].OtherDomain, raw[6].Extra = true, true, true
	raw[0].Better = true
	frozen := append([]Offer{}, raw...)
	project := func() appraisalRound {
		return projectRound(samplePlan(1)[0], appraisalRoundRequest{ID: "b", Round: 1},
			Response{Strategy: buyerStrategy, Window: 50, Total: 466, Offers: raw}, nil)
	}
	r := project()
	// Comparable 1,2,5,6,8,9,10. A single stronger offer cannot impose a cap.
	if r.LowD != 3.5 || r.MedianD != 6 || r.HighD != 8.5 || r.CeilingD != 0 || r.Repeated != 1 || r.OtherDomain != 1 || r.Comparable != 7 || !reflect.DeepEqual(frozen, raw) {
		t.Fatalf("invalid sample %+v", r)
	}
	raw[1].Better = true
	r = project()
	if r.LowD != 3.5 || r.MedianD != 6 || r.HighD != 8.5 || r.CeilingD != 0 || len(r.Uncapped) != 0 {
		t.Fatal("only two independent better asks", r)
	}
	raw[4].Better = true
	r = project()
	if r.Price != "≈ 3.5–5 D" || r.LowD != 3.5 || r.MedianD != 5 || r.HighD != 5 || r.CeilingD != 5 || !reflect.DeepEqual(r.Uncapped, []float64{3.5, 6, 8.5}) {
		t.Fatal("bad ceiling", r)
	}
	words := strings.Join(r.layout(true).conditions, " ")
	for _, part := range []string{"重複 1", "可比 7", "強詞 1", "異類詞 1", "已封頂"} {
		if !strings.Contains(words, part) {
			t.Fatal(words)
		}
	}
	if !strings.Contains(r.caption(), "前 50 取 10") {
		t.Fatal(r.caption())
	}
	raw[5].Currency = "unknown"
	if x := project(); x.LowD != 0 || x.MedianD != 0 || !strings.Contains(strings.Join(x.layout(true).conditions, ""), "缺匯率") {
		t.Fatal("converted only a subset", x)
	}
	for i := range raw {
		raw[i] = Offer{Amount: float64(10 - i), Currency: "divine"}
	}
	r = project()
	if r.LowD != 3.25 || r.MedianD != 5.5 || r.HighD != 7.75 || r.depthTier() != 3 {
		t.Fatal("ten-offer band", r)
	}
	for i := 0; i < 6; i++ {
		raw[i].Repeat = true
	}
	r = project()
	if r.LowD != 0 || r.MedianD != 0 || r.Price == "" || r.Comparable != 4 {
		t.Fatal("sparse sample valued", r)
	}
}

func TestBuyerReceiptValidation(t *testing.T) {
	decode := func(q map[string]any) error {
		b, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		_, err = decodeAppraisalRound(b)
		return err
	}
	valid := func() map[string]any { return spreadReply(sampleOffers("exalted", 1, 1, 2, 2, 3, 4, 5, 6, 8, 9), 400) }
	if err := decode(valid()); err != nil {
		t.Fatal(err)
	}
	if err := decode(spreadReply([]Offer{}, 0)); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(map[string]any){
		func(r map[string]any) { delete(r, "strategy") },
		func(r map[string]any) { r["window"] = 401 },
		func(r map[string]any) { r["ranks"].([]int)[1] = 1 },
		func(r map[string]any) { r["ranks"].([]int)[9] = 51 },
		func(r map[string]any) { r["offers"] = r["offers"].([]Offer)[:8] },
		func(r map[string]any) {
			r["offers"].([]Offer)[0].OtherDomain = true
			r["offers"].([]Offer)[0].Better = true
		},
		func(r map[string]any) {
			r["offers"].([]Offer)[0].UnknownSeller = true
			r["offers"].([]Offer)[0].Better = true
		},
		func(r map[string]any) { r["partial"] = true; r["nextStep"] = samplePlan(1)[0] },
		func(r map[string]any) { r["sampledAt"] = 0 },
	} {
		r := valid()
		mutate(r)
		if decode(r) == nil {
			t.Error("accepted malformed sample", r)
		}
	}
}

func TestBuyerSaturationAndLedgerEvents(t *testing.T) {
	t.Parallel()
	e, it := smartFixture(t)
	steps := samplePlan(3)
	narrow := appraisalStep{Detail: "三條核心及第四條", Change: "加條件", Role: "narrow", Filters: append(append([]Filter{}, steps[0].Filters...), Filter{"x12", 4})}
	var first, second string
	c, _ := runSmart(t, e, it, 13*time.Second, func(q map[string]any) map[string]any {
		if q["strategy"] != buyerStrategy {
			t.Fatal("legacy request")
		}
		return weightResponse(steps)
	}, func(q map[string]any) map[string]any {
		first = q["id"].(string)
		r := spreadReply(sampleOffers("exalted", 1, 2, 3, 4, 5, 6, 7, 8, 9, 10), 300)
		r["nextStep"] = narrow
		return r
	}, func(q map[string]any) map[string]any {
		second = q["id"].(string)
		if q["round"] != 2.0 || len(q) != 6 {
			t.Fatal(q)
		}
		return spreadReply(sampleOffers("divine", 5, 6), 2)
	})
	if c.Notice || c.appraisal.SelectedRequestID != first || len(c.appraisal.Rounds) != 2 || c.appraisal.Rounds[1].Detail != narrow.Detail || math.Abs(c.appraisal.Rounds[0].MedianD-5.5*.002814) > 1e-9 {
		t.Fatal("thin extension hid original", c)
	}
	logged := false
	for _, rec := range readPriceEvents(t, e) {
		d := rec.Details
		if rec.Event == "query" && d["requestId"] == second {
			logged = d["sample"] == "spread" && d["strategy"] == buyerStrategy && d["conditions"] == narrow.Detail && d["limit"] == 10.0
		}
		if rec.Event == "response" && d["requestId"] == first {
			if d["window"] != 50.0 || len(d["ranks"].([]any)) != 10 || d["projection"] == nil {
				t.Fatal("missing sample receipt")
			}
		}
		if rec.Event == "display" && d["selectedRequestId"] != first {
			t.Fatal("linked wrong round")
		}
	}
	if !logged {
		t.Fatal("logged the discarded broadening step")
	}
}

func TestBuyerNoticeAndTightening(t *testing.T) {
	step := appraisalStep{Role: "reference", Detail: "陷阱傷害≥11%", Change: "單詞參考", Filters: []Filter{{"x345", 11}}}
	r := projectRound(step, appraisalRoundRequest{ID: "x", Round: 1}, Response{Strategy: buyerStrategy, Total: 5, Offers: sampleOffers("divine", 1, 2, 3, 4, 5)}, nil)
	c := (appraisalView{Rounds: []appraisalRound{r}}).card(Item{}, "", "")
	if !c.Notice || c.appraisal.SelectedRequestID != "" || c.appraisal.ComparisonOnlyID != "x" || !strings.Contains(c.Note, "不納入估值") {
		t.Fatal("single modifier valued")
	}
	s := samplePlan(3)
	s[0].Filters[0].Min = 15
	middle := s[1]
	middle.Filters = append([]Filter{}, middle.Filters...)
	middle.Filters[0].Min = 13
	middle.Role = "tighten"
	reply := Response{Total: 350, NextStep: &middle}
	if !validContinuation(s, 1, reply) || validContinuation(s, 0, reply) || validContinuation(s, 2, reply) {
		t.Fatal("midpoint bounds")
	}
	rows := []appraisalRound{{appraisalStep: s[1], Attempt: 2, Comparable: 10, Strategy: buyerStrategy}, {appraisalStep: middle, Attempt: 3, Comparable: 6, Strategy: buyerStrategy}}
	if selectedRound(rows).Attempt != 3 {
		t.Fatal("ignored similarly supported tighter match")
	}
	middle.Filters[0].Min = 16
	if validContinuation(s, 1, reply) {
		t.Fatal("out of bounds")
	}
}

func weightResponse(steps []appraisalStep) map[string]any {
	return map[string]any{"strategy": buyerStrategy, "plan": steps, "weightsId": strings.Repeat("a", 64), "ranking": []affixRank{
		{Key: "x2231156303", Kind: "damage", Base: 89, Score: 89, Tier: 1},
		{Key: "x3556824919", Kind: "critical", Base: 88, Score: 100, Tier: 1},
		{Key: "x712554801", Kind: "mark", Base: 74, Score: 81, Tier: 2},
		{Key: "x12", Kind: "extra", Base: 78, Score: 78},
	}}
}

func TestWeightReceipt(t *testing.T) {
	decode := func(m map[string]any) error {
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		_, err = decodeAppraisalPlan(b)
		return err
	}
	good := weightResponse(samplePlan(3))
	if err := decode(good); err != nil {
		t.Fatal(err)
	}
	delete(good, "plan")
	good["error"] = "NO_MATCH"
	if err := decode(good); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(map[string]any, []affixRank){
		func(m map[string]any, _ []affixRank) { m["strategy"] = "buyer-v2" },
		func(m map[string]any, _ []affixRank) { m["weightsId"] = "invalid" },
		func(m map[string]any, _ []affixRank) { delete(m, "ranking"); delete(m, "weightsId") },
		func(m map[string]any, r []affixRank) { m["ranking"] = r[:2] },
		func(_ map[string]any, r []affixRank) { r[3] = r[1] },
		func(_ map[string]any, r []affixRank) { r[3].Key = "invented" },
		func(_ map[string]any, r []affixRank) { r[0].Score = 0 },
		func(_ map[string]any, r []affixRank) { r[0].Score = -1 },
		func(_ map[string]any, r []affixRank) { r[0].Kind = "arbitrary text" },
		func(_ map[string]any, r []affixRank) { r[0].Base = 101 },
		func(_ map[string]any, r []affixRank) { r[1].Tier = 2 },
		func(_ map[string]any, r []affixRank) { r[2].Score = 90 },
	} {
		m := weightResponse(samplePlan(3))
		change(m, m["ranking"].([]affixRank))
		if decode(m) == nil {
			t.Fatal("accepted malformed receipt", m)
		}
	}
}
