package main

import (
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// The bridge receives a projection of a single item. It matches the projected
// lines against its own bilingual stat index before applying slot weights.
// The price journal is the only destination for the complete game copy.
type appraisalLine struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type appraisalRequest struct {
	Strategy  string             `json:"strategy"`
	Impact    bool               `json:"impact,omitempty"`
	Mode      string             `json:"mode"`
	ID        string             `json:"id"`
	At        int64              `json:"at"`
	League    string             `json:"league"`
	Source    string             `json:"source"`
	Base      string             `json:"base"`
	Rarity    string             `json:"rarity"`
	Name      string             `json:"name,omitempty"`
	Corrupted bool               `json:"corrupted"`
	Advanced  bool               `json:"advanced"`
	Lines     []appraisalLine    `json:"lines"`
	Metrics   map[string]float64 `json:"metrics"`
}

func appraisalRarity(it Item) bool {
	return !it.Unidentified && (it.Rarity == "rare" || it.Rarity == "magic" || it.Rarity == "unique")
}

func smartGroup(group string) bool {
	switch group {
	case "weapon", "armour", "accessory", "jewel", "flask":
		return true
	}
	return false
}

// A known out-of-scope group retains its original lookup. A missing or
// ambiguous identity is an error, never permission to price a naked base.
func (e *Engine) smartTarget(it Item) (Request, bool) {
	if !e.Config.SmartPricing || !e.Config.OfficialMarket || !appraisalRarity(it) {
		return Request{}, false
	}
	base, ok := e.Bases.Resolve(it)
	if !ok || base.EN == "" {
		return Request{}, true
	}
	// Named flasks retain the exact unique version lookup. Ordinary
	// flask and charm rolls use their own pool on the bridge.
	if base.Group == "map" || base.Group == "sanctum" || (base.Group == "flask" && it.Rarity == "unique") {
		return Request{}, false
	}
	if !smartGroup(base.Group) || it.Stack > 1 {
		return Request{}, true
	}
	q := Request{League: e.Config.League, Base: base.EN, Rarity: it.Rarity, Corrupted: it.Corrupted}
	if it.Rarity == "unique" {
		v, found := e.variant(it)
		if !found || v.NameEN == "" || v.BaseEN != base.EN {
			return Request{}, true
		}
		q.Name = v.NameEN
	}
	return q, true
}

var (
	modSection         = regexp.MustCompile(`^\{\s*(前綴|後綴|傳奇詞綴|固定詞綴|符文詞綴|已工藝\s*(?:前綴|後綴)|已破裂\s*(?:前綴|後綴)|已褻瀆\s*(?:前綴|後綴)|[污汙]染附魔)(?:[\s("—}]|$)`)
	modSuffix          = regexp.MustCompile(`\s*\((rune|crafted|fractured|desecrated|enchant)\)$`)
	modCharacters      = regexp.MustCompile(`^[\p{Han}0-9 +%.,()\-]+$`)
	modToken           = regexp.MustCompile(`\+?[0-9]{1,5}(?:\.[0-9]{1,3})?(?:\([0-9.]+-[0-9.]+\))?`)
	templateCharacters = regexp.MustCompile(`^[\x{3400}-\x{9fff}#%,.]+$`)
)

// Windows only needs the keys. The Mac independently resolves local/global
// stat IDs and validates roll ranges using the same prepared dictionary.
type modifierIndex map[string]struct{}

func loadModifierIndex(dir string) (modifierIndex, error) {
	raw, err := boundedRead(filepath.Join(dir, "appraisal.json"), 2<<20)
	var file struct {
		Revision  string
		Modifiers modifierIndex
		Sources   map[string]modifierIndex
	}
	if err != nil || json.Unmarshal(raw, &file) != nil || file.Revision != "7df7e0d468a8b220b6aaeb7d6af0507bb4c1290d" || len(file.Modifiers) == 0 {
		return nil, errors.New("check appraisal.json revision or templates")
	}
	domains := []string{"", "crafted", "fractured", "rune", "desecrated", "enchant"}
	if len(file.Sources) != len(domains)-1 {
		return nil, errors.New("missing appraisal source dictionaries")
	}
	index := modifierIndex{}
	for _, source := range domains {
		entries, prefix := file.Modifiers, ""
		if source != "" {
			entries, prefix = file.Sources[source], source+"/"
			if len(entries) == 0 {
				return nil, errors.New("empty appraisal source dictionary")
			}
		}
		for template := range entries {
			n := strings.Count(template, "#")
			size := utf8.RuneCountInString(template)
			if n < 1 || n > 2 || size < 2 || size > 48 || !templateCharacters.MatchString(template) {
				return nil, errors.New("invalid appraisal template")
			}
			index[prefix+template] = struct{}{}
		}
	}
	return index, nil
}

func (index modifierIndex) accepts(line string) bool {
	return index.acceptsSource("plain", line)
}

func (index modifierIndex) acceptsSource(kind, line string) bool {
	prefix := ""
	if specialSource(kind) {
		prefix = kind + "/"
		line = strings.ReplaceAll(line, "、", ",")
	}
	if utf8.RuneCountInString(line) > 180 || !modCharacters.MatchString(line) {
		return false
	}
	template := modToken.ReplaceAllString(strings.ReplaceAll(line, " ", ""), "#")
	_, ok := index[prefix+template]
	return ok
}

func specialSource(kind string) bool {
	return kind == "crafted" || kind == "fractured" || kind == "rune" || kind == "desecrated" || kind == "enchant"
}

// parseItem has already stripped the header/name and normalized punctuation.
// A section marker is valid only until the next marker or section separator.
// Unmarked input (including OCR) cannot assert a stat's explicit provenance.
func (index modifierIndex) numericAffixes(body []string, advanced bool) []appraisalLine {
	lines, _ := index.project(body, advanced)
	return lines
}

func (index modifierIndex) project(body []string, advanced bool) ([]appraisalLine, bool) {
	incomplete := false
	lines := make([]appraisalLine, 0, 6)
	kind := "plain"
	if advanced {
		kind = ""
	}
	for _, s := range body {
		if s == "--------" {
			if advanced {
				kind = ""
			}
			continue
		}
		if strings.HasPrefix(s, "{") {
			kind = ""
			if m := modSection.FindStringSubmatch(s); advanced && strings.HasSuffix(s, "}") && m != nil {
				switch {
				case m[1] == "固定詞綴":
					kind = "implicit"
				case m[1] == "符文詞綴":
					kind = "rune"
				case strings.HasPrefix(m[1], "已工藝"):
					kind = "crafted"
				case strings.HasPrefix(m[1], "已破裂"):
					kind = "fractured"
				case strings.HasPrefix(m[1], "已褻瀆"):
					kind = "desecrated"
				case strings.HasSuffix(m[1], "染附魔"):
					kind = "enchant"
				default:
					kind = "explicit"
				}
			}
			continue
		}
		if itemNote(s) {
			break
		}
		source := kind
		// Rune lines are marked individually, usually outside any {} section.
		// A tag on one line must not leak into subsequent lines.
		if m := modSuffix.FindStringSubmatch(s); m != nil {
			if source != "" && source != "plain" && source != m[1] {
				incomplete = true
				continue
			}
			source = m[1]
			s = strings.TrimSpace(strings.TrimSuffix(s, m[0]))
		}
		if source == "" || !index.acceptsSource(source, s) {
			if specialSource(source) && number.MatchString(s) {
				incomplete = true
			}
			continue
		}
		if len(lines) == 32 {
			// A truncated set of modifiers could hide the defining roll.
			return nil, incomplete
		}
		lines = append(lines, appraisalLine{source, s})
	}
	return lines, incomplete
}

func hasRollRanges(lines []appraisalLine) bool {
	for _, line := range lines {
		if (line.Kind == "plain" || line.Kind == "explicit") && ranges.MatchString(line.Text) {
			return true
		}
	}
	return false
}

func (q appraisalRequest) allowsBasis(step appraisalStep) bool {
	if step.Basis == "" && len(step.Effects) == 0 {
		return true
	}
	if q.Advanced || q.Impact || (q.Rarity != "rare" && q.Rarity != "magic") ||
		(q.Source != memorySource && q.Source != "ocr") || !step.valid(true) {
		return false
	}
	for _, line := range q.Lines {
		if line.Kind != "plain" {
			return false
		}
	}
	for k, domains := range step.Effects {
		if len(q.Lines) == 0 || (k != "res" && !q.Corrupted && strings.Contains(domains, "e")) {
			return false
		}
	}
	f := step.Filters[0]
	switch step.Basis {
	case "panel":
		return f.Min == q.Metrics[f.Key]
	case "overlap":
		if q.Source != memorySource || len(q.Lines) != 2 {
			return false
		}
		a, b := q.Lines[0].Text, q.Lines[1].Text
		return first(a) != first(b) && min(first(a), first(b)) == f.Min &&
			modToken.ReplaceAllString(key(a), "#") == modToken.ReplaceAllString(key(b), "#")
	default:
		return len(q.Lines) > 0
	}
}

func planningInput(it Item, target Request) appraisalRequest {
	source := "clipboard"
	if it.trace.source == memorySource {
		source = memorySource
	} else if it.trace.source == "ocr" || it.location != "" {
		source = "ocr"
	}
	input := appraisalRequest{Strategy: buyerStrategy, Mode: "appraise", Source: source, League: target.League, Rarity: target.Rarity, Base: target.Base,
		Name: target.Name, Corrupted: target.Corrupted, Advanced: it.Advanced, Lines: it.affixes, Metrics: map[string]float64{}}
	for k, n := range it.Metrics {
		if k == "ilvl" && (n > 100 || math.Trunc(n) != n) {
			continue
		}
		if (labels[k] != "" || weaponMetric(k)) && n > 0 && n <= 1e7 && !math.IsInf(n, 0) {
			input.Metrics[k] = n
		}
	}
	return input
}
