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

const wayShield = "物品種類: 塔盾\n稀有度: 傳奇\n史瓦林\n磨煉塔盾\n--------\n物品等級: 81\n--------\n{ 傳奇詞綴 }\n+55(50-100)最大符文保護\n{ 傳奇詞綴 — 護甲 }\n增加236(200-300)%護甲值\n{ 傳奇詞綴 }\n你受到來自格擋擊中的0(0-20)%傷害\n"
const waySupport = "物品種類: 輔助寶石\n稀有度: 寶石\n菈妲的強襲\n--------\n輔助, 族裔, 投射物\n--------\n需求: 等級 65\n"
const wayBase = "物品種類: 手套\n稀有度: 中\n卓越 烏鐵護手\n--------\n物品等級: 80\n"

func wayFixture(t *testing.T) *Engine {
	e := fixtureEngine(t.TempDir(), "Test", nil)
	e.Config.POE2Way = true
	e.templates = modifierIndex{"增加#%護甲值": {}}
	e.Bases = Catalog{{"烏鐵護手", "Blacksteel Gauntlets", "armour"}, {"磨煉塔盾", "Crucible Tower Shield", "armour"}}
	e.Variants = []Variant{
		{"unique", "Svalinn", "史瓦林", "Crucible Tower Shield", "磨煉塔盾"},
		{"gem", "", "", "Ratha's Assault", "菈妲的強襲"},
		{"currency", "", "", "Exalted Orb", "崇高石"},
		{"currency", "", "", "Djinn Barya", "巨靈之幣"},
	}
	return e
}

func TestWayProjection(t *testing.T) {
	e := wayFixture(t)
	for _, tt := range []struct {
		raw, kind, variant string
		sockets            int
	}{
		{wayShield, "unique", "standard", 0}, {wayShield + "已汙染", "unique", "corrupted", 0},
		{waySupport, "lineage", "", 0},
		{wayBase + "品質: +24% (augmented)", "base", "q24", 0},
		{wayBase + "品質: +27%", "base", "q27", 0},
		{wayBase + "插槽: S S ", "base", "socket", 2},
		{strings.Replace(wayBase, "卓越 ", "精良的 ", 1) + "品質: +20%\n插槽: S", "base", "normal", 0},
		{"物品種類: 通貨\n稀有度: 通貨\n崇高石\n--------\n堆疊數量: 75/20", "exchange", "", 0},
	} {
		it, ok := parseWithIndex(tt.raw, e.templates)
		q, eligible := e.wayInput(it)
		if !ok || !eligible || q.Kind != tt.kind || q.Variant != tt.variant || (q.Kind == "base" && (q.Sockets == nil || *q.Sockets != tt.sockets || q.Level != 80)) {
			t.Fatal(q, ok, eligible)
		}
	}
	for _, text := range []string{
		wayShield + "未鑑定", wayShield + "Sanctified", strings.Replace(wayShield, "磨煉塔盾", "其他", 1),
		wayBase, wayBase + "品質: +23%", wayBase + "插槽: S X", wayBase + "插槽: S\n已汙染", wayBase + "品質: 24%\n品質: 27%",
		wayBase + "品質: 26%\n物品等級: 81", strings.Replace(wayBase, "80", "80?", 1) + "品質: +24%",
		waySupport + "已汙染", waySupport + "等級: 20", strings.Replace(waySupport, "族裔", "其他", 1),
		"物品種類: 通貨\n稀有度: 通貨\n巨靈之幣\n--------\n區域等級: 70",
	} {
		it, ok := parseWithIndex(text, e.templates)
		if _, yes := e.wayInput(it); !ok || yes {
			t.Fatalf("unsafe match %q", text)
		}
	}
	tail := "{ 符文詞綴 }\n增加233(200-300)%護甲值\n{ 傳奇詞綴 }\n增加254(200-300)%護甲值 (rune)\n增加254(200-230)%護甲值\n備註: private\n增加275(200-300)%護甲值"
	it, _ := parseWithIndex(wayShield+tail, e.templates)
	q, ok := e.wayInput(it)
	b, _ := json.Marshal(q)
	if !ok || len(*q.Rolls) != 3 || (*q.Rolls)[2].Value != 0 || strings.Contains(string(b), "private") || strings.Contains(string(b), "史瓦林") || strings.Contains(string(b), "rune") {
		t.Fatal(string(b))
	}
	for _, line := range it.affixes {
		if !strings.Contains(line.Text, "護甲值") {
			t.Fatal("way-only templates leaked into official plan", it.affixes)
		}
	}
	it.Advanced = false
	it.way = wayTraits{}
	q, _ = e.wayInput(it)
	b, _ = json.Marshal(q)
	if !strings.Contains(string(b), `"rolls":[]`) {
		t.Fatal(string(b))
	}
	e.Config.POE2Way = false
	if _, ok := e.wayInput(it); ok {
		t.Fatal("disabled")
	}
}

func waySample(t *testing.T) (Item, wayRequest, wayQuote) {
	e := wayFixture(t)
	it, _ := parseWithIndex(wayShield, e.templates)
	q, _ := e.wayInput(it)
	now := time.Now().UTC()
	q.ID, q.At = strings.Repeat("a", 32), now.Unix()
	day := now.Format(time.DateOnly)
	i, j := 1, 2
	a, b, c, d := 200., 249., 0., 9.
	w := wayQuote{Kind: q.Kind, Variant: q.Variant, Name: q.Name, Base: q.Base, Fetched: q.At, ExPerDiv: 300, Day: day, Groups: "MATCH", GroupsAt: q.At,
		Rows: []wayRow{{900, 45, 800, 1200, day, day, nil}, {1500, 12, 1000, 2100, day, day, []wayCondition{{&i, "explicit.stat_24", &a, &b}, {&j, "explicit.stat_25", &c, &d}}}}}
	return it, q, w
}
func TestWayReplyValidation(t *testing.T) {
	for _, tc := range []string{"ok", "missing", "mixed", "id", "league", "future", "old", "stale", "corrupt", "name", "count", "bucket", "domain", "index", "extra", "overlap", "wrongorder", "noGroupTime", "price", "foreign"} {
		t.Run(tc, func(t *testing.T) {
			_, q, w := waySample(t)
			wire := map[string]any{"at": q.At, "league": q.League, "id": q.ID, "way": &w}
			switch tc {
			case "missing":
				delete(wire, "way")
			case "mixed":
				wire["error"] = "NO_MATCH"
			case "id":
				wire["id"] = "b"
			case "league":
				wire["league"] = "Other"
			case "future":
				w.Fetched += 90
			case "old":
				w.Fetched -= 10805
			case "stale":
				w.Rows[1].First = "2016-01-01"
			case "corrupt":
				w.Variant = "corrupted"
			case "name":
				w.Name = "Other"
			case "count":
				w.Rows[1].N = 4
			case "bucket":
				*w.Rows[1].Conditions[1].Min = 1
			case "domain":
				w.Rows[1].Conditions[1].Stat = "implicit.stat_23"
			case "index":
				w.Rows[1].Conditions[1].Index = nil
			case "extra":
				wire["offers"] = []Offer{}
			case "overlap":
				w.Rows = append(w.Rows, w.Rows[1])
			case "wrongorder":
				w.Rows[0], w.Rows[1] = w.Rows[1], w.Rows[0]
			case "noGroupTime":
				w.GroupsAt = 0
			case "price":
				w.Rows[1].Low = 1700
			case "foreign":
				wire["message"] = "external text"
			}
			raw, _ := json.Marshal(wire)
			if _, err := decodeWayReply(raw, q, time.Now()); (err == nil) != (tc == "ok") {
				t.Fatal(tc, err)
			}
			if _, err := decodeReply(raw, false); err == nil {
				t.Fatal("accepted as official")
			}
		})
	}
}

// A controlled second mailbox must not touch an official query on cancel.
func TestWayCancelAndIsolate(t *testing.T) {
	e := wayFixture(t)
	it, q, _ := waySample(t)
	primary := filepath.Join(e.Dir, "query.json")
	if err := os.WriteFile(primary, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan wayResult, 1)
	go func() { done <- e.queryWay(ctx, it, q) }()
	aux := filepath.Join(e.Dir, "way-query.json")
	until := time.Now().Add(time.Second)
	for {
		if _, err := os.Stat(aux); err == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal("missing auxiliary query")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if ans := <-done; ans.quote != nil {
		t.Fatal("received quote after cancel")
	}
	if b, _ := os.ReadFile(primary); string(b) != "keep" {
		t.Fatal("primary overwritten")
	}
	if _, err := os.Stat(aux); !os.IsNotExist(err) {
		t.Fatal("query left active")
	}
}

func TestWayReferenceNeverReplacesChosenRound(t *testing.T) {
	it, q, w := waySample(t)
	r := wayResult{req: q, quote: &w}
	view := appraisalView{Reason: "LIMIT"}
	card := r.merge(it, view.card(it, "", "Radar  ·  7 D"), true)
	if !card.Notice || card.way == nil || !card.way.primary || card.Price != "5 D" || !strings.Contains(card.Note, "限流") || card.Reference != "Radar  ·  7 D" || card.way.height() != 106 ||
		!strings.Contains(card.way.lines[0].label, "格擋承傷 0–9%") || !strings.Contains(card.way.lines[1].label, "不限詞綴") || card.way.lines[1].price != "3 D" {
		t.Fatalf("%+v %+v", card, card.way)
	}
	for _, primary := range []Card{
		{Price: "6 C", appraisal: &appraisalView{SelectedRequestID: "chosen"}},
		{Price: "6 C", Notice: true, appraisal: &appraisalView{ComparisonOnlyID: "compare"}},
		{Price: "6 C", CachedFrom: "old"},
		{Price: "6 C", Source: "同類掛價"},
	} {
		f := r.merge(it, primary, true)
		if f.way == nil || f.way.primary || f.Price != "6 C" || f.appraisal != primary.appraisal || f.Notice != primary.Notice {
			t.Fatal("primary lost", f)
		}
	}
	w.Rows = w.Rows[:1]
	w.Groups = "NO_ROLLS"
	it.Advanced = false
	if c := r.merge(it, view.card(it, "", ""), true); c.Price != "3 D" || !strings.Contains(c.Note, "F8") || !strings.Contains(c.Detail, "未取得擲值") {
		t.Fatal(c)
	}
}

func TestWayJoinCurrencies(t *testing.T) {
	e := wayFixture(t)
	it, _ := parseItem(waySupport)
	q, _ := e.wayInput(it)
	w := wayQuote{Kind: q.Kind, Base: q.Base, ExPerDiv: 400, Hour: time.Now().Truncate(time.Hour).Unix(), Volume: 5, Rows: []wayRow{{Ex: 16}}}
	original := Card{Source: "通貨交易所", Title: "測試", Price: "0.004 D", unitD: .004, subtotalD: .004}
	r := wayResult{req: q, quote: &w}
	c := r.merge(it, original, true)
	if !c.Notice || c.way == nil || !c.way.diverged || c.way.primary || c.Price != original.Price || c.way.price() != "0.04 D  ≈  16 E" || !strings.Contains(c.Reference, "需複核") {
		t.Fatal(c)
	}
	w.Rows[0].Ex = 2
	if c = r.merge(it, original, true); c != original {
		t.Fatal("similar quote obscured primary", c)
	}
	it.Stack = 75
	it.Name = "崇高石"
	w.Rows[0].Ex = 1
	c = r.merge(it, hint(it, "沒有交易所報價", ""), true)
	if !c.Notice || c.way == nil || !c.way.primary || c.Price != "0.1875 D  ≈  75 E" || c.subtotalD != 0 || !strings.Contains(c.Title, "75") || !strings.Contains(c.way.lines[0].label, "每個") {
		t.Fatal(c)
	}
}

func TestWayParallelAndRareGate(t *testing.T) {
	e := wayFixture(t)
	it, q, w := waySample(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan Card, 1)
	delivered := make(chan struct{})
	// Force the official result to arrive AFTER the reference was painted.
	go func() {
		done <- e.withWay(ctx, it, q, func(report func(Card)) Card {
			report(pending(it))
			select {
			case <-delivered:
			case <-ctx.Done():
			}
			return Card{Title: "official", Price: "5 C", appraisal: &appraisalView{SelectedRequestID: "winner"}}
		}, func(stage Card) {
			if stage.way != nil && stage.way.primary {
				select {
				case <-delivered:
				default:
					close(delivered)
				}
			}
		})
	}()
	var req wayRequest
	for {
		b, err := os.ReadFile(filepath.Join(e.Dir, "way-query.json"))
		if err == nil && json.Unmarshal(b, &req) == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("missing way request")
		}
		time.Sleep(5 * time.Millisecond)
	}
	b, _ := json.Marshal(map[string]any{"id": req.ID, "league": req.League, "at": req.At, "way": w})
	tmp := filepath.Join(e.Dir, "answer.tmp")
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(e.Dir, "way-offer-"+req.ID+".json")); err != nil {
		t.Fatal(err)
	}
	c := <-done
	if ctx.Err() != nil || c.Price != "5 C" || c.way == nil || c.way.primary {
		t.Fatal("incorrect final price", c)
	}
	for _, rarity := range []string{"rare", "magic"} {
		it.Rarity = rarity
		result := e.withWay(ctx, it, wayRequest{Kind: "base"}, func(func(Card)) Card { return Card{Price: "4 C"} }, func(Card) { t.Fatal("rare reference requested despite valid quote") })
		if result.Price != "4 C" || result.way != nil || ctx.Err() != nil {
			t.Fatal(result)
		}
	}
}

func TestWayNoCrossingQualityTiersOrSocketVersions(t *testing.T) {
	e := wayFixture(t)
	for _, tc := range []struct {
		quality      string
		first, floor float64
	}{
		{"24", 24, 24}, {"26", 26, 24}, {"27", 27, 27}, {"30", 30, 27},
	} {
		it, _ := parseItem(wayBase + "品質: +" + tc.quality + "%")
		steps := e.plan(it)
		if len(steps) < 1 || len(steps) > 2 || len(steps[0].request.Filters) != 2 || steps[0].request.Filters[1].Min != tc.first || steps[len(steps)-1].request.Filters[1] != (Filter{"quality", tc.floor}) {
			t.Fatal("weakened exceptional base", steps)
		}
	}
	it, _ := parseItem(wayBase + "插槽: S S")
	saved := Card{CachedFrom: "legacy", Price: "2 E"}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	c := e.primaryPrice(ctx, it, saved, true, func(Card) {})
	if ctx.Err() != nil || !c.Notice || c.CachedFrom != "" || !strings.Contains(c.Reference, "未核對卓越") || !strings.Contains(c.Price, "插槽") {
		t.Fatal(c)
	}
	sockets := 2
	q := wayRequest{Kind: "base", Base: "Blacksteel Gauntlets", Variant: "socket", Sockets: &sockets, Level: 80}
	day := time.Now().UTC().Format(time.DateOnly)
	w := wayQuote{Kind: "base", Base: q.Base, Variant: q.Variant, Band: "80", Day: day, ExPerDiv: 350, Fetched: time.Now().Unix(), Rows: []wayRow{{255, 15, 225, 280, day, day, nil}}}
	if !w.valid(q, time.Now()) {
		t.Fatal("expected exact level band")
	}
	final := wayResult{req: q, quote: &w}.merge(it, c, true)
	if final.Price != "255 E" || !final.Notice || !strings.Contains(final.Detail, "共 2 孔") {
		t.Fatal(final)
	}
	w.Band = "81"
	if w.valid(q, time.Now()) {
		t.Fatal("mismatched level band")
	}
}

func TestWaySpecialSkillAndOCRScope(t *testing.T) {
	e := wayFixture(t)
	gem := Item{Class: "輔助寶石", Rarity: "gem", Name: "菈妲的強襲", Base: "菈妲的強襲", Stack: 1, location: "recipe", visibleStats: []string{"輔助"}}
	if q, ok := e.wayInput(gem); !ok || q.Kind != "lineage" {
		t.Fatal("unlevelled recipe")
	}
	gem.Metrics = map[string]float64{"gemLevel": 18}
	if _, ok := e.wayInput(gem); ok {
		t.Fatal("specific level widened")
	}
	it, q, w := waySample(t)
	q.Name = "Prism of Belief"
	w.Name = q.Name
	w.Rows = w.Rows[:1]
	w.Groups = "NO_GROUP"
	c := wayResult{req: q, quote: &w}.merge(it, hint(it, "無掛單", ""), true)
	if !c.Notice || !strings.Contains(c.way.lines[0].label, "未比對技能") || !strings.Contains(c.Note, "技能會影響價格") {
		t.Fatal(c)
	}
	orig := hint(it, "交易查詢暫時限流", "")
	err := wayResult{req: q, code: "STALE"}.merge(it, orig, true)
	if err.Price != orig.Price || !strings.Contains(err.Reference, "過期") || !err.Notice {
		t.Fatal(err)
	}
}

func TestWayCancelledWhileWaitingForSecondary(t *testing.T) {
	e := wayFixture(t)
	it, q, _ := waySample(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := e.withWay(ctx, it, q, func(func(Card)) Card { return Card{Source: "同類掛價", Price: "5 C"} }, func(stage Card) { cancel() })
	if result != (Card{}) {
		t.Fatalf("published after cancel: %+v", result)
	}
	if names, _ := filepath.Glob(filepath.Join(e.Dir, "way-*")); len(names) > 0 {
		t.Fatal("late sidecar files", names)
	}
}
