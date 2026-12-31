package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/qoli/WindowsAgent/apps/poe2-price/internal/itemtip"
)

func flaskEngine() *Engine {
	return &Engine{Bases: Catalog{{"高階生命藥劑", "Colossal Life Flask", "flask"}, {"滅火護符", "Dousing Charm", "flask"}, {"黃玉護符", "Topaz Charm", "flask"}},
		Config: Settings{OfficialMarket: true, SmartPricing: true, MemoryTooltip: true}, templates: modifierIndex{"#%閃電抗性": {}, "增加#%獲得的充能": {}}}
}

func TestFlaskMemoryAndOCRUseSameTradeConditions(t *testing.T) {
	e := flaskEngine()
	for _, tc := range []struct {
		name, base, en string
		body, mods     []string
	}{
		{"煨煨的無底的高階生命藥劑", "高階生命藥劑", "Colossal Life Flask", []string{"4 秒內恢復 450 生命", "每次使用會從 75 充能次數中消耗 10 次", "目前有 0 充能次數", "需求: 等級 38"}, []string{"23%恢復量立即恢復", "增加50%獲得的充能"}},
		{"滅火護符無底的", "滅火護符", "Dousing Charm", []string{"持續 3 秒", "目前有 0 充能次數"}, []string{"增加52%獲得的充能"}},
		{"測試黃玉護符", "黃玉護符", "Topaz Charm", []string{"+25%閃電抗性"}, []string{"增加30%持續時間", "每次使用減少23%充能"}},
	} {
		t.Run(tc.en, func(t *testing.T) {
			p := itemtip.Panel{Surface: "stash", Identity: itemtip.Identity{Rarity: "magic", Base: tc.base, Stack: 1}, Lines: append(append([]string{tc.name}, tc.body...), tc.mods...)}
			m, err := projectPanel(p)
			if err != nil {
				t.Fatal(err)
			}
			mem, ok := e.memoryObservation(m)
			if !ok || mem.location != "stash" {
				t.Fatalf("memory rejected %+v", m)
			}
			panel := Tooltip{Rarity: "magic", Name: tc.name, Base: tc.name, Action: "stash", Corrupted: new(bool), Stats: tc.mods}
			if tc.base == "黃玉護符" {
				panel.Stats = append([]string{"+25%閃電抗性"}, tc.mods...)
			}
			ocr, ok := panel.observation(e.Bases, e.templates)
			if !ok {
				t.Fatal("OCR rejected")
			}
			ocr.location = panel.Action
			want := []appraisalLine{}
			for _, text := range tc.mods {
				want = append(want, appraisalLine{"plain", text})
			}
			for src, it := range map[string]Item{"memory": mem, "ocr": ocr} {
				target, ok := e.smartTarget(it)
				q := planningInput(it, target)
				if !ok || q.Source != src || q.Base != tc.en || q.Name != "" || q.Advanced || !slices.Equal(q.Lines, want) {
					t.Fatalf("incorrect projection %+v", q)
				}
			}
		})
	}
}

func TestFlaskChargeFillDoesNotInvalidateObservation(t *testing.T) {
	e := flaskEngine()
	m := memoryItem{Surface: "stash", Name: "無底的高階生命藥劑", Base: "高階生命藥劑", Rarity: "magic", Stack: 1, Stats: []string{"目前有 0 充能次數", "增加50%獲得的充能"}}
	it, ok := e.memoryObservation(m)
	if !ok || it.visibleStats[0] != "目前有 0 充能次數" || it.itemKey == "" {
		t.Fatal("observed fill missing")
	}
	m.Stats = []string{"增加50%獲得的充能", "目前有75充能次數"}
	if m.digest() != it.itemKey {
		t.Fatal("charge fill changed the cache key")
	}
	m.Stats[0] = "增加51%獲得的充能"
	if m.digest() == it.itemKey {
		t.Fatal("different rolls shared a key")
	}
	m.Stats = []string{"目前有0充能次數"}
	it, ok = e.memoryObservation(m)
	if !ok || it.affixes == nil || len(it.affixes) != 0 {
		t.Fatal("empty verified panel should get no-match")
	}
	if q, ok := e.smartTarget(it); !ok || q.Base == "" {
		t.Fatal("empty panel priced as a bare base")
	}
	e.Config.SmartPricing = false
	if _, ok = e.memoryObservation(m); ok {
		t.Fatal("disabled planner must not price a bare base")
	}
}

func TestFlaskAdvancedCopyOnlyProjectsExplicitPool(t *testing.T) {
	raw := strings.Join([]string{"物品種類: 護符", "稀有度: 魔法", "黃玉護符 無底的", "--------", "物品等級: 79", "{ 固定詞綴 }", "+25%閃電抗性", "--------", "{ 前綴 }", "增加17(16-20)%持續時間", "{ 後綴 }", "每秒獲得0.15充能", "--------", "備註: 測試", "增加50%獲得的充能"}, "\n")
	it, ok := parseWithIndex(raw, flaskEngine().templates)
	want := []appraisalLine{{"explicit", "增加17(16-20)%持續時間"}, {"explicit", "每秒獲得0.15充能"}}
	if !ok || !it.Advanced || !slices.Equal(it.affixes, want) {
		t.Fatalf("copy projection: %+v", it)
	}
	if len(flaskTemplates) != 17 {
		t.Fatal("unexpected embedded flask template count")
	}
}
