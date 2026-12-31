package main

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Keep only isolated numerical modifiers, never a raw clipboard payload.
// Names and seller notes must never become ranking inputs or stat IDs.
type Item struct {
	way                               wayTraits
	wombgift                          *wombgiftSpec
	trial                             *trialSpec
	affixes                           []appraisalLine
	missingSource                     bool
	noCopyKey                         bool
	itemKey, location                 string
	visibleStats                      []string
	jewel                             []jewelMod
	trace                             priceTrace
	Class, Rarity, Name, Base         string
	Stack                             int
	Corrupted, Unidentified, Advanced bool
	Metrics                           map[string]float64
}

var rarities = map[string]string{
	"中":  "normal", // The Traditional Chinese 1.0 client exports white gear with this literal value.
	"稀有": "rare", "魔法": "magic", "普通": "normal", "一般": "normal", "傳奇": "unique", "通貨": "currency", "貨幣": "currency", "寶石": "gem", "命運卡": "card", "任務": "quest",
	"rare": "rare", "magic": "magic", "normal": "normal", "unique": "unique", "currency": "currency", "gem": "gem", "divination card": "card", "quest": "quest",
}

func key(s string) string {
	s = norm.NFKC.String(s)
	return strings.ToLower(strings.Join(strings.Fields(s), ""))
}
func value(text string, keys ...string) string {
	left, right, ok := strings.Cut(text, ":")
	if ok {
		for _, k := range keys {
			if strings.EqualFold(strings.TrimSpace(left), k) {
				return strings.TrimSpace(right)
			}
		}
	}
	return ""
}

var (
	stackRE     = regexp.MustCompile("^([0-9,]+)\\s*/\\s*([0-9,]+)$")
	uncutRE     = regexp.MustCompile("^(?:未切割的(?:技能|精魂|輔助)寶石\\(等級[1-9][0-9]?\\)|uncut(?:skill|spirit|support)gem\\(level[1-9][0-9]?\\))$")
	number      = regexp.MustCompile("[0-9]+(?:\\.[0-9]+)?")
	ranges      = regexp.MustCompile("\\([+\\-]?[0-9.]+-[+\\-]?[0-9.]+\\)")
	damageRange = regexp.MustCompile("([0-9,]+)\\s*(?:到|至|to|-)\\s*([0-9,]+)")
	plusLife    = regexp.MustCompile("(?i)^\\+([0-9]+)(?:最大生命|tomaximumlife)$")
	attribute   = regexp.MustCompile("(?i)^\\+([0-9]+)(?:點|to)(力量|敏捷|智慧|strength|dexterity|intelligence)$")
	resist      = regexp.MustCompile("(?i)^\\+([0-9]+)%(?:火焰抗性|冰冷抗性|閃電抗性|to(?:cold|lightning|fire)resistance)$")
	allResist   = regexp.MustCompile("(?i)^\\+([0-9]+)%(?:全元素抗性|全部元素抗性|所有元素抗性|toallelementalresistances)$")
	speed       = regexp.MustCompile("(?i)^(?:增加)?([0-9]+)%(?:移動速度|increasedmovementspeed)$")
)

func dec(s string) float64 {
	v, e := strconv.ParseFloat(strings.ReplaceAll(s, ",", ""), 64)
	if e != nil || v > 1e7 || v < 0 {
		return 0
	}
	return v
}
func first(s string) float64 { return dec(number.FindString(strings.ReplaceAll(s, ",", ""))) }

// The bool means "this field was present", even for an empty or malformed
// field. A second occurrence must not repair or override the first one.
func itemLevel(s string) (int, bool) {
	label, text, found := strings.Cut(s, ":")
	label = strings.TrimSpace(label)
	if !found || (label != "物品等級" && !strings.EqualFold(label, "Item Level")) {
		return 0, false
	}
	text = strings.TrimSpace(text)
	n, err := strconv.Atoi(text)
	if err != nil || n < 1 || n > 100 || strconv.Itoa(n) != text {
		return 0, true
	}
	return n, true
}

func parseItem(text string) (Item, bool) {
	return parseWithIndex(text, nil)
}

func parseWithIndex(text string, index modifierIndex) (Item, bool) {
	var none Item
	if len(text) > 65536 || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return none, false
	}
	text = strings.ReplaceAll(text, "\r", "")
	lines := strings.Split(strings.TrimSpace(strings.TrimPrefix(text, "\ufeff")), "\n")
	if len(lines) < 4 || len(lines) > 600 {
		return none, false
	}
	for i, l := range lines {
		lines[i] = strings.TrimSpace(norm.NFKC.String(l))
	}
	it := Item{Class: value(lines[0], "物品種類", "物品類別", "Item Class"), Rarity: rarities[strings.ToLower(value(lines[1], "稀有度", "Rarity"))], Stack: 1, Metrics: map[string]float64{}}
	if it.Class == "" || it.Rarity == "" || len(it.Class) > 120 {
		return none, false
	}
	idx := 2
	// Unusable weapons have a warning section before the name.
	if len(lines) > 5 && (strings.HasPrefix(lines[2], "你無法使用") || strings.HasPrefix(lines[2], "You cannot use")) && lines[3] == "--------" {
		idx = 4
	}
	names := []string{}
	for idx < len(lines) && lines[idx] != "--------" {
		l := lines[idx]
		if len(names) >= 2 || l == "" || len(l) > 220 || strings.ContainsAny(l, "\t{}<>") {
			return none, false
		}
		names = append(names, l)
		idx++
	}
	if idx == len(lines) || len(names) == 0 {
		return none, false
	}
	it.Name, it.Base = names[0], names[len(names)-1]
	if it.Rarity == "currency" && len(names) == 1 && isWombgift(it) {
		it.wombgift = readWombgift(lines[idx+1:])
		if it.wombgift != nil {
			it.Metrics["hiveblood"] = float64(it.wombgift.Hiveblood)
		}
	}
	if it.Rarity == "currency" && len(names) == 1 && isTrial(it) {
		it.trial = readTrial(lines[idx+1:])
		if it.trial != nil {
			it.Metrics["areaLevel"] = float64(it.trial.AreaLevel)
			it.Metrics["trials"] = float64(it.trial.Count)
		}
	}
	if it.Rarity == "gem" && len(names) == 1 && uncutRE.MatchString(key(it.Name)) {
		it.Rarity = "currency"
	}
	if it.Rarity == "normal" && len(names) == 1 {
		for _, prefix := range []string{"精良的 ", "卓越 ", "Superior ", "Exceptional "} {
			if base, ok := strings.CutPrefix(it.Base, prefix); ok && strings.TrimSpace(base) != "" {
				it.way.exceptional = prefix == "卓越 " || prefix == "Exceptional "
				it.Base = strings.TrimSpace(base)
				break
			}
		}
	}
	var dmg, physical, elemental, aps float64
	levelSeen := false
	for _, s := range lines[idx+1:] {
		if itemNote(s) {
			break
		}
		if n, present := itemLevel(s); present {
			if levelSeen {
				delete(it.Metrics, "ilvl")
			} else if n > 0 {
				it.Metrics["ilvl"] = float64(n)
			}
			levelSeen = true
			continue
		}
		if s == "已汙染" || s == "已污染" || s == "腐化" || s == "已腐化" || s == "Corrupted" {
			it.Corrupted = true
		}
		if s == "未鑑定" || s == "Unidentified" {
			it.Unidentified = true
		}
		if strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}") {
			it.Advanced = true
		}
		if s == "" || s[0] == '{' {
			continue
		}
		if st := value(s, "堆疊數量", "堆疊大小", "堆疊", "Stack Size"); st != "" {
			m := stackRE.FindStringSubmatch(st)
			// A currency stash can exceed the normal inventory stack limit.
			// Only the numerator is the selected quantity (e.g. 31 / 20).
			if m == nil || dec(m[1]) < 1 || dec(m[1]) > 1000000 || dec(m[2]) < 1 ||
				(it.Rarity != "currency" && dec(m[1]) > dec(m[2])) {
				return none, false
			}
			it.Stack = int(dec(m[1]))
		}
		if d := value(s, "物理傷害", "元素傷害", "火焰傷害", "冰冷傷害", "閃電傷害", "混沌傷害", "Physical Damage", "Elemental Damage", "Fire Damage", "Cold Damage", "Lightning Damage", "Chaos Damage"); d != "" {
			for _, m := range damageRange.FindAllStringSubmatch(d, 4) {
				average := (dec(m[1]) + dec(m[2])) / 2
				dmg += average
				switch {
				case value(s, "物理傷害", "Physical Damage") != "":
					physical += average
				case value(s, "混沌傷害", "Chaos Damage") == "":
					elemental += average
				}
			}
		}
		if a := value(s, "每秒攻擊次數", "Attacks per Second"); a != "" {
			aps = first(a)
		}
		for name, labels := range metricLabels {
			if v := first(value(s, labels...)); v > 0 {
				it.Metrics[name] = v
			}
		}
		compact := key(ranges.ReplaceAllString(s, ""))
		if m := plusLife.FindStringSubmatch(compact); m != nil {
			it.Metrics["life"] += dec(m[1])
		}
		if m := attribute.FindStringSubmatch(compact); m != nil {
			name := map[string]string{"力量": "str", "智慧": "int", "敏捷": "dex", "strength": "str", "intelligence": "int", "dexterity": "dex"}[m[2]]
			it.Metrics[name] += dec(m[1])
		}
		if m := resist.FindStringSubmatch(compact); m != nil {
			it.Metrics["res"] += dec(m[1])
		}
		if m := allResist.FindStringSubmatch(compact); m != nil {
			it.Metrics["res"] += 3 * dec(m[1])
		}
		if m := speed.FindStringSubmatch(compact); m != nil {
			it.Metrics["ms"] = dec(m[1])
		}
	}
	if dmg > 0 && aps > 0 {
		for k, n := range map[string]float64{"dps": dmg * aps, "pdps": physical * aps, "edps": elemental * aps, "aps": aps} {
			if n > 0 {
				it.Metrics[k] = math.Round(n*1000) / 1000
			}
		}
	}
	if index != nil && appraisalRarity(it) {
		projection := index
		if (it.Class == "生命藥劑" || it.Class == "魔力藥劑" || it.Class == "護符") && it.Rarity != "unique" {
			// A charm can show its intrinsic resistance like a gear affix.
			// Keep only actual flask and charm rolls for this lookup.
			projection = flaskTemplates
		}
		it.affixes, it.missingSource = projection.project(lines[idx+1:], it.Advanced)
	}
	it.readWayTraits(lines[idx+1:], index)
	return it, true
}

func itemNote(s string) bool {
	label, _, sep := strings.Cut(s, ":")
	return strings.HasPrefix(s, "~") || sep && (label == "備註" || label == "註記" || strings.EqualFold(label, "Note"))
}

var metricLabels = map[string][]string{
	"quality": {"品質", "Quality"},
	"crit":    {"暴擊率", "暴擊機率", "Critical Hit Chance", "Critical Strike Chance"},
	"ar":      {"護甲", "護甲值", "Armour"}, "ev": {"閃避值", "Evasion Rating"}, "es": {"能量護盾", "Energy Shield"}, "spirit": {"精魂", "Spirit"},
}

type Base struct {
	TW    string
	EN    string
	Group string
}
type Catalog []Base

var waystoneType = regexp.MustCompile(`^Waystone \(Tier ([1-9]|1[0-6])\)$`)

func tierReference(rarity, base string) bool {
	return (rarity == "magic" || rarity == "rare") && waystoneType.MatchString(base)
}

func visibleComparison(it Item, b Base) bool {
	if b.Group == "map" {
		return tierReference(it.Rarity, b.EN)
	}
	return len(filters(it, b)) > 0 || smartGroup(b.Group) && len(it.affixes) > 0
}

func (c Catalog) Resolve(it Item) (Base, bool) {
	b := key(it.Base)
	var winner Base
	best := 0
	ambiguous := false
	for _, v := range c {
		for _, name := range []string{v.TW, v.EN} {
			n := key(name)
			if n == "" {
				continue
			}
			exact := n == b
			if !exact && (it.Rarity != "magic" || !strings.Contains(b, n)) {
				continue
			}
			size := utf8.RuneCountInString(n)
			if exact {
				size += 500
			}
			if size > best {
				winner = v
				best = size
				ambiguous = false
			} else if size == best && winner.EN != v.EN {
				ambiguous = true
			}
		}
	}
	return winner, best > 0 && !ambiguous
}

type Filter struct {
	Key string  `json:"key"`
	Min float64 `json:"min"`
}

var labels = map[string]string{"ilvl": "物等", "quality": "品質", "life": "生命", "res": "元素抗", "dps": "DPS", "ar": "護甲", "ev": "閃避", "es": "能盾", "crit": "暴擊", "ms": "跑速", "spirit": "精魂", "str": "力量", "int": "智慧", "dex": "敏捷"}

func filters(it Item, base Base) []Filter {
	var f []Filter
	if base.Group == "map" {
		return f
	}
	if it.Unidentified || it.Rarity == "normal" {
		for _, k := range []string{"ilvl", "quality"} {
			if n := int(it.Metrics[k]); n > 0 && n <= 100 {
				f = append(f, Filter{k, float64(n)})
			}
		}
		return f
	}
	priority := []string{"dps", "ms", "life", "res", "spirit", "es", "ar", "ev", "crit", "dex", "str", "int"}
	if base.Group == "weapon" && it.Metrics["dps"] > 0 {
		priority = []string{"dps", "crit", "spirit"}
	}
	if base.Group == "jewel" {
		for _, mod := range it.jewel {
			priority = append(priority, mod.Key)
		}
	}
	for _, k := range priority {
		n := int(math.Floor(it.Metrics[k] * .85))
		if n < 1 || n > 50000 || k == "crit" && it.Metrics[k] < 8 {
			continue
		}
		f = append(f, Filter{k, float64(n)})
		if len(f) == 3 {
			break
		}
	}
	return f
}
func criteria(it Item, base Base, f []Filter) string {
	r := map[string]string{"rare": "稀有", "magic": "魔法", "normal": "普通"}[it.Rarity]
	p := []string{r + " · " + base.TW}
	if it.Corrupted {
		p = append(p, "已汙染")
	}
	if it.Unidentified {
		p = append(p, "未鑑定")
	}
	if len(f) == 0 {
		if tierReference(it.Rarity, base.EN) {
			return strings.Join(append(p, "同階參考"), "  ·  ")
		}
		p = append(p, "僅比對基底")
	}
	for _, v := range f {
		unit := ""
		if v.Key == "crit" || v.Key == "ms" || v.Key == "res" || v.Key == "quality" || jewelKey.MatchString(v.Key) {
			unit = "%"
		}
		p = append(p, fmt.Sprintf("%s ≥ %g%s", it.metricLabel(v.Key), v.Min, unit))
	}
	return strings.Join(p, "  ")
}
func (i Item) title() string {
	if i.Rarity == "gem" && i.Metrics["gemLevel"] > 0 {
		return fmt.Sprintf("%s  ·  等級 %d", i.Name, int(i.Metrics["gemLevel"]))
	}
	if i.Base == i.Name || i.Rarity == "normal" && strings.HasSuffix(i.Name, " "+i.Base) ||
		i.Rarity == "magic" && i.Base != "" && strings.Contains(key(i.Name), key(i.Base)) {
		return i.Name
	}
	return i.Name + "  ·  " + i.Base
}
func fmtNum(n float64) string {
	if n == 0 {
		return "0"
	}
	precision := 2
	if n < 0.1 {
		precision = 4
	}
	if n < 0.001 {
		precision = 6
	}
	if n < .000001 {
		return "<0.000001"
	}
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(n, 'f', precision, 64), "0"), ".")
}
func summarize(xs []Offer) []string {
	var order, parts []string
	groups := map[string][]float64{}
	for _, x := range xs {
		if len(groups[x.Currency]) == 0 {
			order = append(order, x.Currency)
		}
		groups[x.Currency] = append(groups[x.Currency], x.Amount)
	}
	for _, currency := range order {
		amounts := groups[currency]
		sort.Float64s(amounts)
		s := fmtNum(amounts[0])
		if amounts[len(amounts)-1] != amounts[0] {
			s += "–" + fmtNum(amounts[len(amounts)-1])
		}
		if currency == "chaos" {
			s += " C"
		} else {
			s += " " + currencyName(currency)
		}
		if len(amounts) > 1 {
			s += fmt.Sprintf(" (%d筆)", len(amounts))
		}
		parts = append(parts, s)
	}
	return parts
}
