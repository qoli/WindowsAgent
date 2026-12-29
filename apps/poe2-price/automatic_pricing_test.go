package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func referenceSteps() []appraisalStep {
	return []appraisalStep{
		{Detail: "閃電抗性≥40%  藥劑每秒充能≥0.5", Change: "條件參考", Role: "reference", Filters: []Filter{{"x27", 40}, {"x731781020", .5}}},
		{Detail: "閃電抗性≥38%  藥劑每秒充能≥0.475", Change: "微調數值", Role: "reference", Filters: []Filter{{"x27", 38}, {"x731781020", .475}}},
		{Detail: "閃電抗性≥36%", Change: "保留主詞", Role: "reference", Filters: []Filter{{"x27", 36}}},
	}
}

func referencePlan(steps []appraisalStep) map[string]any {
	p := weightResponse(steps)
	p["ranking"] = []affixRank{{Key: "x27", Kind: "resist", Base: 71, Score: 78, Tier: 2},
		{Key: "x731781020", Kind: "flask", Base: 53, Score: 60, Tier: 2}}
	return p
}

func TestAutomaticPricingBounds(t *testing.T) {
	decode := func(steps []appraisalStep) error {
		t.Helper()
		body, err := json.Marshal(referencePlan(steps))
		if err != nil {
			t.Fatal(err)
		}
		_, err = decodeAppraisalPlan(body)
		return err
	}
	steps := referenceSteps()
	if err := decode(steps); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func([]appraisalStep){
		func(p []appraisalStep) { p[1].Role = "" },
		func(p []appraisalStep) { p[1].Filters[0].Min = 41 },
		func(p []appraisalStep) { p[0].Filters[1].Min = .5001 },
		func(p []appraisalStep) { p[1].Filters[0].Min = 38.5 },
		func(p []appraisalStep) { p[1] = p[0] },
		func(p []appraisalStep) { p[2].Filters[0].Key = "ilvl" },
		func(p []appraisalStep) { p[2].Filters[0].Key = "x404" },
	} {
		p := referenceSteps()
		mutate(p)
		if decode(p) == nil {
			t.Fatal("invalid reference accepted", p)
		}
	}
	level := []appraisalStep{{Detail: "物等≥81", Change: "物等參考", Role: "reference", Filters: []Filter{{"ilvl", 81}}}}
	if err := decode(level); err != nil {
		t.Fatal(err)
	}
	level[0].Filters[0].Min = 101
	if decode(level) == nil {
		t.Fatal("out-of-range item level")
	}
	level[0].Filters[0].Min = 81
	level[0].Role = ""
	if decode(level) == nil {
		t.Fatal("level-only valuation")
	}
	for _, k := range []string{"x731781020", "x1102738251", "x2200293569", "x185580205", "x1873752457"} {
		s := steps[0]
		s.Filters = []Filter{{k, 0.45}}
		if !s.valid(true) || s.valid(false) {
			t.Fatal(k)
		}
	}
}

func TestReferenceContinuationMustBeNeededAndPreapproved(t *testing.T) {
	p := referenceSteps()
	r := Response{NextStep: &p[1], Total: 302, Offers: []Offer{{Currency: "chaos", Amount: 1, Extra: true}}}
	if !validContinuation(p, 0, r) {
		t.Fatal("all excluded must allow relaxation")
	}
	r.Offers[0].Extra = false
	if validContinuation(p, 0, r) {
		t.Fatal("replaced a usable reference")
	}
	r.Offers = nil
	r.Total = 0
	if !validContinuation(p, 0, r) {
		t.Fatal("complete empty response")
	}
	r.Partial = true
	if validContinuation(p, 0, r) {
		t.Fatal("partial sample allowed a continuation")
	}
	r.Partial = false
	r.NextStep = &p[2]
	if validContinuation(p, 0, r) || validContinuation(p, 2, r) {
		t.Fatal("skipped or extra round")
	}
	different := referenceSteps()[1]
	different.Filters[0].Min = 36
	r.NextStep = &different
	if validContinuation(p, 0, r) {
		t.Fatal("unplanned threshold")
	}
}

func TestAutomaticPricingBindsLevelToAdvancedCopy(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"different", "plain", "ocr", "missing"} {
		t.Run(mode, func(t *testing.T) {
			e, it := smartFixture(t)
			level := 80.0
			switch mode {
			case "different":
				level = 79
			case "plain":
				it.Advanced = false
			case "ocr":
				it.trace = e.beginTrace("ocr")
			case "missing":
				delete(it.Metrics, "ilvl")
			}
			card, _ := runSmart(t, e, it, 2*time.Second, func(q map[string]any) map[string]any {
				return referencePlan([]appraisalStep{{Detail: "物等參考", Change: "物等參考", Role: "reference", Filters: []Filter{{"ilvl", level}}}})
			})
			if !card.Notice || card.appraisal == nil || card.appraisal.Reason != "BRIDGE" || len(card.appraisal.Rounds) != 0 {
				t.Fatal("unexpected item level reached the market", card)
			}
		})
	}
}

func TestAutomaticPricingUsesSecondGroupAfterExclusions(t *testing.T) {
	t.Parallel()
	e, it := smartFixture(t)
	steps := referenceSteps()
	var chosen string
	card, _ := runSmart(t, e, it, 12*time.Second, func(q map[string]any) map[string]any {
		return referencePlan(steps)
	}, func(q map[string]any) map[string]any {
		offers := sampleOffers("exalted", 1, 2, 3, 4, 5, 6, 7, 8, 9, 10)
		for i := range offers {
			offers[i].Extra = true
		}
		r := spreadReply(offers, 230)
		r["nextStep"] = steps[1]
		return r
	}, func(q map[string]any) map[string]any {
		if q["round"] != 2.0 || len(q) != 6 {
			t.Fatal(q)
		}
		chosen = q["id"].(string)
		r := spreadReply(sampleOffers("divine", 2, 2, 3, 4, 5), 5)
		r["busyRetry"] = true
		return r
	})
	v := card.appraisal
	if !card.Notice || v.SelectedRequestID != "" || v.ComparisonOnlyID != chosen || v.displayRows()[0].Attempt != 2 ||
		!strings.Contains(card.Price, "條件參考") || !strings.Contains(card.Detail, "0.475") || !strings.Contains(card.Note, "不納入估值") {
		t.Fatal(card)
	}
	if v.Rounds[1].MedianD != 0 || strings.Contains(strings.Join(v.Rounds[1].layout(true).conditions, ""), "缺匯率") {
		t.Fatal("reference reported as valuation", v)
	}
	var response, display bool
	for _, event := range readPriceEvents(t, e) {
		d := event.Details
		if event.Event == "response" && d["requestId"] == chosen {
			response = d["busyRetry"] == true && d["comparisonOnly"] == true
		}
		if event.Event == "display" {
			display = d["comparisonOnlyRequestId"] == chosen && d["strategy"] == buyerStrategy && d["selectedRequestId"] == nil && d["notice"] == true
		}
	}
	if !response || !display {
		t.Fatal("lost reference identity or retry event")
	}
}

func TestAutomaticPricingCaptionsAndLocalBusy(t *testing.T) {
	for _, tc := range []struct{ key, label string }{{"ev", "面板參考"}, {"ilvl", "物等參考"}, {"x27", "單詞參考"}} {
		step := appraisalStep{Change: tc.label, Role: "reference", Detail: "測試≥10", Filters: []Filter{{tc.key, 10}}}
		r := projectRound(step, appraisalRoundRequest{ID: "r", Round: 2}, Response{Strategy: buyerStrategy, Total: 6, Offers: sampleOffers("chaos", 1, 2, 3, 4, 5, 6)}, nil)
		card := (appraisalView{Rounds: []appraisalRound{r}}).card(Item{}, "", "")
		if !card.Notice || !strings.HasPrefix(card.Price, tc.label) || !strings.Contains(card.Price, " C") || card.appraisal.ComparisonOnlyID != "r" {
			t.Fatal(card)
		}
		if strings.Contains(strings.Join(r.layout(true).conditions, " "), tc.label) {
			t.Fatal("duplicated reference heading")
		}
	}
	if msg := appraisalError("TRADE_BUSY", 0); !strings.Contains(msg, "忙碌") {
		t.Fatal(msg)
	}
}

func TestAutomaticPricingReducedGroupOnlyHasNativeAsks(t *testing.T) {
	v := appraisalView{FullFilterCount: 3}
	step := appraisalStep{Change: "不限冰抗", Detail: "生命≥100  閃避≥2100", Filters: []Filter{{"life", 100}, {"ev", 2100}}}
	reply := Response{Strategy: buyerStrategy, Total: 1094, Offers: sampleOffers("divine", 3, 4, 4, 4, 6)}
	row := v.projectRound(step, appraisalRoundRequest{ID: "q", Round: 3}, reply, nil)
	if !row.ComparisonOnly || row.LowD != 0 || row.HighD != 0 || row.MedianD != 0 || !strings.Contains(row.Price, " D") ||
		strings.Contains(strings.Join(row.layout(true).conditions, " "), "缺匯率") {
		t.Fatal(row)
	}
	v.Rounds = []appraisalRound{row}
	c := v.card(Item{}, "", "")
	if !c.Notice || c.appraisal.ComparisonOnlyID != "q" || c.appraisal.SelectedRequestID != "" || !strings.Contains(c.Price, "寬鬆參考") {
		t.Fatal(c)
	}
}
