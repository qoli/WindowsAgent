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
	case "weapon", "armour", "accessory", "jewel":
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
	if base.Group == "map" || base.Group == "sanctum" || base.Group == "flask" {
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
	modSection         = regexp.MustCompile(`^\{\s*(前綴|後綴|傳奇詞綴|固定詞綴)(?:[\s("—}]|$)`)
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
	}
	if err != nil || json.Unmarshal(raw, &file) != nil || file.Revision != "7df7e0d468a8b220b6aaeb7d6af0507bb4c1290d" || len(file.Modifiers) == 0 {
		return nil, errors.New("check appraisal.json revision or templates")
	}
	for template := range file.Modifiers {
		n := strings.Count(template, "#")
		size := utf8.RuneCountInString(template)
		if n < 1 || n > 2 || size < 2 || size > 48 || !templateCharacters.MatchString(template) {
			return nil, errors.New("invalid appraisal template")
		}
	}
	return file.Modifiers, nil
}

func (index modifierIndex) accepts(line string) bool {
	if utf8.RuneCountInString(line) > 180 || !modCharacters.MatchString(line) {
		return false
	}
	template := modToken.ReplaceAllString(strings.ReplaceAll(line, " ", ""), "#")
	_, ok := index[template]
	return ok
}

// parseItem has already stripped the header/name and normalized punctuation.
// A section marker is valid only until the next marker or section separator.
// Unmarked input (including OCR) cannot assert a stat's explicit provenance.
func (index modifierIndex) numericAffixes(body []string, advanced bool) []appraisalLine {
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
				kind = "explicit"
				if m[1] == "固定詞綴" {
					kind = "implicit"
				}
			}
			continue
		}
		if itemNote(s) {
			break
		}
		if kind == "" || !index.accepts(s) {
			continue
		}
		if len(lines) == 32 {
			// A truncated set of modifiers could hide the defining roll.
			return nil
		}
		lines = append(lines, appraisalLine{kind, s})
	}
	return lines
}

func hasRollRanges(lines []appraisalLine) bool {
	for _, line := range lines {
		if line.Kind != "implicit" && ranges.MatchString(line.Text) {
			return true
		}
	}
	return false
}

func planningInput(it Item, target Request) appraisalRequest {
	source := "clipboard"
	if it.trace.source == "ocr" || it.location != "" {
		source = "ocr"
	}
	input := appraisalRequest{Strategy: buyerStrategy, Mode: "appraise", Source: source, League: target.League, Rarity: target.Rarity, Base: target.Base,
		Name: target.Name, Corrupted: target.Corrupted, Advanced: it.Advanced, Lines: it.affixes, Metrics: map[string]float64{}}
	for k, n := range it.Metrics {
		if (labels[k] != "" || weaponMetric(k)) && n > 0 && n <= 1e7 && !math.IsInf(n, 0) {
			input.Metrics[k] = n
		}
	}
	return input
}
