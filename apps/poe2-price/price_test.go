package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const staff = `物品種類: 細杖
稀有度: 稀有
試驗 風暴
剃刃細杖
--------
物理傷害: 88 到 148 (augmented)
閃電傷害: 3 到 74 (lightning)
暴擊率: 13.10% (augmented)
每秒攻擊次數: 1.35
--------
需求: 等級 77, 127 敏捷, 50 智慧
--------
物品等級: 81`
const cash = "物品種類: 可堆疊通貨\r\n稀有度: 通貨\r\n混沌石\r\n--------\r\n堆疊數量: 6/20\r\n"

var bases = Catalog{{"剃刃細杖", "Razor Quarterstaff", "weapon"}, {"換界石（階級 15）", "Waystone (Tier 15)", "map"}, {"巨型重錘", "Giant Maul", "weapon"}}

func TestHeaders(t *testing.T) {
	for _, entry := range []struct {
		text, base string
		advanced   bool
	}{
		{staff, "Razor Quarterstaff", false},
		{staff + "\r\n{ 前綴 \"試驗\"(階層：6) }\r\n附加3(1-4)至74(73-81)閃電傷害", "Razor Quarterstaff", true},
		{"物品種類: 換界石\n稀有度: 稀有\n碎片 山崖\n換界石（階級 15）\n--------\n已汙染", "Waystone (Tier 15)", false},
		{"物品種類: 雙手錘\n稀有度: 魔法\n平衡的巨型重錘\n--------", "Giant Maul", false},
		{"Item Class: Staff\nRarity: Rare\nYou cannot use this item.\n--------\nDeep Blue\nRazor Quarterstaff\n--------", "Razor Quarterstaff", false},
	} {
		it, ok := parseItem(entry.text)
		if !ok || it.Advanced != entry.advanced {
			t.Fatalf("parse %+v", it)
		}
		b, ok := bases.Resolve(it)
		if !ok || b.EN != entry.base {
			t.Fatalf("resolve %s %#v", it.Base, b)
		}
	}
}
func TestRejectOtherText(t *testing.T) {
	for _, x := range []string{"", "note\n" + staff, "稀有度: 稀有\n武器\n--------", staff + "\x00bad", strings.Repeat("x", 65538), strings.Replace(cash, "6/20", "1/0", 1), strings.Replace(cash, "6/20", "0/20", 1), strings.Replace(cash, "通貨\r\n混沌石", "文字\r\n混沌石", 1)} {
		if _, ok := parseItem(x); ok {
			t.Fatal("accepted invalid data")
		}
	}
}
func TestFilters(t *testing.T) {
	it, _ := parseItem(staff)
	if !reflect.DeepEqual(filters(it, bases[0]), []Filter{{"dps", 179}, {"crit", 11}}) {
		t.Fatalf("metrics %v", it.Metrics)
	}
	armour, _ := parseItem("Item Class: Boots\nRarity: Rare\nTest\nBoots\n--------\n+120(115-129) to maximum Life\n+32% to Lightning Resistance\n30% increased Movement Speed")
	if armour.Metrics["res"] != 32 || armour.Metrics["life"] != 120 || armour.Metrics["ms"] != 30 {
		t.Fatal(armour.Metrics)
	}
	if _, ok := (Catalog{{"甲", "A", "armour"}, {"甲", "B", "armour"}}).Resolve(Item{Base: "甲"}); ok {
		t.Fatal("ambiguous title")
	}
}
func TestRadar(t *testing.T) {
	now := time.Now()
	it, ok := parseItem(cash)
	if !ok || it.Stack != 6 {
		t.Fatal(it)
	}
	p := Product{TW: "混沌石", Kind: "exchange", Ex: 14.0, Div: .05, TS: now.Unix()}
	data := Export{League: "sample", Latest: now.Unix(), Items: []Product{p}}
	c := data.price(it, now)
	if c.Notice || !strings.Contains(c.Price, "84 崇高石") || !strings.Contains(c.Detail, "14 崇高石") {
		t.Fatal(c)
	}
	if !data.price(it, now.Add(49*time.Hour)).Notice {
		t.Fatal("stale quote accepted")
	}
	unique, _ := parseItem("物品種類: 長靴\n稀有度: 傳奇\n雙星\n青銅脛甲\n--------\n已汙染")
	p = Product{TW: "雙星", BaseTW: "青銅脛甲", Kind: "stash", Type: "UniqueArmours", Ex: 23, Div: .1, TS: now.Unix()}
	data.Items = []Product{p}
	if !data.price(unique, now).Notice {
		t.Fatal("wrong corruption")
	}
	p.Corrupted = true
	data.Items = append(data.Items, p)
	if data.price(unique, now).Notice {
		t.Fatal("valid missing")
	}
	data.Items = append(data.Items, p)
	if !data.price(unique, now).Notice {
		t.Fatal("ambiguous quote")
	}
	unique.Base = "符煉青銅脛甲"
	if !data.price(unique, now).Notice {
		t.Fatal("wrong variant")
	}
}
func TestExpiryAndSupersession(t *testing.T) {
	var s Session
	now := time.Now()
	g1, c := s.start(now, 12, 12, Item{})
	g2, _ := s.start(now.Add(time.Second), 12, 12, Item{})
	if c.Err() == nil || s.finish(now.Add(2*time.Second), g1, Card{}) {
		t.Fatal("stale response")
	}
	if !s.finish(now.Add(7*time.Second), g2, Card{Title: "new"}) || s.Card.Title != "new" {
		t.Fatal("missed response")
	}
	if !s.check(now.Add(87*time.Second-time.Millisecond), 12, 12) || s.check(now.Add(87*time.Second), 12, 12) {
		t.Fatal("must show for 80s after result")
	}
	g3, _ := s.start(now, 12, 12, Item{})
	if s.check(now, 12, 13) || s.finish(now, g3, Card{}) {
		t.Fatal("foreground change")
	}
}
func TestMarketPrices(t *testing.T) {
	r := Response{Total: 99, Offers: []Offer{{Amount: 1, Currency: "transmute"}, {Amount: 1, Currency: "regal"}, {Amount: 1, Currency: "regal"}, {Amount: 2, Currency: "regal"}, {Amount: 1, Currency: "exalted"}}}
	c := r.price(Item{}, "")
	if !strings.Contains(c.Price, "崇高石") || !strings.Contains(c.Price, "1–2 富豪石") || !strings.Contains(c.Price, "蛻變石") {
		t.Fatal(c.Price)
	}
	if !(Response{Total: 0}).price(Item{}, "").Notice {
		t.Fatal("empty listings")
	}
	if !(Response{Total: 1, Offers: []Offer{{Currency: "exalted"}}}).price(Item{}, "").Notice {
		t.Fatal("zero price")
	}
}
func TestMarketIPC(t *testing.T) {
	e := Engine{Dir: t.TempDir()}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	q := Request{ID: "test", Base: "Example", At: time.Now().Unix(), League: "Test"}
	b, _ := json.Marshal(Response{ID: "old", League: q.League, At: q.At})
	if err := os.WriteFile(filepath.Join(e.Dir, "offer-test.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ask(ctx, q); err == nil || ctx.Err() != nil {
		t.Fatal("wrong reply accepted or not consumed")
	}
	files, err := os.ReadDir(e.Dir)
	if err != nil || len(files) != 0 {
		t.Fatal("leaked payload")
	}
}

const qualityTiara = "物品種類: 頭部\r\n稀有度: 中\r\n精良的 巫術頭冠\r\n--------\r\n品質: +10% (augmented)\r\n能量護盾: 107 (augmented)\r\n--------\r\n需求: 等級 70, 99 智慧\r\n--------\r\n物品等級: 72\r\n"

func TestSuperiorBase(t *testing.T) {
	c := Catalog{{"巫術頭冠", "Sorcerous Tiara", "armour"}}
	for _, s := range []string{qualityTiara, strings.Replace(qualityTiara, "精良的 ", "卓越 ", 1), "Item Class: Helmets\nRarity: Normal\nSuperior Sorcerous Tiara\n--------\nItem Level: 72\nQuality: +10%"} {
		it, ok := parseItem(s)
		b, found := c.Resolve(it)
		if !ok || !found || it.Rarity != "normal" || it.title() != it.Name || b.EN != "Sorcerous Tiara" || !reflect.DeepEqual(filters(it, b), []Filter{{"ilvl", 72}, {"quality", 10}}) {
			t.Fatal(it, b, ok, found)
		}
	}
}

func TestExchangeStashStack(t *testing.T) {
	it, ok := parseItem(strings.Replace(cash, "6/20", "31 / 20", 1))
	if !ok || it.Stack != 31 {
		t.Fatal(it)
	}
	var table exchangeTable
	if json.Unmarshal([]byte(`{"core":{"primary":"divine","rates":{"chaos":23.61,"exalted":354.1}},"items":[{"id":"chaos","name":"Chaos Orb"}],"lines":[{"id":"chaos","primaryValue":0.04236}]}`), &table) != nil {
		t.Fatal()
	}
	table.Fetched = time.Now()
	e := Engine{Config: Settings{League: "Test", OfficialMarket: true}, Variants: []Variant{{Rarity: "currency", BaseTW: "混沌石", BaseEN: "Chaos Orb"}}, exchanges: map[string]*exchangeTable{"Currency": &table}}
	c := e.lookup(context.Background(), it, func(Card) { t.Fatal("currency attempted market search") })
	if c.Price != "≈ 1.31316 D" || !strings.Contains(c.Title, "31") || !strings.Contains(c.Detail, "23.61") || c.Notice {
		t.Fatalf("%+v", c)
	}
	table.Lines = append(table.Lines, table.Lines[0])
	if _, ok = table.rate("Chaos Orb"); ok {
		t.Fatal("ambiguous line")
	}
}
