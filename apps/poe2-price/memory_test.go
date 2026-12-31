package main

import (
	"slices"
	"strings"
	"testing"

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
