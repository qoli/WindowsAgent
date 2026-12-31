package main

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/apps/poe2-price/internal/itemtip"
)

func magicPanel() itemtip.Panel {
	return itemtip.Panel{Surface: "stash", Identity: itemtip.Identity{Rarity: "magic", Base: "防衛者之弓", Stack: 1}, Lines: []string{
		"放電的吞噬之防衛者之弓", "[Bow|弓]",
		"[Physical|物理]傷害: <valuedefault>{53 到 88}", "閃電傷害: <lightning>{5 到 147}",
		"[Critical|暴擊]率: <valuedefault>{5.00%}", "每秒攻擊次數: <valuedefault>{1.15}",
		"需求: <valuedefault>{等級 <valuedefault>{77}, <valuedefault>{163} 敏捷}",
		"[Projectile|投射物][Attack|攻擊]有28%機率會[Chain|連鎖]", "附加5至147[Lightning|閃電]傷害",
		"每個被擊殺的敵人，獲得30魔力", "物品備註", "從倉庫中取出",
	}}
}
func TestMemoryPanelProjectsToMarketItem(t *testing.T) {
	p := magicPanel()
	m, err := projectPanel(p)
	if err != nil {
		t.Fatal(err)
	}
	stats := []string{"物理傷害: 53 到 88", "閃電傷害: 5 到 147", "暴擊率: 5.00%", "每秒攻擊次數: 1.15", "投射物攻擊有28%機率會連鎖", "附加5至147閃電傷害", "每個被擊殺的敵人,獲得30魔力"}
	if m.Name != p.Lines[0] || m.Base != p.Base || !slices.Equal(m.Stats, stats) {
		t.Fatal(m)
	}
	// The normal dictionary has no exact template for this chain line.
	// Keep the line on the item, without inventing a market filter.
	idx := modifierIndex{"附加#至#閃電傷害": {}, "每個被擊殺的敵人,獲得#魔力": {}}
	it, ok := m.parse(idx)
	if !ok || it.Base != p.Base || it.Advanced || it.Metrics["ilvl"] != 0 || it.Metrics["dex"] != 0 || it.Metrics["crit"] != 5 || it.Metrics["aps"] != 1.15 || it.Metrics["pdps"] != 81.075 || it.Metrics["edps"] != 87.4 || it.Metrics["dps"] != 168.475 || len(it.affixes) != 2 {
		t.Fatalf("parse %+v", it)
	}
	e := Engine{Bases: Catalog{{"防衛者之弓", "Guardian Bow", "weapon"}}, Config: Settings{SmartPricing: true, OfficialMarket: true}}
	target, ok := e.smartTarget(it)
	if !ok || target.Base != "Guardian Bow" || target.Rarity != "magic" {
		t.Fatal(target)
	}
	for _, a := range it.affixes {
		if a.Kind != "plain" {
			t.Fatal("invented advanced source", a)
		}
	}
}
func TestMemoryPanelUnique(t *testing.T) {
	p := itemtip.Panel{Surface: "stash", Identity: itemtip.Identity{Rarity: "unique", Base: "粗製弓", Stack: 1}, Lines: []string{"鰥寡之托", "粗製弓", "[Bow|弓]", "[Physical|物理]傷害: <valuedefault>{6 到 9}", "[Critical|暴擊]率: <valuedefault>{5.00%}", "每秒攻擊次數: <valuedefault>{1.20}", "增加150%從已裝備[Quiver|箭袋]獲得的加成", "\"測試敘述 123", "物品備註", "+99最大生命"}}
	m, err := projectPanel(p)
	if err != nil || len(m.Stats) != 4 || m.Stats[3] != "增加150%從已裝備箭袋獲得的加成" {
		t.Fatal(err, m)
	}
	it, ok := m.parse(nil)
	if !ok || it.Metrics["dps"] != 9 || it.Metrics["life"] != 0 || it.Name != "鰥寡之托" || it.Base != "粗製弓" || it.Advanced {
		t.Fatal(it)
	}
	e := Engine{Config: Settings{OfficialMarket: true, SmartPricing: true}, Bases: Catalog{{"粗製弓", "Crude Bow", "weapon"}}, Variants: []Variant{{"unique", "Widowhail", "鰥寡之托", "Crude Bow", "粗製弓"}, {"unique", "Widowhail", "鰥寡之托", "Runeforged Crude Bow", "符鍛粗製弓"}}}
	target, ok := e.smartTarget(it)
	if !ok || target.Base != "Crude Bow" || target.Name != "Widowhail" {
		t.Fatal(target)
	}
}
func TestMemoryPanelRejectsInvalidPresentations(t *testing.T) {
	for name, edit := range map[string]func(*itemtip.Panel){
		"wrong base":     func(p *itemtip.Panel) { p.Base = "粗製弓" },
		"wrong rarity":   func(p *itemtip.Panel) { p.Rarity = "rare" },
		"empty":          func(p *itemtip.Panel) { p.Lines = nil },
		"unknown source": func(p *itemtip.Panel) { p.Surface = "chat" },
		"unidentified":   func(p *itemtip.Panel) { p.Lines[2] = "未鑑定" },
		"conflict":       func(p *itemtip.Panel) { p.Lines[3] = "[Corrupted|已汙染]" },
		"wrong stack":    func(p *itemtip.Panel) { p.Stack = 2 },
		"markup":         func(p *itemtip.Panel) { p.Lines[8] = "未完成<value>{5" },
		"oversized":      func(p *itemtip.Panel) { p.Lines[0] = strings.Repeat("字", 150) },
	} {
		t.Run(name, func(t *testing.T) {
			p := magicPanel()
			edit(&p)
			if got, err := projectPanel(p); err == nil || got.Name != "" {
				t.Fatal(got, err)
			}
		})
	}
}

func TestMemoryQuestUsesTypedLabelAndNeverPricesTheName(t *testing.T) {
	p := itemtip.Panel{Identity: itemtip.Identity{Base: "覲見國王", Stack: 1}, Surface: "inventory", Lines: []string{"覲見國王", "[QuestItem|任務道具]", "任務說明 88"}}
	m, err := projectPanel(p)
	if err != nil || m.Rarity != "quest" || m.Name != p.Base || len(m.Stats) != 0 || m.Surface != "inventory" {
		t.Fatal(m, err)
	}
	item, ok := (&Engine{}).memoryObservation(m)
	if !ok || item.Rarity != "quest" {
		t.Fatal(item)
	}
	e := Engine{Config: Settings{OfficialMarket: true, SmartPricing: true, POE2Way: true, PriceCache: true}}
	if plan := e.plan(item); len(plan) != 0 {
		t.Fatal("quest should not plan a market search")
	}
	card := e.lookup(context.Background(), item, func(Card) { t.Error("unexpected interim quote") })
	if !card.Notice || card.Price != "任務物品" {
		t.Fatal(card)
	}
	p.Rarity = "currency"
	if _, err := projectPanel(p); err == nil {
		t.Fatal("conflicting typed item")
	}
	p.Rarity = ""
	p.Lines[1] = "任務道具"
	if _, err := projectPanel(p); err == nil {
		t.Fatal("untyped quest guess")
	}
	p.Lines[1] = "[QuestItem|任務道具]"
	p.Lines[0] = "另一件物品"
	if _, err := projectPanel(p); err == nil {
		t.Fatal("quest title mismatch")
	}
}

func TestMemoryBowCachePlanningAndLog(t *testing.T) {
	e := fixtureEngine(t.TempDir(), "Sample", map[string]float64{"exalted": .0025})
	e.Config.MemoryTooltip, e.Config.PriceCache = true, true
	e.Bases = Catalog{{"防衛者之弓", "Guardian Bow", "weapon"}}
	e.templates = modifierIndex{"附加#至#閃電傷害": {}, "每個被擊殺的敵人,獲得#魔力": {}}
	m, err := projectPanel(magicPanel())
	if err != nil {
		t.Fatal(err)
	}
	it, ok := e.memoryObservation(m)
	if !ok || it.itemKey == "" || it.trace.source != memorySource {
		t.Fatal(it)
	}
	it.trace = e.beginTrace(memorySource)
	it.trace.event("memoryRequested", map[string]any{"trigger": "F8-single"})
	card, _ := runSmart(t, e, it, 4*time.Second,
		func(q map[string]any) map[string]any {
			if q["mode"] != "cache" || q["source"] != memorySource || q["itemKey"] != it.itemKey {
				t.Fatal(q)
			}
			return map[string]any{"cache": map[string]any{"hit": false}}
		},
		func(q map[string]any) map[string]any {
			if q["mode"] != "appraise" || q["source"] != memorySource || q["base"] != "Guardian Bow" ||
				q["advanced"] != false || q["metrics"].(map[string]any)["dps"] != 168.475 || len(q["lines"].([]any)) != 2 {
				t.Fatal(q)
			}
			return map[string]any{"plan": []appraisalStep{{Detail: "DPS ≥ 168", Change: "原值", Filters: []Filter{{"dps", 168}}}}}
		},
		func(q map[string]any) map[string]any {
			if q["mode"] != "appraise-round" || q["round"] != float64(1) {
				t.Fatal(q)
			}
			return askReply([]Offer{{Amount: 1, Currency: "exalted"}, {Amount: 2, Currency: "exalted"}, {Amount: 3, Currency: "exalted"}, {Amount: 4, Currency: "exalted"}, {Amount: 5, Currency: "exalted"}}, 5)
		})
	if card.Notice || card.appraisal == nil || card.appraisal.SelectedRequestID == "" {
		t.Fatal(card)
	}
	var received, displayed bool
	for _, event := range readPriceEvents(t, e) {
		if event.CheckID != it.trace.check || event.Source != memorySource {
			t.Fatal(event)
		}
		if event.Event == "received" {
			received = event.Details["location"] == "stash" && len(event.Details["visibleStats"].([]any)) == 7 && event.Details["advanced"] == false
		}
		if event.Event == "display" {
			displayed = event.Details["selectedRequestId"] == card.appraisal.SelectedRequestID
		}
	}
	if !received || !displayed {
		t.Fatal("incomplete history")
	}
}

func TestMemoryFingerprintsAndVerification(t *testing.T) {
	m, _ := projectPanel(magicPanel())
	k := m.digest()
	slices.Reverse(m.Stats)
	if m.digest() != k {
		t.Fatal("line order changed key")
	}
	for _, change := range []func(*memoryItem){
		func(i *memoryItem) { i.Name = "other" },
		func(i *memoryItem) { i.Corrupted = true },
		func(i *memoryItem) { i.Stats = []string{"+100最大生命"} },
		func(i *memoryItem) { i.Stack = 5 },
	} {
		v := m
		change(&v)
		if v.digest() == k {
			t.Fatal("different observation reused cache")
		}
	}
	e := Engine{Bases: Catalog{{"弓", "Bow", "weapon"}}}
	if _, ok := e.memoryObservation(m); ok {
		t.Fatal("a substring cannot verify the bound base")
	}
	e.Bases = Catalog{{"防衛者之弓", "Guardian Bow", "weapon"}}
	m.Stats = nil
	if _, ok := e.memoryObservation(m); ok {
		t.Fatal("naked magic base")
	}
	m, _ = projectPanel(magicPanel())
	item, ok := e.memoryObservation(m)
	item.trace = e.beginTrace(memorySource)
	if !ok || planningInput(item, Request{}).Source != "memory" || item.trace.e != nil {
		t.Fatal("logging disabled changed source")
	}
}

func TestMemoryMissNoStalePrice(t *testing.T) {
	for err, status := range map[error]string{itemtip.ErrNoSelection: "NO_SELECTION", itemtip.ErrEmpty: "EMPTY_CELL", itemtip.ErrLayout: "UNSUPPORTED_LAYOUT", itemtip.ErrNoTip: "NO_TOOLTIP", itemtip.ErrChanged: "CHANGED", itemtip.ErrAmbiguous: "AMBIGUOUS", context.DeadlineExceeded: "TIMEOUT", badPresentation: "UNSUPPORTED"} {
		if panelStatus(err) != status {
			t.Fatal(err)
		}
		var s Session
		now := time.Now()
		for _, title := range []string{"一", "二", "三"} {
			g, _ := s.start(now, 1, 2, Item{})
			if !s.finish(now, g, Card{Title: title}) {
				t.Fatal("price lost")
			}
		}
		g, _ := s.start(now, 1, 2, Item{})
		c := memoryMiss(status, true)
		if !c.Notice || c.Source != memoryLabel || c.Price == "" || !s.finish(now, g, c) || s.settled || s.Until.Sub(now) != ocrNoticeTime {
			t.Fatal(status, c)
		}
		if !s.check(now.Add(5*time.Second), 1, 2) || s.Card.Title != "三" || len(s.summaries()) != 2 {
			t.Fatal("miss evicted real quote")
		}
		if strings.Contains(memoryMiss(status, false).Note, "雙擊") {
			t.Fatal("disabled OCR prompt")
		}
	}
}

func TestMemoryCurrencyStackAndUnknown(t *testing.T) {
	m, err := projectPanel(itemtip.Panel{Identity: itemtip.Identity{Rarity: "currency", Base: "神聖石", Stack: 13}, Surface: "stash", Lines: []string{"神聖石", "堆疊數量: 13/10"}})
	if err != nil {
		t.Fatal(err)
	}
	e := Engine{}
	if _, ok := e.memoryObservation(m); ok {
		t.Fatal("unverified category")
	}
	e.Variants = []Variant{{Rarity: "currency", BaseTW: m.Name, BaseEN: "Divine Orb"}}
	it, ok := e.memoryObservation(m)
	if !ok || it.Stack != 13 || it.Rarity != "currency" || len(it.visibleStats) != 0 {
		t.Fatal(it)
	}
}
