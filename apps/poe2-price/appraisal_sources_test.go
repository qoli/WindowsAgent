package main

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

const sourceBow = `物品種類: 弓
稀有度: 稀有
你無法使用這項裝備，它的數值將被忽略
--------
測試樣本
毀滅者之弓
--------
物理傷害: 156 到 289 (augmented)
冰冷傷害: 79 到 123 (cold)
暴擊率: 5.00%
每秒攻擊次數: 1.36 (augmented)
--------
物品等級: 82
--------
可以有1個額外工藝詞綴 (rune)
弓的攻擊額外發射1支箭矢 (rune)
弓攻擊擁有+50%滿溢機率發射一個額外投射物 (rune)
--------
{ 固定詞綴 }
弓雨技能發射的投射物數量增加50%
--------
{ 已破裂 前綴 "樣本" (階層：1) }
增加89(87-100)%攻擊元素傷害
{ 前綴 "樣本" }
增加165(155-169)%物理傷害
{ 已褻瀆 後綴 "樣本" }
增加18(12-18)%攻擊速度
增加16(12-18)%盟友的攻擊速度
{ 已工藝 後綴 "樣本" }
+2全部攻擊技能等級
--------
已汙染
--------
破裂之物
--------
備註: ~price 12 chaos
+5最大生命 (rune)`

func TestCopyModifierSources(t *testing.T) {
	index := modifierIndex{
		"rune/可以有#個額外工藝詞綴": {}, "rune/弓的攻擊額外發射#支箭矢": {},
		"rune/弓攻擊擁有#%滿溢機率發射一個額外投射物": {},
		"fractured/增加#%攻擊元素傷害":      {}, "crafted/#全部攻擊技能等級": {},
		"desecrated/增加#%盟友的攻擊速度": {}, "desecrated/增加#%攻擊速度": {}, "增加#%物理傷害": {}, "增加#%攻擊速度": {}, "#最大生命": {},
		"rune/增加#%護甲值,閃避和能量護盾": {},
	}
	it, ok := parseWithIndex(sourceBow, index)
	if !ok || !it.Advanced || it.missingSource || !it.Corrupted || it.Metrics["dps"] != 439.96 || it.Metrics["pdps"] != 302.6 {
		t.Fatal("bad bow panel", it.Metrics)
	}
	want := []appraisalLine{{"rune", "可以有1個額外工藝詞綴"}, {"rune", "弓的攻擊額外發射1支箭矢"}, {"rune", "弓攻擊擁有+50%滿溢機率發射一個額外投射物"}, {"fractured", "增加89(87-100)%攻擊元素傷害"}, {"explicit", "增加165(155-169)%物理傷害"}, {"desecrated", "增加18(12-18)%攻擊速度"}, {"desecrated", "增加16(12-18)%盟友的攻擊速度"}, {"crafted", "+2全部攻擊技能等級"}}
	if !reflect.DeepEqual(it.affixes, want) {
		t.Fatal("wrong source", it.affixes)
	}
	raw, err := json.Marshal(planningInput(it, Request{}))
	if err != nil || strings.Contains(string(raw), "備註") || strings.Contains(string(raw), "樣本") || strings.Contains(string(raw), "chaos") {
		t.Fatal("unsafe special line")
	}
	plain, bad := index.project([]string{"增加18%護甲值、閃避和能量護盾 (rune)", "+2全部攻擊技能等級 (crafted)", "+20最大生命"}, false)
	if bad || len(plain) != 3 || plain[0].Kind != "rune" || plain[1].Kind != "crafted" || plain[2].Kind != "plain" {
		t.Fatal(plain)
	}
	for _, line := range []string{"+20最大生命 (rune)", "增加89%攻擊元素傷害 (crafted)", "賣家: 120 (rune)", "https://example.org/1 (rune)"} {
		if rows, bad := index.project([]string{line}, true); !bad || len(rows) != 0 {
			t.Fatal("accepted unresolved source", line)
		}
	}
}

func TestTaggedAffixesAndSkillOptions(t *testing.T) {
	index := modifierIndex{"enchant/擊中時有#%機率造成癱瘓": {}, "desecrated/#%閃電抗性": {}}
	for _, section := range []string{"汙染附魔", "污染附魔"} {
		got, missing := index.project([]string{"{ " + section + " — 攻擊 }", "擊中時有12(10-15)%機率造成癱瘓", "--------", "{ 已褻瀆 後綴 }", "+19(16-20)%閃電抗性"}, true)
		if missing || len(got) != 2 || got[0].Kind != "enchant" || got[1].Kind != "desecrated" {
			t.Fatal(got, missing)
		}
	}
	if rows, missing := index.project([]string{"{ 汙染附魔 }", "擊中時有12%機率造成癱瘓 (crafted)"}, true); !missing || len(rows) != 0 {
		t.Fatal("conflicting provenance accepted", rows)
	}
	if rows, _ := index.project([]string{"{ 附魔詞綴 }", "擊中時有12%機率造成癱瘓"}, true); len(rows) != 0 {
		t.Fatal("inferred corruption from unsupported marker")
	}
	skill := appraisalStep{Detail: "荊棘叢技能等級≥2", Change: "原值", Filters: []Filter{{"x448592698|238", 2}}}
	if !skill.valid(true) || sourceKey(skill.Filters[0].Key) {
		t.Fatal("lost pinned skill")
	}
	for _, k := range []string{"d448592698|238", "x448592698|0", "x448592698|001", "x448592698|1000", "x123|238", "x448592698|238|2"} {
		skill.Filters[0].Key = k
		if skill.valid(true) {
			t.Fatal("invalid stat option", k)
		}
	}
}

func sourceGroups() []appraisalStep {
	first := appraisalStep{Detail: "物DPS≥302.6  總DPS≥439.96  暴擊≥5%  攻速≥1.36  工藝攻擊技能≥2  符文額外箭≥1  符文滿溢≥50%  破裂攻擊元素傷≥89%  褻瀆攻速≥18%  褻瀆盟友攻速≥16%  符文工藝位≥1", Change: "原值",
		Filters: []Filter{{"pdps", 302.6}, {"dps", 439.96}, {"crit", 5}, {"aps", 1.36}, {"c3035140377", 2}, {"r3885405204", 1}, {"r2463230181", 50}, {"f387439868", 89}, {"d210067635", 18}, {"d666077204", 16}, {"r1963398329", 1}}}
	second := first
	second.Filters = append([]Filter(nil), first.Filters...)
	second.Change = "微調"
	second.Filters[0].Min, second.Filters[1].Min, second.Filters[7].Min = 272.34, 395.964, 85
	second.Filters[8].Min, second.Filters[9].Min = 17, 15
	second.Detail = strings.NewReplacer("302.6", "272.34", "439.96", "395.964", "89%", "85%", "18%", "17%", "16%", "15%").Replace(first.Detail)
	third := second
	third.Filters = second.Filters[:7]
	third.Detail = strings.Split(second.Detail, "  破裂")[0]
	third.Change = "放寬 4 項，僅供比較"
	return []appraisalStep{first, second, third}
}

func sourceView(now time.Time) appraisalView {
	var view appraisalView
	for i, step := range sourceGroups() {
		r := Response{Strategy: buyerStrategy, SampledAt: now.Add(time.Duration(i-2) * time.Second * 4).Unix()}
		if i == 2 {
			r.Offers = sampleOffers("divine", 4, 110, 170)
			r.Total = 3
			r.Window = 3
		}
		view.Rounds = append(view.Rounds, projectRound(step, appraisalRoundRequest{ID: string(rune('a' + i)), Round: i + 1}, r, nil))
	}
	return view
}

func TestSourceGroupRequiresSameConditions(t *testing.T) {
	for _, step := range sourceGroups() {
		if !step.valid(true) || step.valid(false) {
			t.Fatal("source plan accepted in wrong protocol")
		}
	}
	for _, key := range []string{"x4678", "f11111111111", "r", "crafted.stat_1", "r-2", "q2"} {
		step := sourceGroups()[0]
		step.Filters[4].Key = key
		if step.valid(true) {
			t.Fatal("bad source key or too many ordinary fields", key)
		}
	}
	v := sourceView(time.Now())
	c := v.card(Item{}, "", "")
	if !c.Notice || c.appraisal.SelectedRequestID != "" || c.appraisal.ComparisonOnlyID != "c" || !strings.Contains(c.Price, "4 D、110 D、170 D") {
		t.Fatal(c)
	}
	rows := c.appraisal.displayRows()
	if rows[0].Attempt != 3 || c.appraisal.Rounds[0].Attempt != 1 || !strings.Contains(rows[0].Detail, "符文滿溢") || strings.Contains(rows[1].Detail, "工藝攻擊技能") || !strings.Contains(rows[1].Detail, "破裂攻擊元素傷≥89%") {
		t.Fatal(rows)
	}
	if !strings.Contains(strings.Join(rows[0].layout(true).captions, " "), "價差大") {
		t.Fatal("missing sparse outlier warning")
	}
}

func TestNativeCurrencyVersions(t *testing.T) {
	rates := map[string]float64{"chaos": .05094, "exalted": .002833}
	row := func(asks []Offer, fx map[string]float64) appraisalRound {
		return projectRound(appraisalStep{}, appraisalRoundRequest{ID: "test"}, Response{Strategy: buyerStrategy, Total: len(asks), Offers: asks}, fx)
	}
	asks := append(sampleOffers("chaos", 10, 15), sampleOffers("divine", 3, 5, 5, 7, 9, 13, 15)...)
	asks[0].Better, asks[1].Better = true, true
	frozen := append([]Offer(nil), asks...)
	got := row(asks, rates)
	if got.Price != "10 C、15 C  (2 筆)\n≈ 5–11 D  (7 筆)" || len(got.Versions) != 2 || got.Versions[1].Capped || got.CeilingD != 0 || got.MedianD != 5 || !reflect.DeepEqual(asks, frozen) {
		t.Fatal("one currency priced the others", got)
	}
	if missing := row(asks, nil); missing.Price != got.Price || missing.LowD > 0 {
		t.Fatal("missing exchange hid raw amounts", missing)
	}
	if l := got.layout(true); len(l.prices) != 2 || !strings.Contains(l.captions[0], "2 筆") || !strings.Contains(l.captions[1], "7 筆") {
		t.Fatal(l)
	}
	asks = sampleOffers("chaos", 10, 15, 40, 80, 100, 110, 140, 200, 400)
	asks[0].Better, asks[1].Better, asks[2].Better = true, true, true
	g := row(asks, rates)
	if g.Price != "≤ 40 C" || !g.Versions[0].Capped || math.Abs(g.CeilingD-40*rates["chaos"]) > 1e-8 || !strings.Contains(strings.Join(g.layout(true).conditions, " "), "原中位 100 C · 需複核") {
		t.Fatal("lost source of ceiling", g)
	}
	if x := row(asks, nil); x.LowD > 0 || !x.Versions[0].needsReview() || !strings.Contains(strings.Join(x.layout(true).conditions, " "), "已封頂") {
		t.Fatal("missing conversion hid native cap", x)
	}
	// A minority group cannot impose its cap on the other native band.
	asks = append(sampleOffers("chaos", 2, 2, 7, 12, 15, 17), sampleOffers("divine", 1, 1, 1, 1)...)
	for i := range asks {
		asks[i].Better = true
	}
	g = row(asks, rates)
	if g.CeilingD != 0 || g.HighD != 1 || math.Abs(g.MedianD-7*rates["chaos"]) > 1e-8 || len(g.Uncapped) != 3 || math.Abs(g.Uncapped[1]-16*rates["chaos"]) > 1e-8 || g.Versions[1].Capped || g.Versions[0].Ceiling != 7 {
		t.Fatal("same-currency group not applied independently", g)
	}
	if !g.needsReview() || !strings.Contains(strings.Join(g.layout(true).conditions, " "), "合併估值減半") {
		t.Fatal("missing large mixed-currency adjustment warning", g)
	}
	asks = append(sampleOffers("exalted", 4, 4, 7), sampleOffers("chaos", 1, 1, 1, 1, 1, 1)...)
	for i := range asks {
		asks[i].Better = true
	}
	if g := row(asks, rates); g.MedianD != rates["chaos"] || len(g.Uncapped) > 0 || g.Versions[0].Capped || g.CeilingD != 0 {
		t.Fatal("three better asks without five comparable same-currency offers", g)
	}
	if g := row(sampleOffers("chaos", 20, 21, 22, 23, 24), rates); g.Price != "≈ 21–23 C" {
		t.Fatal("high C should stay C", g)
	}
	if g := row(sampleOffers("chaos", 1), rates); g.Price != "1 C" {
		t.Fatal(g)
	}
	asks = append(sampleOffers("chaos", 1, 2, 3, 4, 5), sampleOffers("exalted", 10, 12, 14, 16, 18)...)
	if g := row(asks, rates); g.Price != "≈ 2–4 C  (5 筆)\n≈ 12–16 E  (5 筆)" {
		t.Fatal("pooled currency bands", g)
	}
	asks[1].Extra, asks[3].Repeat, asks[4].OtherDomain = true, true, true
	if g := row(asks, rates); g.Versions[0].Count != 2 || g.Versions[0].Price != "1 C、3 C" || g.Comparable != 7 {
		t.Fatal(g)
	}
}
