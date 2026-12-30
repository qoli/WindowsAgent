package main

import (
	"regexp"
	"strconv"
	"strings"
)

// Local metadata only. No clipboard text, OCR frame, account, item ID or
// arbitrary search string belongs in a POE2WAY request.
type wayTraits struct {
	exceptional, lineage, unsafe bool
	sockets                      int
	rolls                        []wayRoll
}

type wayRoll struct {
	Kind     string  `json:"kind"`
	Template string  `json:"template"`
	Value    float64 `json:"value"`
	Min      float64 `json:"min"`
	Max      float64 `json:"max"`
}

type wayRequest struct {
	Mode    string     `json:"mode"`
	ID      string     `json:"id"`
	At      int64      `json:"at"`
	League  string     `json:"league"`
	Kind    string     `json:"kind"`
	Base    string     `json:"base"`
	Name    string     `json:"name,omitempty"`
	Variant string     `json:"variant,omitempty"`
	Rolls   *[]wayRoll `json:"rolls,omitempty"`
	Level   int        `json:"level,omitempty"`
	Sockets *int       `json:"sockets,omitempty"`
}

var wayRange = regexp.MustCompile(`^\+?([0-9]{1,5}(?:\.[0-9]{1,3})?)\(([0-9]{1,5}(?:\.[0-9]{1,3})?)-([0-9]{1,5}(?:\.[0-9]{1,3})?)\)$`)
var waySockets = regexp.MustCompile(`^S(?: S){0,5}$`)
var wayQuality = regexp.MustCompile(`^\+?([0-9]{1,2})%(?: \(augmented\))?$`)

func projectWayRoll(text, kind string, index modifierIndex) (wayRoll, bool) {
	var roll wayRoll
	if len(text) > 540 || !modCharacters.MatchString(text) {
		return roll, false
	}
	line := strings.ReplaceAll(text, " ", "")
	tokens := modToken.FindAllString(line, 2)
	if len(tokens) != 1 {
		return roll, false
	}
	n := wayRange.FindStringSubmatch(tokens[0])
	if n == nil {
		return roll, false
	}
	template := strings.Replace(line, tokens[0], "#", 1)
	_, ok := index[template]
	// POE2WAY-only bilingual mappings in way_market.py. The official
	// vocabulary is never extended with IDs or labels from another site.
	if !ok && !(kind == "explicit" && (template == "#最大符文保護" || template == "你受到來自格擋擊中的#%傷害")) {
		return roll, false
	}
	roll = wayRoll{kind, template, dec(n[1]), dec(n[2]), dec(n[3])}
	return roll, roll.Min < roll.Max && roll.Max <= 99999 && roll.Min <= roll.Value && roll.Value <= roll.Max
}

func (it *Item) readWayTraits(body []string, index modifierIndex) {
	w := &it.way
	kind := ""
	levelSeen, qualitySeen := false, false
	for _, s := range body {
		if itemNote(s) {
			break
		}
		switch s {
		case "已聖化", "神聖化", "Sanctified", "雙重汙染", "雙重污染", "Doubly Corrupted", "Mirrored", "已複製":
			w.unsafe = true
		}
		if it.Rarity == "gem" {
			// Require an actual support tag. A level requirement is not
			// a gem level. Items with a specific level retain exact lookup.
			if strings.HasPrefix(s, "輔助,") || strings.HasPrefix(s, "Support,") {
				for _, tag := range strings.Split(s, ",") {
					if t := strings.TrimSpace(tag); t == "族裔" || t == "Lineage" {
						w.lineage = true
					}
				}
			}
			if value(s, "等級", "Level", "寶石等級", "Gem Level") != "" {
				w.unsafe = true
			}
		}
		if it.Rarity == "normal" || it.Rarity == "magic" || it.Rarity == "rare" {
			if v := value(s, "插槽", "Sockets"); v != "" {
				if w.sockets != 0 || !waySockets.MatchString(v) {
					w.unsafe = true
				}
				w.sockets = len(strings.Fields(v))
			}
			if v := value(s, "物品等級", "Item Level"); v != "" {
				if levelSeen || v != strconv.Itoa(int(it.Metrics["ilvl"])) {
					w.unsafe = true
				}
				levelSeen = true
			}
			if v := value(s, "品質", "Quality"); v != "" {
				if qualitySeen || !wayQuality.MatchString(v) {
					w.unsafe = true
				}
				qualitySeen = true
			}
		}
		if it.Rarity != "unique" || !it.Advanced {
			continue
		}
		if s == "--------" || strings.HasPrefix(s, "{") {
			kind = ""
			if m := modSection.FindStringSubmatch(s); m != nil && strings.HasSuffix(s, "}") {
				switch m[1] {
				case "傳奇詞綴":
					kind = "explicit"
				case "固定詞綴":
					kind = "implicit"
				}
			}
			continue
		}
		if kind != "" {
			if roll, ok := projectWayRoll(s, kind, index); ok {
				if len(w.rolls) == 32 {
					w.rolls = nil
					return
				}
				w.rolls = append(w.rolls, roll)
			}
		}
	}
}

func (it Item) lineageSupport() bool {
	// A double-confirmed, unlevelled support recipe has no tag row.
	// Require the exact dictionary and market category joins on both sites.
	recipe := it.location == "recipe" && len(it.visibleStats) == 1 && it.visibleStats[0] == "輔助"
	return it.Rarity == "gem" && (it.way.lineage || recipe) && !it.way.unsafe && (it.Class == "輔助寶石" || it.Class == "Support Gems") &&
		!it.Unidentified && !it.Corrupted && it.Stack == 1 && it.Metrics["gemLevel"] == 0 && it.Metrics["quality"] == 0 && it.Name == it.Base
}

func qualityFloor(n int) int {
	switch {
	case n >= 27 && n <= 30:
		return 27
	case n >= 24 && n < 27:
		return 24
	default:
		return 0
	}
}

func (e *Engine) wayInput(it Item) (wayRequest, bool) {
	var none wayRequest
	if !e.Config.POE2Way || it.Unidentified || it.way.unsafe || it.Stack < 1 || it.Stack > 1 && it.Rarity != "currency" {
		return none, false
	}
	q := wayRequest{Mode: "poe2way", League: e.Config.League}
	switch it.Rarity {
	case "unique":
		v, ok := e.variant(it)
		if !ok || v.NameEN == "" || v.BaseEN == "" {
			return none, false
		}
		q.Kind, q.Base, q.Name, q.Variant = "unique", v.BaseEN, v.NameEN, "standard"
		if it.Corrupted {
			q.Variant = "corrupted"
		}
		rolls := append([]wayRoll{}, it.way.rolls...)
		q.Rolls = &rolls
	case "rare", "magic", "normal":
		b, ok := e.Bases.Resolve(it)
		level, quality := it.Metrics["ilvl"], it.Metrics["quality"]
		if !ok || b.EN == "" || it.Corrupted || (b.Group != "weapon" && b.Group != "armour" && b.Group != "accessory" && b.Group != "flask") ||
			level < 1 || level > 100 || level != float64(int(level)) || quality != float64(int(quality)) || quality < 0 || quality > 30 {
			return none, false
		}
		q.Kind, q.Base, q.Level, q.Sockets = "base", b.EN, int(level), new(int)
		floor := qualityFloor(int(quality))
		switch {
		case it.Rarity == "normal" && floor != 0:
			q.Variant = "q" + strconv.Itoa(floor)
		case quality > 20:
			return none, false
		case it.way.exceptional:
			if it.Rarity != "normal" || it.way.sockets == 0 {
				return none, false
			}
			q.Variant = "socket"
			*q.Sockets = it.way.sockets
		default:
			q.Variant = "normal"
		}
	case "currency", "gem":
		if it.Corrupted || isWombgift(it) || isTrial(it) || it.Name != it.Base {
			return none, false
		}
		v, ok := e.variant(it)
		if !ok || v.BaseEN == "" || v.NameEN != "" {
			return none, false
		}
		q.Kind, q.Base = "exchange", v.BaseEN
		if it.Rarity == "gem" {
			if !it.lineageSupport() {
				return none, false
			}
			q.Kind = "lineage"
		}
	default:
		return none, false
	}
	return q, true
}
