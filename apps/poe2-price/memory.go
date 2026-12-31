package main

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/qoli/WindowsAgent/apps/poe2-price/internal/itemtip"
	"golang.org/x/text/unicode/norm"
)

// Only export the selected card's item fields. A rendered tooltip contains
// game markup, flavour text and control hints, not an advanced item copy.
type memoryItem struct {
	Surface   string   `json:"surface"`
	Rarity    string   `json:"rarity"`
	Name      string   `json:"name"`
	Base      string   `json:"base"`
	Corrupted bool     `json:"corrupted"`
	Stack     int      `json:"stack"`
	Stats     []string `json:"stats"`
}

var (
	currentCharges  = regexp.MustCompile(`^目前有\s*[0-9]+\s*充能次數$`)
	gameLink        = regexp.MustCompile(`\[[^|\[\]\r\n]{1,96}\|([^|\[\]\r\n]{1,96})\]`)
	gameValue       = regexp.MustCompile(`<[a-zA-Z0-9_]{1,32}>\{([^{}\r\n]*)\}`)
	badPresentation = errors.New("unsupported item presentation")
)

func displayLine(s string) string {
	s = gameLink.ReplaceAllString(s, "$1")
	for i := 0; i < 4 && strings.Contains(s, ">{"); i++ {
		next := gameValue.ReplaceAllString(s, "$1")
		if next == s {
			break
		}
		s = next
	}
	return strings.TrimSpace(norm.NFKC.String(s))
}

func projectPanel(panel itemtip.Panel) (memoryItem, error) {
	var none memoryItem
	if len(panel.Lines) == 0 || len(panel.Lines) > 96 || panel.Surface != "stash" && panel.Surface != "inventory" || panel.Stack <= 0 || panel.Stack > 1000000 {
		return none, badPresentation
	}
	base := displayLine(panel.Base)
	name := displayLine(panel.Lines[0])
	if !titlePattern.MatchString(base) || !titlePattern.MatchString(name) || itemNote(name) || itemNote(base) {
		return none, badPresentation
	}
	// Quest objects can have neither Mods nor Stack. Confirm their typed
	// category on the bound card, never infer it from the name or a missing
	// rarity. A tradeable item can have exactly the same display name.
	if len(panel.Lines) >= 2 && (panel.Lines[1] == "[QuestItem|任務道具]" || panel.Lines[1] == "[QuestItem|Quest Item]") {
		if panel.Rarity != "" || key(name) != key(base) || panel.Stack != 1 {
			return none, badPresentation
		}
		return memoryItem{Surface: panel.Surface, Rarity: "quest", Name: name, Base: base, Stack: 1, Corrupted: panel.Corrupted, Stats: []string{}}, nil
	}
	start := 1
	switch panel.Rarity {
	case "unique", "rare":
		if len(panel.Lines) < 2 || key(displayLine(panel.Lines[1])) != key(base) || key(name) == key(base) {
			return none, badPresentation
		}
		start = 2
	case "magic", "normal":
		if !strings.Contains(key(name), key(base)) {
			return none, badPresentation
		}
	case "currency":
		if key(name) != key(base) {
			return none, badPresentation
		}
	default:
		return none, badPresentation
	}
	if panel.Rarity != "currency" && panel.Stack != 1 {
		return none, badPresentation
	}
	stats := []string{}
	trial, _ := trialBase(name)
	property := panel.Rarity == "currency" && propertyClass(name) != ""
	for _, raw := range panel.Lines[start:] {
		s := displayLine(raw)
		if itemNote(s) || s == "物品備註" || s == "從倉庫中取出" || s == "存放至倉庫" || s == "存放至倉庫中" || strings.HasPrefix(s, "\"") {
			break
		}
		if s == "未鑑定" || s == "Unidentified" {
			return none, badPresentation
		}
		if s == "已汙染" || s == "已污染" || s == "已腐化" || s == "Corrupted" {
			if !panel.Corrupted {
				return none, badPresentation
			}
			continue
		}
		if n, present := itemLevel(s); present && !property {
			// Preserve invalid occurrences as empty fields until duplicate
			// detection. Do not copy arbitrary trailing tooltip text.
			s = "物品等級:"
			if n > 0 {
				s += " " + strconv.Itoa(n)
			}
		} else if property {
			// The card can include the item's own level after the trial
			// block. It must never replace or invalidate the area level.
			if trial != "" && value(s, "物品等級", "Item Level") != "" {
				continue
			}
			if hint := trialHint(s); hint != "" {
				if trial != "Inscribed Ultimatum" || len(stats) >= 32 {
					return none, badPresentation
				}
				stats = append(stats, trialHints[hint])
				continue
			}
			// Normalize only the named, numeric property fields. Descriptive
			// paragraphs and control hints cannot supply ticket properties.
			switch {
			case value(s, "Area Level") != "":
				s = "區域等級: " + value(s, "Area Level")
			case value(s, "Number of Trials") != "":
				s = "試煉數量: " + value(s, "Number of Trials")
			case value(s, "Item Level") != "":
				s = "物品等級: " + value(s, "Item Level")
			case bloodProperty.MatchString(key(s)):
				match := bloodProperty.FindStringSubmatch(key(s))
				s = "需要 " + match[1] + match[2] + " 巢裔之血"
			}
		}
		if s != "物品等級:" && !number.MatchString(s) {
			continue
		}
		if label, _, has := strings.Cut(s, ":"); has {
			switch label {
			case "物理傷害", "元素傷害", "火焰傷害", "冰冷傷害", "閃電傷害", "混沌傷害", "每秒攻擊次數", "暴擊率", "暴擊機率", "品質", "護甲", "護甲值", "閃避值", "能量護盾", "精魂", "物品等級", "區域等級", "試煉數量":
			default:
				continue // requirements, stack syntax, UI prompts and unrelated numbers
			}
		}
		if !statPattern.MatchString(s) {
			return none, badPresentation
		}
		stats = append(stats, s)
		if len(stats) > 32 {
			return none, badPresentation
		}
	}
	return memoryItem{Surface: panel.Surface, Rarity: panel.Rarity, Name: name, Base: base, Corrupted: panel.Corrupted, Stack: panel.Stack, Stats: stats}, nil
}

const memorySource = "memory"
const memoryLabel = "手柄讀取"

func (m memoryItem) digest() string {
	// Same visible data, different acquisition methods never share a quote.
	// Current fill changes on use. Keep it in the observation journal,
	// but do not invalidate the quote for an otherwise identical item.
	stats := make([]string, 0, len(m.Stats))
	for _, s := range m.Stats {
		if !currentCharges.MatchString(s) {
			stats = append(stats, s)
		}
	}
	m.Stats = stats
	sort.Strings(m.Stats)
	raw, _ := json.Marshal(m)
	return visibleDigest(memorySource, m.Rarity, raw)
}

func (m memoryItem) parse(index modifierIndex) (Item, bool) {
	class := "裝備"
	switch m.Rarity {
	case "currency":
		class = propertyClass(m.Name)
		if class == "" {
			class = "可堆疊通貨"
		}
	case "quest":
		class = "任務道具"
	}
	lines := []string{"物品種類: " + class, "稀有度: " + m.Rarity, m.Name}
	if m.Rarity == "rare" || m.Rarity == "unique" {
		lines = append(lines, m.Base)
	}
	lines = append(lines, "--------")
	it, ok := parseWithIndex(strings.Join(append(lines, m.Stats...), "\n"), index)
	if !ok || it.Stack != 1 || it.Advanced || it.Unidentified || it.Rarity != m.Rarity {
		return Item{}, false
	}
	it.Base, it.Corrupted, it.Stack = m.Base, m.Corrupted, m.Stack
	it.visibleStats, it.location = m.Stats, m.Surface
	it.itemKey, it.trace.source = m.digest(), memorySource
	return it, true
}

// Only a validated card may enter the ordinary price pipeline. Known bases
// from the item component need an exact match, never a magic-name substring.
func (e *Engine) memoryObservation(m memoryItem) (Item, bool) {
	it, ok := m.parse(e.templates)
	if !ok {
		return Item{}, false
	}
	switch it.Rarity {
	case "quest":
		return it, true
	case "unique":
		if _, ok := e.variant(it); !ok {
			return Item{}, false
		}
	case "currency":
		if isTrial(it) || isWombgift(it) {
			if !it.visibleProperties(e.Bases, len(m.Stats)) {
				return Item{}, false
			}
		} else if _, ok := e.variant(it); !ok {
			return Item{}, false
		}
	case "magic", "rare", "normal":
		b, ok := e.Bases.Resolve(it)
		if !ok || key(b.TW) != key(it.Base) && key(b.EN) != key(it.Base) {
			return Item{}, false
		}
		if it.Rarity != "normal" {
			if b.Group == "flask" {
				// A verified item with no supported roll gets the planner's
				// no-match notice. Never submit a legacy bare-base estimate.
				it.projectFlask(b, m.Stats)
				return it, e.Config.SmartPricing && e.Config.OfficialMarket && it.affixes != nil
			}
			e.identifyJewel(&it, m.Stats)
			if !visibleComparison(it, b) {
				return Item{}, false
			}
		}
	default:
		return Item{}, false
	}
	return it, true
}

func (e *Engine) memoryMissDetails(m memoryItem, status string, elapsed int64) map[string]any {
	d := map[string]any{"reason": status, "elapsedMs": elapsed}
	if status != "UNSUPPORTED" {
		return d
	}
	d["stage"] = "presentation"
	if m.Rarity == "" {
		return d
	}
	// Only catalog identifiers may be retained on a rejected observation.
	// Never store unvalidated card text, names, numbers or seller notes.
	d["stage"], d["lineCount"] = "recognition", len(m.Stats)
	if b, ok := e.Bases.Resolve(Item{Base: m.Base}); ok && (key(b.TW) == key(m.Base) || key(b.EN) == key(m.Base)) {
		d["catalogBase"], d["group"] = b.EN, b.Group
		if m.Rarity == "currency" && propertyClass(m.Name) != "" {
			d["stage"] = "properties"
		}
	}
	return d
}

func panelStatus(err error) string {
	switch {
	case err == nil:
		return "ITEM"
	case errors.Is(err, context.DeadlineExceeded):
		return "TIMEOUT"
	case errors.Is(err, itemtip.ErrChanged), errors.Is(err, itemtip.ErrFocus), errors.Is(err, context.Canceled):
		return "CHANGED"
	case errors.Is(err, itemtip.ErrLayout):
		return "UNSUPPORTED_LAYOUT"
	case errors.Is(err, itemtip.ErrNoSelection):
		return "NO_SELECTION"
	case errors.Is(err, itemtip.ErrEmpty):
		return "EMPTY_CELL"
	case errors.Is(err, itemtip.ErrNoTip):
		return "NO_TOOLTIP"
	case errors.Is(err, itemtip.ErrAmbiguous):
		return "AMBIGUOUS"
	case errors.Is(err, badPresentation):
		return "UNSUPPORTED"
	default:
		return "UNAVAILABLE"
	}
}

func memoryMiss(reason string, ocr bool) Card {
	msg := "暫時無法讀取物品"
	detail := "請讓物品說明完整顯示，再按 F8"
	switch reason {
	case "EMPTY_CELL":
		msg, detail = "選中了空格", "請移到倉庫或背包物品上"
	case "NO_SELECTION":
		msg = "沒有選中物品"
	case "CHANGED", "AMBIGUOUS":
		msg, detail = "選取位置未穩定", "請停在同一件物品上再按 F8"
	case "NO_TOOLTIP":
		msg = "物品說明尚未顯示"
	case "UNSUPPORTED_LAYOUT":
		msg, detail = "此介面無法直接讀取", "目前支援手柄倉庫和背包"
	case "UNSUPPORTED":
		msg = "無法確認物品資料"
	case "TIMEOUT":
		msg = "讀取物品逾時"
	}
	note := "未送出物品查價"
	if ocr && reason != "EMPTY_CELL" {
		note = "雙擊 F8 可改用畫面辨識"
	}
	return Card{Source: memoryLabel, Title: "F8  讀取物品", Price: msg, Detail: detail, Note: note, Notice: true}
}
