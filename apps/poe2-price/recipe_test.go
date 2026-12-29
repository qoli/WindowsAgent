package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readRecipe(t *testing.T, e *Engine, observation Tooltip) (Item, string) {
	t.Helper()
	return readFrameResponse(t, e, directTrigger, map[string]any{"tooltip": observation})
}

func readFrameResponse(t *testing.T, e *Engine, trigger string, body map[string]any) (Item, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	e.Config.DirectOCR = trigger == directTrigger
	e.Config.TooltipOnTimeout = trigger == "timeout"
	type reply struct {
		item Item
		code string
	}
	done := make(chan reply, 1)
	go func() { it, code := e.readFrame(ctx, 123, trigger, ""); done <- reply{it, code} }()
	q := waitForQuery(t, e.Dir, "")
	if q["mode"] != "tooltip" || q["trigger"] != trigger {
		t.Fatal(q)
	}
	body["id"], body["at"], body["league"] = q["id"], q["at"], q["league"]
	raw, err := json.Marshal(body)
	path := filepath.Join(e.Dir, "offer-"+q["id"].(string)+".json")
	if err != nil || os.WriteFile(path+".part", raw, 0600) != nil || os.Rename(path+".part", path) != nil {
		t.Fatal("frame observation")
	}
	r := <-done
	return r.item, r.code
}

func TestRecipeGemUsesOnlySameLevel(t *testing.T) {
	const name = "維里西姆強化"
	const english = "Powered by Verisium"
	e := fixtureEngine(t.TempDir(), "Sample", map[string]float64{"chaos": .04})
	v := Variant{Rarity: "gem", BaseTW: name, BaseEN: english}
	e.Variants = []Variant{v}
	obs := Tooltip{Rarity: "gem", Action: "recipe", Name: name, Base: name, Stack: 1, Stats: []string{"技能等級:18"}}
	it, code := readRecipe(t, e, obs)
	if code != "" || it.Class != "技能寶石" || it.Metrics["gemLevel"] != 18 || it.location != "recipe" || !strings.Contains(it.title(), "等級 18") {
		t.Fatal(it, code)
	}
	if len(e.plan(it)) != 1 {
		t.Fatal("gem comparison must not widen")
	}
	c, _ := runSmart(t, e, it, 3*time.Second, func(q map[string]any) map[string]any {
		if q["base"] != english || q["rarity"] != "gem" || q["gemLevel"] != float64(18) || q["corrupted"] != false || q["filters"] != nil {
			t.Fatal(q)
		}
		return map[string]any{"total": 153, "partial": false, "offers": sampleOffers("chaos", 5, 5, 5, 5, 5)}
	})
	if c.Notice || !strings.Contains(c.Price, "5 C") || !strings.Contains(c.Detail, "同名同級") || c.Reference != "" {
		t.Fatal(c)
	}
	obs.Stats = []string{"技能等級:20"}
	if it.itemKey == obs.digest() {
		t.Fatal("cache mixed levels")
	}
	for _, stats := range [][]string{nil, {"技能"}, {"等級:78"}, {"技能等級:78"}, {"技能等級:0"}, {"技能等級:18", "技能等級:20"}} {
		obs.Stats = stats
		if _, ok := obs.item(nil); ok {
			t.Fatal(stats)
		}
	}
	obs.Stats = []string{"技能等級:18"}
	e.Variants = append(e.Variants, v)
	if _, code = readRecipe(t, e, obs); code != "RECIPE_INDEX" {
		t.Fatal("ambiguous gem", code)
	}
	obs.Stats = []string{"輔助"}
	obs.Name = "符煉刀刃"
	obs.Base = obs.Name
	e.Variants = []Variant{{Rarity: "gem", BaseTW: obs.Name, BaseEN: "Runeforged Blades"}}
	support, code := readRecipe(t, e, obs)
	if code != "" || support.Class != "輔助寶石" || len(e.plan(support)) != 1 || e.plan(support)[0].request.GemLevel != 0 {
		t.Fatal(code, support)
	}
}

func TestRecipeFluxUsesExpedition(t *testing.T) {
	const tw = "奇術熔劑（等級19）"
	const en = "Thaumaturgic Flux (Level 19)"
	e := fixtureEngine(t.TempDir(), "Sample", nil)
	e.Variants = []Variant{{Rarity: "currency", BaseTW: tw, BaseEN: en}}
	var table exchangeTable
	if err := json.Unmarshal([]byte(`{"items":[{"id":"f19","name":"Thaumaturgic Flux (Level 19)"},{"id":"f20","name":"Thaumaturgic Flux (Level 20)"}],"lines":[{"id":"f19","primaryValue":0.003791},{"id":"f20","primaryValue":0.04988}]}`), &table); err != nil {
		t.Fatal(err)
	}
	table.Fetched = time.Now()
	table.Core.Rates.Exalted = 373.5
	e.exchanges["Expedition"] = &table
	obs := Tooltip{Name: "奇術熔劑(等級19)", Base: "奇術熔劑(等級19)", Stack: 1, Rarity: "currency", Action: "recipe"}
	it, code := readRecipe(t, e, obs)
	if code != "" || it.Name != tw {
		t.Fatal(code, it)
	}
	c := e.lookup(context.Background(), it, func(Card) {})
	if c.Notice || c.Price != "≈ 0.00379 D" || !strings.Contains(c.Reference, "1.42") || c.Source != "通貨交易所" {
		t.Fatal(c)
	}
}
