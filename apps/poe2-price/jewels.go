package main

import (
	"regexp"
	"strings"
)

type jewelMod struct{ Key, ID, Label string }
type jewelMods map[string]jewelMod

var jewelPercent = regexp.MustCompile(`^([\p{Han}]*)([1-9][0-9]{0,2})%([\p{Han}]+)$`)
var jewelKey = regexp.MustCompile(`^j[0-9]{1,10}$`)

// Only retain a normalized metric and its label, never the original line.
// A value is eligible only if the exact template is in the local index and
// the item resolves to a jewel. Do not turn implicit rolls into explicits.
func (e *Engine) identifyJewel(it *Item, lines []string) {
	if len(e.Jewels) == 0 || (it.Rarity != "rare" && it.Rarity != "magic") || it.Unidentified {
		return
	}
	b, ok := e.Bases.Resolve(*it)
	if !ok || b.Group != "jewel" {
		return
	}
	seen := map[string]bool{}
	explicit := !it.Advanced
	for _, raw := range lines {
		line := key(raw)
		if strings.HasPrefix(line, "{") {
			explicit = strings.HasPrefix(line, "{前綴") || strings.HasPrefix(line, "{後綴") || strings.HasPrefix(line, "{prefix") || strings.HasPrefix(line, "{suffix")
			continue
		}
		if it.Advanced && line == "--------" {
			explicit = false
		}
		if !explicit {
			continue
		}
		match := jewelPercent.FindStringSubmatch(ranges.ReplaceAllString(line, ""))
		if match == nil {
			continue
		}
		mod, ok := e.Jewels[match[1]+"#%"+match[3]]
		if !ok || !jewelKey.MatchString(mod.Key) || mod.ID != "explicit.stat_"+mod.Key[1:] || mod.Label == "" {
			continue
		}
		if seen[mod.Key] {
			delete(it.Metrics, mod.Key)
			continue
		}
		seen[mod.Key] = true
		it.jewel = append(it.jewel, mod)
		it.Metrics[mod.Key] = dec(match[2])
	}
}

func (it Item) metricLabel(metric string) string {
	for _, mod := range it.jewel {
		if mod.Key == metric {
			return mod.Label
		}
	}
	return labels[metric]
}
