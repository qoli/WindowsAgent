package main

import (
	"errors"
	"regexp"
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
		if !number.MatchString(s) {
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

func (m memoryItem) parse(index modifierIndex) (Item, bool) {
	if m.Rarity == "currency" {
		return Item{Class: "可堆疊通貨", Name: m.Name, Base: m.Base, Rarity: m.Rarity, Stack: m.Stack, Corrupted: m.Corrupted, location: m.Surface}, true
	}
	lines := []string{"物品種類: 裝備", "稀有度: " + m.Rarity, m.Name}
	if m.Rarity == "rare" || m.Rarity == "unique" {
		lines = append(lines, m.Base)
	}
	lines = append(lines, "--------")
	it, ok := parseWithIndex(strings.Join(append(lines, m.Stats...), "\n"), index)
	if !ok || it.Stack != 1 || it.Advanced || it.Unidentified {
		return Item{}, false
	}
	it.Base, it.Corrupted = m.Base, m.Corrupted
	it.visibleStats = m.Stats
	it.location = m.Surface
	return it, true
}
