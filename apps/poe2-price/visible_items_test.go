package main

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/apps/poe2-price/internal/itemtip"
)

func propertyPanel(name string, stats ...string) itemtip.Panel {
	return itemtip.Panel{Surface: "stash", Identity: itemtip.Identity{Rarity: "currency", Base: name, Stack: 1}, Lines: append([]string{name}, stats...)}
}

func TestControllerPropertyLookupsMatchOriginal(t *testing.T) {
	e := trialEngine(t)
	e.Bases = append(e.Bases, Base{"奢華之胎贈", "Lavish Wombgift", "wombgift"})
	e.Config.POE2Way = true
	type example struct {
		p   itemtip.Panel
		raw string
	}
	tests := []example{
		{propertyPanel("巨靈之幣", "[TrialCoin|試煉代幣]", "區域等級: <valuedefault>{28}", "試煉數量: 1", "物品等級: 28"), coinText},
		{propertyPanel("最後通牒雕刻", "區域等級: 54", "試煉數量: 4"), ultimatumText},
		{propertyPanel("奢華之胎贈", "物品等級: <valuedefault>{78}", "需要 327 [Hiveblood|巢裔之血]"), giftText},
	}
	for _, hint := range []string{"勝利", "怯懦", "致命"} {
		tests = append(tests, example{propertyPanel("最後通牒雕刻", "區域等級: 80", "試煉數量: 10", hint, "物品等級: 82", "物品備註", "勝利"), strings.Replace(highTrialText, "致命", hint, 1)})
	}
	seen := map[string]bool{}
	for _, tc := range tests {
		m, err := projectPanel(tc.p)
		if err != nil || seen[m.digest()] {
			t.Fatalf("ambiguous property card %v %v", m, err)
		}
		seen[m.digest()] = true
		it, ok := e.memoryObservation(m)
		if !ok {
			t.Fatalf("rejected %v", m)
		}
		orig, ok := parseItem(tc.raw)
		if !ok || it.Class != orig.Class {
			t.Errorf("wrong class for %q got %s want %s", it.Name, it.Class, orig.Class)
		}
		want, got := e.plan(orig), e.plan(it)
		if len(want) != 1 || !reflect.DeepEqual(got, want) || !got[0].request.exactProperties() {
			t.Fatalf("missing or different search %v %v", got, want)
		}
		tip := Tooltip{Action: "stash", Name: m.Name, Base: m.Base, Rarity: m.Rarity, Stack: 1, Stats: m.Stats}
		other, ok := tip.observation(e.Bases, e.templates)
		if !ok || other.Class != orig.Class || !reflect.DeepEqual(e.plan(other), want) {
			t.Errorf("OCR and single diverged %v", m)
		}
		if _, ok := e.wayInput(it); ok {
			t.Fatal("invalid exchange fallback")
		}
	}
}

func TestControllerRejectsUnverifiedProperties(t *testing.T) {
	e := trialEngine(t)
	e.Bases = append(e.Bases, Base{"奢華之胎贈", "Lavish Wombgift", "wombgift"})
	for _, p := range []itemtip.Panel{
		propertyPanel("巨靈之幣", "物品等級: 80", "試煉數量: 4"),
		propertyPanel("巨靈之幣", "區域等級: 80", "試煉數量: 4", "致命"),
		propertyPanel("最後通牒雕刻", "區域等級: 80", "試煉數量: 10", "勝利", "致命"),
		propertyPanel("最後通牒雕刻", "區域等級: 80", "試煉數量: 10", "試煉數量: 4"),
		propertyPanel("最後通牒雕刻", "區域等級: 80", "物品備註", "試煉數量: 10"),
		propertyPanel("奢華之胎贈", "物品等級: 80"),
		propertyPanel("奢華之胎贈", "物品等級: 80", "需要 0 巢裔之血"),
		propertyPanel("未知之胎贈", "物品等級: 80", "需要 558 巢裔之血"),
	} {
		m, err := projectPanel(p)
		if err == nil {
			if _, ok := e.memoryObservation(m); ok {
				t.Errorf("accepted %v", m)
			}
		}
	}
	for _, m := range []memoryItem{
		{Name: "巨靈之幣", Base: "巨靈之幣", Rarity: "currency", Stats: []string{"區域等級: 80", "試煉數量: 4"}, Stack: 2},
		{Name: "巨靈之幣", Base: "巨靈之幣", Rarity: "currency", Stats: []string{"區域等級: 80", "試煉數量: 4"}, Stack: 1, Corrupted: true},
	} {
		if _, ok := e.memoryObservation(m); ok {
			t.Errorf("unsafe identity %v", m)
		}
	}
}

func TestControllerPunctuationKeepsOtherStats(t *testing.T) {
	p := magicPanel()
	p.Lines = append(p.Lines[:2], "增加18%護甲值、閃避和能量護盾", "+112最大生命", "物品備註", "+99最大生命")
	m, err := projectPanel(p)
	if err != nil || len(m.Stats) != 2 || !slices.Contains(m.Stats, "+112最大生命") {
		t.Fatal("dropped panel", m, err)
	}
	it, ok := m.parse(modifierIndex{"#最大生命": {}})
	if !ok || len(it.affixes) != 1 || it.affixes[0].Text != "+112最大生命" {
		t.Fatal("unexpected filters", it.affixes)
	}
}

func TestControllerWaystoneReference(t *testing.T) {
	e := fixtureEngine(t.TempDir(), "Sample", map[string]float64{"exalted": .0025})
	e.Config.PriceCache, e.Config.LogQuotes = true, true
	e.Bases = Catalog{{"換界石（階級 15）", "Waystone (Tier 15)", "map"}, {"其他地圖", "Test Map", "map"}}
	p := itemtip.Panel{Surface: "stash", Identity: itemtip.Identity{Base: "換界石（階級 15）", Stack: 1, Rarity: "rare", Corrupted: true}, Lines: []string{"試驗 刀鋒", "換界石(階級 15)", "怪物增加15%攻擊、施放、移動速度", "已汙染"}}
	m, err := projectPanel(p)
	if err != nil {
		t.Fatal(err)
	}
	it, ok := e.memoryObservation(m)
	if !ok {
		t.Fatal("unrecognized tier", m)
	}
	it.trace = e.beginTrace(memorySource)
	c, _ := runSmart(t, e, it, 3*time.Second, func(q map[string]any) map[string]any {
		if q["base"] != "Waystone (Tier 15)" || q["rarity"] != "rare" || q["corrupted"] != true || q["filters"] != nil {
			t.Error(q)
		}
		return askReply(sampleOffers("exalted", 1, 1, 1, 2, 2), 5)
	})
	if !c.Notice || c.tierReferenceID == "" || !strings.Contains(c.Source, "參考") || !strings.Contains(c.Detail, "15") || !strings.Contains(c.Note, "不納入估值") {
		t.Fatal(c)
	}
	var query, reply, display bool
	for _, event := range readPriceEvents(t, e) {
		d := event.Details
		switch event.Event {
		case "query":
			query = d["referenceOnly"] == true && d["provider"] == "official"
		case "response":
			reply = d["referenceOnly"] == true && d["requestId"] == c.tierReferenceID
		case "display":
			display = d["notice"] == true && d["tierReferenceId"] == c.tierReferenceID && d["selectedRequestId"] == nil
		}
	}
	if !query || !reply || !display {
		t.Fatal("missing reference trace", query, reply, display)
	}
	p.Base = "其他地圖"
	p.Lines = []string{"試驗 刀鋒", p.Base}
	m, err = projectPanel(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok = e.memoryObservation(m); ok {
		t.Fatal("accepted unknown map")
	}
}

func TestControllerPropertyDispatch(t *testing.T) {
	e := trialEngine(t)
	m, err := projectPanel(propertyPanel("最後通牒雕刻", "區域等級: 80", "試煉數量: 10", "勝利"))
	if err != nil {
		t.Fatal(err)
	}
	it, ok := e.memoryObservation(m)
	if !ok {
		t.Fatal(m)
	}
	it.trace = e.beginTrace(memorySource)
	c, _ := runSmart(t, e, it, 3*time.Second, func(q map[string]any) map[string]any {
		tr, ok := q["trial"].(map[string]any)
		if !ok || tr["hint"] != "Victorious" || q["base"] != "Inscribed Ultimatum" {
			t.Error(q)
		}
		return map[string]any{"total": 11, "partial": false, "offers": sampleOffers("chaos", 2, 2), "examined": 10, "sampledAt": time.Now().Unix()}
	})
	if c.Notice || !strings.Contains(c.Detail, "勝利") {
		t.Fatal(c)
	}
}

func TestControllerMissUsesOnlyCatalogFields(t *testing.T) {
	e := trialEngine(t)
	m := memoryItem{Surface: "stash", Base: "巨靈之幣", Name: "巨靈之幣", Rarity: "currency", Stats: []string{"未驗證數字 12345"}}
	d := e.memoryMissDetails(m, "UNSUPPORTED", 42)
	if d["stage"] != "properties" || d["catalogBase"] != "Djinn Barya" || d["lineCount"] != 1 || len(d) != 6 {
		t.Fatal(d)
	}
	m.Name, m.Base = "未驗證名稱", "未驗證底材"
	d = e.memoryMissDetails(m, "UNSUPPORTED", 42)
	data, _ := json.Marshal(d)
	if len(d) != 4 || strings.Contains(string(data), "未驗證") || strings.Contains(string(data), "12345") {
		t.Fatal(d)
	}
	if len(e.memoryMissDetails(m, "CHANGED", 4)) != 2 {
		t.Fatal("stale selection logged")
	}
	if e.memoryMissDetails(memoryItem{}, "UNSUPPORTED", 22)["stage"] != "presentation" {
		t.Fatal("missing stage")
	}
}

func TestControllerExactEnglishFields(t *testing.T) {
	e := trialEngine(t)
	p := propertyPanel("Inscribed Ultimatum", "Area Level: 80", "Number of Trials: 10", "Deadly", "Item Level: 82")
	m, err := projectPanel(p)
	it, ok := e.memoryObservation(m)
	if err != nil || !ok || it.trial == nil || *it.trial != (trialSpec{80, 10, "Deadly"}) {
		t.Fatal(m, it.trial, err)
	}
}

func TestVisibleCacheRevision(t *testing.T) {
	for _, name := range []string{"ocr", memorySource} {
		for _, rarity := range []string{"rare", "magic", "normal", "currency", "unique"} {
			if changed := visibleDigest(name, rarity, []byte("sample")) != itemDigest(name, "sample"); changed != (rarity == "rare" || rarity == "magic") {
				t.Fatal(name, rarity)
			}
		}
	}
}
