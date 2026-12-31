package main

import (
	"math"
	"strings"
	"testing"
)

func TestOptionalLevelDoesNotPoisonIndependentStats(t *testing.T) {
	index := modifierIndex{"#最大生命": {}}
	e := Engine{Config: Settings{POE2Way: true}, Bases: Catalog{{"防衛者之弓", "Guardian Bow", "weapon"}}, templates: index}
	for _, tc := range []struct {
		fields string
		want   float64
	}{
		{"物品等級: 1", 1}, {"物品等級：１００", 100}, {"Item Level: 82", 82},
		{"需求: 等級 91\n區域等級: 72", 0}, {"物品等級: 82\n物品等級: 1", 0},
		{"物品等級: 1\n物品等級: 82", 0}, {"物品等級: 82\n物品等級: 82", 0},
		{"物品等級: 82\nItem Level: 89", 0}, {"物品等級:\n物品等級: 81", 0},
		{"物品等級: 77\n物品等級: 88\n物品等級: 77", 0},
		{"物品等級: 0", 0}, {"物品等級: 101", 0}, {"物品等級: 099", 0}, {"物品等級: 86.0", 0},
		{"物品等級: +80", 0}, {"物品等級: -1", 0}, {"物品等級: 81-88", 0},
		{"物品等級: 82\n備註: 其他\n物品等級: 1", 82},
	} {
		t.Run(tc.fields, func(t *testing.T) {
			lines := append([]string{"+112最大生命"}, strings.Split(tc.fields, "\n")...)
			check := func(path string, it Item, ok bool) {
				t.Helper()
				if !ok || it.Metrics["ilvl"] != tc.want || it.Metrics["life"] != 112 {
					t.Fatalf("%s wanted %v and independent life, got %v", path, tc.want, it.Metrics)
				}
				r := planningInput(it, Request{Base: "Guardian Bow", Rarity: "magic"})
				_, included := r.Metrics["ilvl"]
				if len(r.Lines) != 1 || r.Lines[0].Text != "+112最大生命" || r.Metrics["ilvl"] != tc.want || included != (tc.want > 0) {
					t.Fatalf("%s wrong affix request %+v", path, r)
				}
				if x, valid := e.wayInput(it); valid != (tc.want > 0) || valid && x.Level != int(tc.want) {
					t.Fatalf("%s unsafe level fallback %+v", path, x)
				}
			}
			it, ok := parseWithIndex("物品種類: 弓\n稀有度: 魔法\n防衛者之弓\n--------\n"+strings.Join(lines, "\n"), index)
			check("copy", it, ok)
			p := magicPanel()
			p.Lines = append(p.Lines[:2], lines...)
			m, err := projectPanel(p)
			if err != nil {
				t.Fatal(err)
			}
			it, ok = e.memoryObservation(m)
			check("controller", it, ok)
			if !strings.Contains(tc.fields, "Item Level") {
				tip := Tooltip{Action: "stash", Rarity: "magic", Name: p.Base, Base: p.Base, Stats: lines, Corrupted: new(bool)}
				it, ok = tip.observation(e.Bases, index)
				check("ocr", it, ok)
			}
		})
	}
}

func TestPlanningInputRejectsInvalidOptionalLevel(t *testing.T) {
	for _, n := range []float64{0.8, 1.5, 101, math.Inf(1), math.NaN()} {
		q := planningInput(Item{Metrics: map[string]float64{"ilvl": n, "crit": 5.1}}, Request{})
		if _, ok := q.Metrics["ilvl"]; ok || q.Metrics["crit"] != 5.1 {
			t.Fatal(q)
		}
	}
}

func TestSecondaryReceiptCannotAuthorizeAnEstimate(t *testing.T) {
	step := appraisalStep{Detail: "命中值≥210", Change: "次要詞參考", Role: "reference", Basis: "secondary", Filters: []Filter{{"x99", 210}}}
	receipt := func() Response {
		return Response{WeightsID: strings.Repeat("a", 64), Strategy: buyerStrategy, Ranking: []affixRank{{Key: "x99", Kind: "incidental"}}, Plan: []appraisalStep{step}}
	}
	good := receipt()
	if !good.validRanking() || !step.valid(true) {
		t.Fatal("rejected pool-checked secondary effect")
	}
	for _, alter := range []func(*Response){
		func(r *Response) { r.Ranking = nil },
		func(r *Response) { r.Ranking[0].Kind = "unknown" },
		func(r *Response) { r.Ranking[0].Base = 50 },
		func(r *Response) { r.Ranking[0].Tier = 1 },
		func(r *Response) { r.Ranking[0].Key = "x100" },
		func(r *Response) { r.Plan[0].Role = "" },
		func(r *Response) { r.Plan[0].Basis = "" },
		func(r *Response) { r.Plan[0].Basis = "not-a-basis" },
		func(r *Response) { r.Plan = append(r.Plan, step) },
		func(r *Response) { r.Plan[0].Filters = []Filter{{"x99", 210}, {"x99", 180}} },
		func(r *Response) { r.Plan[0].Filters = []Filter{{"r99", 210}}; r.Ranking[0].Key = "r99" },
		func(r *Response) { r.Plan[0].Filters = []Filter{{"res", 210}}; r.Ranking[0].Key = "res" },
	} {
		r := receipt()
		alter(&r)
		if r.validRanking() && r.Plan[0].valid(true) {
			t.Fatalf("invalid accepted %+v", r)
		}
	}
	for _, source := range []string{"clipboard", "ocr", memorySource} {
		q := appraisalRequest{Source: source, Rarity: "magic", Lines: []appraisalLine{{"plain", "+210命中值"}}}
		if q.allowsBasis(step) != (source != "clipboard") {
			t.Fatal("bad source", source)
		}
		s := step
		s.Basis = "overlap"
		if q.allowsBasis(s) {
			t.Fatal("one line claimed a second")
		}
		q.Lines = append(q.Lines, appraisalLine{"plain", "+215命中值"})
		if q.allowsBasis(s) != (source == memorySource) {
			t.Fatal("overlap proof", source)
		}
		q.Rarity = "unique"
		if q.allowsBasis(step) {
			t.Fatal("unique secondary")
		}
	}
	for b, label := range map[string]string{"secondary": "次要詞參考", "overlap": "同型詞參考", "pool": "單詞參考", "panel": "面板參考"} {
		s := step
		s.Basis = b
		if b == "panel" {
			s.Filters = []Filter{{"es", 210}}
		}
		row := projectRound(s, appraisalRoundRequest{ID: "r", Round: 1}, Response{Strategy: buyerStrategy, Total: 10, Offers: sampleOffers("divine", 1, 2, 3, 4, 5, 6, 7, 8, 9, 10)}, map[string]float64{"divine": 1})
		c := (appraisalView{Rounds: []appraisalRound{row}}).card(Item{}, "", "")
		if !row.ComparisonOnly || row.MedianD != 0 || !c.Notice || !strings.Contains(c.Price, label) || !strings.Contains(c.Note, "不納入估值") || c.appraisal.ComparisonOnlyID != "r" || c.appraisal.SelectedRequestID != "" {
			t.Fatal("unsafe comparison", b, c, row)
		}
	}
}

func TestMixedOriginsAreAlwaysComparisonOnly(t *testing.T) {
	step := appraisalStep{Change: "原值", Detail: "生命≥120  火焰抗性≥25%", Filters: []Filter{{"x7", 120}, {"x8", 25}}, Effects: map[string]string{"x7": "cdfr", "x8": "df"}}
	q := appraisalRequest{Source: memorySource, Rarity: "rare", Lines: []appraisalLine{{"plain", "+120最大生命"}, {"plain", "+25%火焰抗性"}}}
	if !step.valid(true) || !q.allowsBasis(step) || !step.allowsSpecial("cfr") {
		t.Fatal("untyped effect rejected")
	}
	for _, d := range []map[string]string{{"x7": "cc"}, {"x7": "xf"}, {"x7": "er"}, {"x7": "rc"}, {"x7": "dfr "}, {"x7": "total"}, {"x9": "cf"}, {"res": "total"}} {
		m := step
		m.Effects = d
		if m.valid(true) && q.allowsBasis(m) {
			t.Fatalf("unsafe domains %v", d)
		}
	}
	if step.allowsSpecial("cdfer") || step.allowsSpecial("e") || step.allowsSpecial("x") {
		t.Fatal("unexpected listing domain")
	}
	for _, clone := range []appraisalRequest{{Source: "clipboard", Advanced: true, Rarity: "rare", Lines: q.Lines}, {Source: memorySource, Rarity: "unique", Lines: q.Lines}, {Source: "ocr", Rarity: "rare", Lines: []appraisalLine{{"crafted", "+120最大生命"}}}} {
		if clone.allowsBasis(step) {
			t.Fatal("unverified item")
		}
	}
	view := appraisalView{FullFilterCount: 2}
	offers := sampleOffers("divine", 2, 2, 3, 4, 5, 6, 7)
	for i := 0; i < 3; i++ {
		offers[i].Better = true
	}
	round := func(n int, domains string) appraisalRound {
		return view.projectRound(step, appraisalRoundRequest{ID: strings.Repeat(string(rune('a'+n)), 32), Round: n}, Response{Special: domains, Strategy: buyerStrategy, Total: 7, Offers: offers}, map[string]float64{"divine": 1})
	}
	first, second := round(1, ""), round(2, "cfr")
	if first.ComparisonOnly || first.MedianD == 0 || !second.ComparisonOnly || second.MedianD != 0 {
		t.Fatal(first, second)
	}
	view.Rounds = []appraisalRound{first}
	i := Item{trace: priceTrace{source: memorySource}}
	ordinary := view.card(i, "", "")
	if ordinary.Notice || ordinary.appraisal.SelectedRequestID != first.RequestID || !strings.Contains(ordinary.Source, "同效果") {
		t.Fatal(ordinary)
	}
	for _, rows := range [][]appraisalRound{{first, second}, {second, first}, {second}} {
		view.Rounds = rows
		card := view.card(i, "", "")
		if !card.Notice || card.appraisal.SelectedRequestID != "" || card.appraisal.ComparisonOnlyID == "" || !strings.Contains(card.Price, "同效果參考") || !strings.Contains(card.Note, "工藝、破裂、符文") || !strings.Contains(card.Note, "不納入估值") {
			t.Fatal(card)
		}
		if label := card.appraisal.comparisonLabel(card.appraisal.displayRows()[0]); label != "同效果參考" || !strings.HasPrefix(card.Price, label) {
			t.Fatal("expanded reference disagrees with compact card", label, card.Price)
		}
		for _, r := range card.appraisal.Rounds {
			if !r.ComparisonOnly || r.MedianD != 0 || len(r.Versions) == 0 || r.Versions[0].Capped || r.Versions[0].Ceiling != 0 || r.Price != second.Price {
				t.Fatal("leaked band", r)
			}
		}
	}
	if ordinary.appraisal.Rounds[0].MedianD == 0 || !ordinary.appraisal.Rounds[0].Versions[0].Capped {
		t.Fatal("mutated an earlier snapshot")
	}
	maybe := step
	maybe.PossibleRune = true
	if !maybe.valid(true) || validContinuation([]appraisalStep{step, step}, 0, Response{NextStep: &maybe}) {
		t.Fatal("possible rune without a matching plan")
	}
	m := view.projectRound(maybe, appraisalRoundRequest{ID: "ambiguous", Round: 1}, Response{Strategy: buyerStrategy, Total: len(offers), Offers: offers}, map[string]float64{"divine": 1})
	view.Rounds = []appraisalRound{m}
	card := view.card(i, "", "")
	if !m.ComparisonOnly || m.MedianD != 0 || !card.Notice || !strings.Contains(card.Note, "可能來自符文") || strings.Contains(card.Note, "掛單含") || card.appraisal.SelectedRequestID != "" {
		t.Fatal("a collision neither confirms origin nor supports valuation", m, card)
	}
	if label := card.appraisal.comparisonLabel(m); label != "同效果參考" || !strings.HasPrefix(card.Price, label) {
		t.Fatal("possible rune displayed as a relaxed comparison", label)
	}
	partial := *card.appraisal
	partial.FullFilterCount++
	if label := partial.comparisonLabel(m); label != "寬鬆參考" {
		t.Fatal("a removed condition still needs a relaxed label", label)
	}
	maybe.Effects = map[string]string{"x7": "cf"}
	if maybe.valid(true) {
		t.Fatal("claimed rune without authorized source")
	}
	next := step
	next.Effects = map[string]string{"x7": "cdfr"}
	if validContinuation([]appraisalStep{step, step}, 0, Response{NextStep: &next}) {
		t.Fatal("changed provenance on continuation")
	}
}

func TestVisiblePriceCacheScope(t *testing.T) {
	for _, source := range []string{"ocr", memorySource} {
		old := itemDigest(source+"/base-checked-v1", "evidence")
		for _, rarity := range []string{"magic", "rare"} {
			if old == visibleDigest(source, rarity, []byte("evidence")) {
				t.Fatal("revived single-domain quote")
			}
		}
	}
}

func TestVisibleTitleDoesNotRepeatAMagicBase(t *testing.T) {
	for _, name := range []string{"守護者的紫晶戒指", "紫晶戒指 智者之", "靈巧的紫晶戒指 智者之"} {
		m := Item{Name: name, Base: "紫晶戒指", Rarity: "magic"}
		if m.title() != name {
			t.Fatal(m.title())
		}
	}
	for _, rarity := range []string{"unique", "rare", "magic"} {
		m := Item{Name: "測試", Base: "紫晶戒指", Rarity: rarity}
		if m.title() != "測試  ·  紫晶戒指" {
			t.Fatal(m.title())
		}
	}
}
