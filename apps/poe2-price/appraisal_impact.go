package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Advisory market evidence is separate from the local weight receipt and
// official offers. It cannot create a stat, price, valuation or trade request.
type impactReceipt struct {
	Status   string        `json:"status"`
	Page     string        `json:"page"`
	Updated  int64         `json:"updated,omitempty"`
	Listings int           `json:"listings,omitempty"`
	Cached   bool          `json:"cached"`
	Stats    []impactStat  `json:"stats,omitempty"`
	Combos   []impactGroup `json:"combos,omitempty"`
}

type impactStat struct {
	Key      string  `json:"key"`
	Label    string  `json:"label"`
	Tier     int     `json:"tier"`
	X        float64 `json:"x"`
	TierX    float64 `json:"tierX,omitempty"`
	Verdict  string  `json:"verdict"`
	Listings int     `json:"listings"`
	Bonus    int     `json:"bonus"`
	Floor    float64 `json:"floor"`
}

type impactGroup struct {
	Keys     []string `json:"keys"`
	X        float64  `json:"x"`
	Listings int      `json:"listings"`
	Bonus    int      `json:"bonus"`
}

var impactPage = regexp.MustCompile("^[a-z][a-z0-9-]{0,47}$")

func (r Response) validImpact() bool {
	p := r.Impact
	if p == nil {
		return true
	}
	if r.Strategy != buyerStrategy || (p.Page != "" && !impactPage.MatchString(p.Page)) {
		return false
	}
	if p.Status != "OK" {
		switch p.Status {
		case "NO_PAGE", "UNMAPPED", "HTTP", "TIMEOUT", "NETWORK", "LIMIT", "STORE", "STALE", "DATA":
			return len(p.Stats) == 0 && len(p.Combos) == 0
		}
		return false
	}
	if p.Page == "" || p.Updated <= 0 || r.At-p.Updated > 72*3600+15 || p.Updated-r.At > 60 ||
		p.Listings < 1 || p.Listings > 100000000 || len(p.Stats) < 1 || len(p.Stats) > len(r.Ranking) || len(p.Combos) > 4 {
		return false
	}
	tiers := map[string]int{}
	for _, s := range r.Ranking {
		if s.Score > 0 && strings.HasPrefix(s.Key, "x") && !strings.Contains(s.Key, "|") {
			tiers[s.Key] = s.Tier
		}
	}
	stats := map[string]impactStat{}
	for _, s := range p.Stats {
		if _, ok := stats[s.Key]; ok || s.Tier < 1 || tiers[s.Key] != s.Tier || !panelText(s.Label, 64) ||
			s.X <= 0 || s.X >= 10000 || s.TierX < 0 || s.TierX >= 10000 || s.Listings < 1 || s.Listings > p.Listings ||
			s.Floor < 0 || s.Floor > 50000 || s.Bonus < 0 || s.Bonus > 20 {
			return false
		}
		switch s.Verdict {
		case "unknown", "open", "flat", "down", "up":
		default:
			return false
		}
		if (s.Bonus > 0 || s.Floor > 0) && (s.Verdict != "up" || s.X <= 1 || s.Listings < 100) {
			return false
		}
		if s.Floor > 0 && (s.Tier > 2 || s.X < 2 || s.TierX > 0 && s.TierX < 1) {
			return false
		}
		stats[s.Key] = s
	}
	for _, g := range p.Combos {
		if len(g.Keys) < 2 || len(g.Keys) > 4 || g.Listings < 20 || g.Listings > p.Listings || g.X < 1.25 || g.X >= 10000 || g.Bonus < 1 || g.Bonus > 32 {
			return false
		}
		for i, k := range g.Keys {
			if s := stats[k]; slices.Contains(g.Keys[:i], k) || s.Verdict != "up" && s.Verdict != "flat" {
				return false
			}
		}
	}
	for _, step := range r.Plan {
		for _, f := range step.Filters {
			if step.Role != "reference" && f.Min < stats[f.Key].Floor {
				return false
			}
		}
	}
	return true
}

type impactLine struct {
	Label, Sample, Effect string
}

// Keep item-level associations distinct from the conditions that were
// included in this specific round. No unverified multipliers are displayed.
func (p *impactReceipt) lines(main appraisalRound, rounds []appraisalRound) []impactLine {
	if p == nil || p.Status != "OK" || main.ComparisonOnly {
		return nil
	}
	includes := func(row appraisalRound, key string) bool {
		return slices.ContainsFunc(row.Filters, func(f Filter) bool { return f.Key == key })
	}
	var focus impactStat
	var priority int
	labels := map[string]string{}
	for _, s := range p.Stats {
		labels[s.Key] = s.Label
		if s.Bonus == 0 || !includes(main, s.Key) {
			continue
		}
		weight := s.Bonus
		if s.Floor > 0 {
			weight += 21
			if slices.ContainsFunc(rounds, func(row appraisalRound) bool { return row.ComparisonOnly && !includes(row, s.Key) }) {
				weight += 21
			}
		}
		if weight > priority {
			priority, focus = weight, s
		}
	}
	var out []impactLine
	add := func(label string, count int, effect string) {
		line := impactLine{Sample: fmt.Sprintf("%d 筆", count), Effect: effect}
		for _, text := range wrapCaption(label, 36) {
			line.Label = text
			out = append(out, line)
			line = impactLine{}
		}
	}
	if priority > 0 && focus.X >= 1.5 {
		add(fmt.Sprintf("T%d %s", focus.Tier, focus.Label), focus.Listings, "全階影響 ×"+decimal(focus.X, 1))
	}
	for _, g := range p.Combos {
		var parts []string
		for _, k := range g.Keys {
			if !includes(main, k) {
				break
			}
			parts = append(parts, labels[k])
		}
		if len(parts) == len(g.Keys) {
			add(strings.Join(parts, "＋"), g.Listings, "組合影響 ×"+decimal(g.X, 2))
			break
		}
	}
	return out
}
