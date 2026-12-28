package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

const coinText = "物品種類: 試煉代幣\r\n稀有度: 通貨\r\n巨靈之幣\r\n--------\r\n區域等級: 28\r\n試煉數量: 1\r\n--------\r\n物品等級: 28\r\n"
const ultimatumText = "物品種類: 最後通牒雕刻\n稀有度: 通貨\n最後通牒雕刻\n--------\n區域等級: 54\n試煉數量: 4\n--------\n物品等級: 54\n"
const highTrialText = "物品種類: 最後通牒雕刻\n稀有度: 通貨\n最後通牒雕刻\n--------\n區域等級: 80\n試煉數量: 10\n致命\n--------\n物品等級: 82\n"

func trialEngine(t *testing.T) *Engine {
	t.Helper()
	e := fixtureEngine(t.TempDir(), "Sample", map[string]float64{"exalted": .0025, "regal": .0022})
	e.Bases = Catalog{{"巨靈之幣", "Djinn Barya", "map"}, {"最後通牒雕刻", "Inscribed Ultimatum", "map"}}
	return e
}

func TestTrialPrice(t *testing.T) {
	for _, tc := range []struct {
		raw, base string
		spec      trialSpec
		prices    []Offer
		want      string
	}{
		{coinText, "Djinn Barya", trialSpec{28, 1, ""}, append(sampleOffers("regal", 1), sampleOffers("exalted", 1, 1, 1, 1)...), "1 R  (1 筆)\n1 E  (4 筆)"},
		{ultimatumText, "Inscribed Ultimatum", trialSpec{54, 4, ""}, sampleOffers("exalted", 1, 1, 1, 2, 2), "≈ 1–2 E"},
		{highTrialText, "Inscribed Ultimatum", trialSpec{80, 10, "Deadly"}, sampleOffers("exalted", 3, 3, 3), "3 崇高石 ×3"},
		{"Item Class: Trial Coins\nRarity: Currency\nDjinn Barya\n--------\nArea Level: 80\nNumber of Trials: 4\n--------\nItem Level: 81", "Djinn Barya", trialSpec{80, 4, ""}, sampleOffers("exalted", 2, 3, 3, 3, 4), "≈ 3 E"},
	} {
		t.Run(tc.base+tc.want, func(t *testing.T) {
			e := trialEngine(t)
			e.Config.SmartPricing = false
			it, ok := parseItem(tc.raw)
			if !ok || it.trial == nil || *it.trial != tc.spec || it.Stack != 1 || it.Metrics["areaLevel"] != float64(tc.spec.AreaLevel) || it.Metrics["trials"] != float64(tc.spec.Count) {
				t.Fatal("bad trial", it)
			}
			it.trace = e.beginTrace("clipboard")
			card, _ := runSmart(t, e, it, 3*time.Second, func(q map[string]any) map[string]any {
				spec, ok := q["trial"].(map[string]any)
				if !ok || q["base"] != tc.base || q["rarity"] != "currency" || q["filters"] != nil || q["mode"] != nil || spec["areaLevel"] != float64(tc.spec.AreaLevel) || spec["count"] != float64(tc.spec.Count) || tc.spec.Hint != "" && spec["hint"] != tc.spec.Hint {
					t.Errorf("wrong official query %v", q)
				}
				return map[string]any{"total": 348, "partial": false, "offers": tc.prices, "examined": tc.spec.limit(), "sampledAt": time.Now().Unix()}
			})
			if card.Notice || card.Source != "試煉比價" || card.Price != tc.want || card.Detail != tc.spec.detail() || card.appraisal == nil || card.appraisal.SelectedRequestID == "" || len(card.appraisal.Rounds) != 1 {
				t.Fatal(card)
			}
			if len(tc.prices) == 5 && len(card.appraisal.Rounds[0].Versions) == 1 && !strings.Contains(card.Reference, "原幣掛價") {
				t.Fatal("raw prices missing", card)
			}
		})
	}
}

func TestTrialRequiresEvidence(t *testing.T) {
	e := trialEngine(t)
	for _, raw := range []string{
		strings.Replace(coinText, "區域等級", "物品等級", 1),
		strings.Replace(coinText, "試煉數量: 1", "試煉數量: 1.5", 1),
		strings.Replace(coinText, "試煉數量: 1", "試煉數量: 1\n試煉數量: 2", 1),
		strings.Replace(coinText, "試煉數量: 1", "備註: x\n試煉數量: 1", 1),
		strings.Replace(coinText, "試煉代幣", "通貨", 1),
		strings.Replace(highTrialText, "致命", "未知類型", 1),
		strings.Replace(coinText, "28", "0", 1),
		strings.Replace(coinText, "28", "101", 1),
		strings.Replace(coinText, "試煉數量: 1", "試煉數量: 1\n勝利", 1),
		coinText + "已汙染", coinText + "未鑑定", coinText + "堆疊數量: 2/2",
	} {
		it, ok := parseItem(raw)
		if !ok || e.plan(it) != nil {
			t.Fatalf("unsafe trial accepted: %v", it)
		}
		got := e.refresh(context.Background(), it, func(Card) { t.Error("unexpected search") })
		if !got.Notice || got.Price != "試煉資料不完整" {
			t.Fatal(got)
		}
	}
	quest, ok := parseItem(strings.Replace(coinText, "通貨", "任務", 1))
	if !ok || e.plan(quest) != nil || e.refresh(context.Background(), quest, nil).Price != "任務物品" {
		t.Fatal(quest)
	}
	it, _ := parseItem(coinText)
	e.Config.OfficialMarket = false
	if card := e.refresh(context.Background(), it, nil); !card.Notice || card.Price != "未連接官方市集" {
		t.Fatal(card)
	}
	normal, _ := parseItem("物品種類: 可堆疊通貨\n稀有度: 通貨\n神聖石\n--------\n堆疊數量: 3/10")
	if isTrial(normal) || normal.trial != nil || normal.Stack != 3 {
		t.Fatal(normal)
	}
}

func TestTrialNoWideningOrUnverifiedPrice(t *testing.T) {
	for _, tc := range []string{"none", "different", "incomplete", "limit", "missingEvidence", "extra"} {
		t.Run(tc, func(t *testing.T) {
			e := trialEngine(t)
			it, _ := parseItem(coinText)
			c, _ := runSmart(t, e, it, 2*time.Second, func(_ map[string]any) map[string]any {
				reply := map[string]any{"total": 5, "examined": 5, "partial": false, "offers": []Offer{}, "sampledAt": time.Now().Unix()}
				switch tc {
				case "none":
					reply["total"], reply["examined"] = 0, 0
				case "incomplete":
					reply["partial"], reply["offers"] = true, sampleOffers("exalted", 1, 2)
				case "limit":
					return map[string]any{"error": "LIMIT", "wait": 9}
				case "missingEvidence":
					delete(reply, "sampledAt")
				case "extra":
					reply["offers"] = []Offer{{Amount: 1, Currency: "divine", Extra: true}}
				}
				return reply
			})
			if !c.Notice || c.appraisal != nil && c.appraisal.SelectedRequestID != "" {
				t.Fatal(c)
			}
			if tc == "none" && (c.appraisal == nil || c.appraisal.Reason != "NO_OFFERS") {
				t.Fatal(c)
			}
			if tc == "incomplete" && (!strings.Contains(c.Reference, "1 崇高石") || !strings.Contains(c.Note, "不納入估值")) {
				t.Fatal("incomplete evidence must stay reference-only", c)
			}
		})
	}
}

func TestTrialOCR(t *testing.T) {
	e := trialEngine(t)
	src := Tooltip{Rarity: "currency", Name: "最後通牒雕刻", Base: "最後通牒雕刻", Action: "stash", Stack: 1, Stats: []string{"區域等級:80", "試煉數量:10", "致命"}}
	it, ok := src.item(e.Bases)
	if !ok || it.trial == nil || it.trial.Hint != "Deadly" || len(e.plan(it)) != 1 {
		t.Fatal(it)
	}
	for _, bad := range [][]string{nil, {"物品等級:80", "試煉數量:10"}, {"區域等級:80", "試煉數量:10", "備註:x"}, {"區域等級:80", "試煉數量:0"}, {"區域等級:80", "試煉數量:10", "未知"}} {
		fake := src
		fake.Stats = bad
		if _, ok := fake.item(e.Bases); ok {
			t.Fatal("unsafe tooltip", bad)
		}
	}
	other := src
	other.Stats = src.Stats[:2]
	if src.digest() == other.digest() {
		t.Fatal("hint must change OCR cache key")
	}
}
