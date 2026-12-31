package main

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func impactExample() Response {
	now := time.Now().Unix()
	return Response{
		Strategy: buyerStrategy, At: now, WeightsID: strings.Repeat("a", 64),
		Ranking: []affixRank{{"x1", "level", 94, 94, 1}, {"x2", "flat", 90, 97, 2}, {"x3", "attack_speed", 85, 97, 1}},
		Plan: []appraisalStep{
			{Detail: "技能等級≥1  攻擊均傷≥19  攻速≥16%", Change: "原值", Filters: []Filter{{"x1", 1}, {"x2", 19}, {"x3", 16}}},
			{Detail: "技能等級≥1  攻擊均傷≥18  攻速≥15%", Change: "保留關鍵階級", Filters: []Filter{{"x1", 1}, {"x2", 18}, {"x3", 15}}},
			{Detail: "技能等級≥1  攻擊均傷≥18", Change: "不限攻速", Filters: []Filter{{"x1", 1}, {"x2", 18}}},
		},
		Impact: &impactReceipt{
			Status: "OK", Page: "quivers", Updated: now - 3600, Listings: 7000,
			Stats: []impactStat{
				{Key: "x1", Tier: 1, Label: "技能等級", X: 12, Verdict: "up", Listings: 150, Bonus: 20, Floor: 1},
				{Key: "x2", Tier: 2, Label: "攻擊均傷", X: 1.1, Verdict: "flat", Listings: 150},
				{Key: "x3", Tier: 1, Label: "攻速", X: 3.76, TierX: 4, Verdict: "up", Listings: 200, Bonus: 15, Floor: 14},
			},
			Combos: []impactGroup{{Keys: []string{"x1", "x3"}, X: 1.84, Listings: 45, Bonus: 21}},
		},
	}
}

func TestImpactReceiptGuardrails(t *testing.T) {
	good := impactExample()
	if !good.validRanking() || !good.validImpact() {
		t.Fatal("valid impact rejected")
	}
	for name, change := range map[string]func(*Response){
		"unverified":   func(r *Response) { r.Impact.Stats[0].Verdict = "open" },
		"thin":         func(r *Response) { r.Impact.Stats[0].Listings = 99 },
		"mismatch":     func(r *Response) { r.Impact.Stats[0].Tier = 2 },
		"source":       func(r *Response) { r.Impact.Stats[0].Key = "f1" },
		"bad label":    func(r *Response) { r.Impact.Stats[0].Label = "x\ninjected" },
		"bad page":     func(r *Response) { r.Impact.Page = "../x" },
		"stale":        func(r *Response) { r.Impact.Updated = r.At - 73*3600 },
		"future":       func(r *Response) { r.Impact.Updated = r.At + 61 },
		"unknown leg":  func(r *Response) { r.Impact.Combos[0].Keys[0] = "x4" },
		"double count": func(r *Response) { r.Impact.Combos[0].Keys[0] = "x3" },
		"weak group":   func(r *Response) { r.Impact.Combos[0].Listings = 19 },
		"excess":       func(r *Response) { r.Impact.Stats[0].Bonus = 21 },
		"floor":        func(r *Response) { r.Plan[1].Filters[2].Min = 13 },
		"unavailable":  func(r *Response) { r.Impact.Status = "TIMEOUT" },
	} {
		t.Run(name, func(t *testing.T) {
			r := impactExample()
			change(&r)
			if r.validImpact() {
				t.Fatal("invalid evidence accepted")
			}
		})
	}
	good.Impact = &impactReceipt{Status: "TIMEOUT", Page: "quivers"}
	if !good.validImpact() {
		t.Fatal("local fallback rejected")
	}
}

func TestImpactKeepsSimilarOffersAboveCheaperComparison(t *testing.T) {
	p := impactExample()
	v := appraisalView{Impact: p.Impact, FullFilterCount: 3}
	sets := [][]Offer{
		sampleOffers("divine", 5, 15, 19, 30),
		sampleOffers("divine", 2, 3, 5, 5, 10, 17, 19, 30),
		sampleOffers("chaos", 1, 1, 2, 3, 4, 5, 6, 10, 12, 14),
	}
	for i, s := range p.Plan {
		q := appraisalRoundRequest{ID: []string{"original", "similar", "broad"}[i], Round: i + 1}
		reply := Response{Strategy: buyerStrategy, Total: []int{6, 11, 168}[i], Offers: sets[i]}
		v.Rounds = append(v.Rounds, v.projectRound(s, q, reply, map[string]float64{"chaos": 0.012}))
	}
	c := v.card(Item{}, "", "")
	rows := c.appraisal.displayRows()
	if c.appraisal.SelectedRequestID != "similar" || rows[0].RequestID != "similar" ||
		!rows[2].ComparisonOnly || rows[2].Change != "寬鬆參考" || rows[2].LowD != 0 {
		t.Fatalf("wrong primary %v", rows)
	}
	if len(rows[0].impactLines) != 2 || rows[0].impactLines[0] != (impactLine{"T1 攻速", "200 筆", "全階影響 ×3.8"}) ||
		rows[0].impactLines[1] != (impactLine{"技能等級＋攻速", "45 筆", "組合影響 ×1.84"}) {
		t.Fatal(rows[0].impactLines)
	}
	if len(rows[1].impactLines) > 0 || len(v.Rounds[1].impactLines) > 0 || len(p.Impact.lines(rows[2], rows)) > 0 {
		t.Fatal("metadata leaked into another group")
	}
	before := c.Price
	v.Impact = nil
	if v.card(Item{}, "", "").Price != before {
		t.Fatal("a multiplier changed the displayed price")
	}
	v.Impact = p.Impact
	v.Rounds[0].Partial = true
	v.Rounds[1].Partial = true
	c = v.card(Item{}, "", "")
	if !c.Notice || c.appraisal.SelectedRequestID != "" || len(c.appraisal.displayRows()[0].impactLines) > 0 {
		t.Fatal("reference promoted")
	}
}

func TestImpactPartialComboIsNeverAdvertised(t *testing.T) {
	p := impactExample()
	row := appraisalRound{appraisalStep: p.Plan[2]}
	lines := p.Impact.lines(row, nil)
	if len(lines) != 1 || strings.Contains(lines[0].Effect, "組合") || strings.Contains(lines[0].Label, "攻速") {
		t.Fatal(lines)
	}
}

// Optional offline contract test. Feed only private Mac planning envelopes,
// without touching the running bridge, the clipboard, or the public market.
func TestImpactReplay(t *testing.T) {
	path := os.Getenv("POE2_IMPACT_ENVELOPES")
	if path == "" {
		t.Skip("no local impact replay")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows := bufio.NewScanner(f)
	count, matched, largest := 0, 0, 0
	for rows.Scan() {
		count++
		b := rows.Bytes()
		r, err := decodeAppraisalPlan(b)
		if err != nil || len(b) > 16384 || !json.Valid(b) {
			t.Fatalf("row %d: invalid receipt: %v", count, err)
		}
		if r.Impact != nil && r.Impact.Status == "OK" {
			matched++
		}
		largest = max(largest, len(b))
	}
	if rows.Err() != nil || count == 0 || matched == 0 {
		t.Fatalf("replay incomplete: %v", rows.Err())
	}
	t.Logf("verified %d planning replies, %d with evidence, largest %d bytes", count, matched, largest)
}
