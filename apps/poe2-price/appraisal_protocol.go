package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const buyerStrategy = "affix-weights-v5"

type affixRank struct {
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Base  int    `json:"base"`
	Score int    `json:"score"`
	Tier  int    `json:"tier"`
}

var weightsDigest = regexp.MustCompile("^[a-f0-9]{64}$")
var affixKind = regexp.MustCompile("^[a-z_]{1,32}$")

// Audit metadata cannot authorize a stat or a market operation.
func (r Response) validRanking() bool {
	if r.WeightsID == "" && r.Ranking == nil {
		return r.Strategy == "" || len(r.Plan) == 0 && (r.Error == "WEIGHTS" || r.Error == "REQUEST")
	}
	if r.Strategy != buyerStrategy || !weightsDigest.MatchString(r.WeightsID) || r.Ranking == nil || len(r.Ranking) > 32 {
		return false
	}
	seen := map[string]affixRank{}
	for _, x := range r.Ranking {
		_, exists := seen[x.Key]
		if exists || (!modifierKey.MatchString(x.Key) && !weaponMetric(x.Key) && labels[x.Key] == "") ||
			!affixKind.MatchString(x.Kind) || x.Base < 0 || x.Base > 100 || x.Score < 0 || x.Score > x.Base+12 || x.Tier < 0 || x.Tier > 100 {
			return false
		}
		if x.Score != 0 && x.Score != x.Base && (x.Base == 0 || x.Tier < 1 || x.Tier > 3 || x.Score-x.Base != [4]int{0, 12, 7, 3}[x.Tier]) {
			return false
		}
		seen[x.Key] = x
	}
	for _, s := range r.Plan {
		if s.Basis != "" && (len(r.Plan) != 1 || r.Impact != nil || !s.valid(true)) {
			return false
		}
		for _, f := range s.Filters {
			if f.Key == "ilvl" {
				// Item level is a verified property, never a ranked affix.
				if s.Role != "reference" || len(r.Plan) != 1 || len(s.Filters) != 1 || f.Min > 100 {
					return false
				}
				continue
			}
			rank, present := seen[f.Key]
			if !present {
				return false
			}
			if s.Basis == "secondary" {
				// A reviewed incidental effect keeps its actual zero weight.
				// It can never participate in a valuation or a later round.
				if rank.Kind != "incidental" || rank.Score != 0 || rank.Base != 0 || rank.Tier != 0 {
					return false
				}
			} else if rank.Score <= 0 {
				return false
			}
		}
	}
	return true
}

func weaponMetric(k string) bool {
	return k == "aps" || k == "crit" || k == "dps" || k == "pdps" || k == "edps"
}

func decimalMinimum(k string) bool {
	switch k {
	case "x731781020", "x1102738251", "x2200293569", "x185580205", "x1873752457":
		return true
	}
	return weaponMetric(k)
}

type appraisalStep struct {
	Detail       string            `json:"detail"`
	Change       string            `json:"change"`
	Role         string            `json:"role,omitempty"`
	Basis        string            `json:"basis,omitempty"`
	Effects      map[string]string `json:"effects,omitempty"`
	PossibleRune bool              `json:"possibleRune,omitempty"`
	Filters      []Filter          `json:"filters"`
}

// The Mac bridge owns the approved search conditions. Never echo externally supplied
// labels, request bodies or arbitrary stat IDs into a market operation.
type appraisalRoundRequest struct {
	Mode   string `json:"mode"`
	ID     string `json:"id"`
	At     int64  `json:"at"`
	League string `json:"league"`
	PlanID string `json:"planId"`
	Round  int    `json:"round"`
}

// The receipt must name the next original step, a stricter extension, or a
// midpoint between two already approved thresholds. A reference can
// continue only to the preapproved next step with no usable sample.
func validContinuation(plan []appraisalStep, n int, r Response) bool {
	next := r.NextStep
	if next == nil {
		return true
	}
	if n < 0 || n >= 2 || n >= len(plan) || r.Partial || r.Error != "" || next.Basis != "" || plan[n].Basis != "" {
		return false
	}
	usable := slices.ContainsFunc(r.Offers, func(o Offer) bool {
		return !o.Extra && !o.OtherDomain && !o.Repeat
	})
	if usable && (plan[n].Role == "reference" || next.Role == "reference") {
		return false
	}
	if r.Total <= 100 || len(r.Offers) > 0 && !usable {
		return n+1 < len(plan) && next.Role == plan[n+1].Role && next.Detail == plan[n+1].Detail &&
			next.Change == plan[n+1].Change && next.PossibleRune == plan[n+1].PossibleRune &&
			maps.Equal(next.Effects, plan[n+1].Effects) && slices.Equal(next.Filters, plan[n+1].Filters)
	}
	if plan[n].Role == "reference" {
		return false
	}
	strict := plan[0].Filters
	if n == 0 {
		if next.Role != "narrow" || len(next.Filters) <= len(strict) || plan[0].PossibleRune && !next.PossibleRune {
			return false
		}
		for _, f := range strict {
			if !slices.Contains(next.Filters, f) || next.Effects[f.Key] != plan[0].Effects[f.Key] {
				return false
			}
		}
		return true
	}
	if next.Role != "tighten" || next.PossibleRune != plan[0].PossibleRune || !maps.Equal(next.Effects, plan[0].Effects) || len(plan) < 2 || len(next.Filters) != len(strict) ||
		len(plan[1].Filters) != len(strict) {
		return false
	}
	lower, higher := false, false
	for i, f := range next.Filters {
		lo, hi := plan[1].Filters[i], strict[i]
		if f.Key != lo.Key || f.Key != hi.Key || f.Min < lo.Min || f.Min > hi.Min {
			return false
		}
		lower = lower || f.Min < hi.Min
		higher = higher || f.Min > lo.Min
	}
	return lower && higher
}

var modifierKey = regexp.MustCompile(`^([xcfrde][0-9]{1,10}|x448592698\|[1-9][0-9]{0,2})$`)
var effectPrefixes = regexp.MustCompile(`^c?d?e?f?r?$`)

func (step appraisalStep) allowsSpecial(prefixes string) bool {
	if prefixes == "" {
		return true
	}
	if !effectPrefixes.MatchString(prefixes) {
		return false
	}
	for _, domains := range step.Effects {
		if domains == "total" {
			return true
		}
		for _, p := range domains {
			prefixes = strings.ReplaceAll(prefixes, string(p), "")
		}
	}
	return prefixes == ""
}

func sourceKey(key string) bool {
	return modifierKey.MatchString(key) && key[0] != 'x'
}

func panelText(s string, maximum int) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= maximum &&
		strings.IndexFunc(s, func(r rune) bool {
			return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) || r == utf8.RuneError
		}) < 0
}

func decodeAppraisalPlan(data []byte) (Response, error) {
	var envelope struct {
		ID, League, Error, Strategy, WeightsID string
		Ranking                                []affixRank
		Impact                                 *impactReceipt
		At                                     int64
		Plan                                   []appraisalStep
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if !json.Valid(data) || decoder.Decode(&envelope) != nil {
		return Response{}, errors.New("invalid planning envelope")
	}
	r := Response{ID: envelope.ID, League: envelope.League, At: envelope.At, Error: envelope.Error, Plan: envelope.Plan, Strategy: envelope.Strategy, WeightsID: envelope.WeightsID, Ranking: envelope.Ranking}
	r.Impact = envelope.Impact
	if !r.validRanking() || !r.validImpact() {
		return Response{}, errors.New("invalid weight receipt")
	}
	if r.Strategy != "" && r.Strategy != buyerStrategy {
		return Response{}, errors.New("unknown planning strategy")
	}
	if r.Error != "" {
		if r.Plan != nil || (r.Error != "NO_MATCH" && r.Error != "MODEL" && r.Error != "WEIGHTS" && r.Error != "REQUEST") {
			return Response{}, errors.New("invalid planning failure")
		}
		return r, nil
	}
	if len(r.Plan) < 1 || len(r.Plan) > 3 {
		return Response{}, errors.New("invalid planning length")
	}
	for i, step := range r.Plan {
		if !step.valid(r.Strategy == buyerStrategy) || step.Role != "" && step.Role != "reference" {
			return Response{}, errors.New("invalid planning step")
		}
		if i > 0 && (step.Role == "reference" || r.Plan[i-1].Role == "reference") &&
			!step.relaxes(r.Plan[i-1]) {
			return Response{}, errors.New("invalid reference transition")
		}
	}
	return r, nil
}

func (s appraisalStep) relaxes(previous appraisalStep) bool {
	if s.Role != "reference" {
		return false
	}
	prior := make(map[string]float64, len(previous.Filters))
	for _, f := range previous.Filters {
		prior[f.Key] = f.Min
	}
	changed := len(s.Filters) < len(previous.Filters)
	for _, f := range s.Filters {
		if f.Min > prior[f.Key] {
			return false
		}
		changed = changed || f.Min < prior[f.Key]
	}
	return changed
}

func (step appraisalStep) valid(buyer bool) bool {
	if step.Role != "" && (!buyer || step.Role != "reference" && step.Role != "tighten" && step.Role != "narrow") {
		return false
	}
	if step.Basis != "" {
		if !buyer || step.Role != "reference" || len(step.Filters) != 1 {
			return false
		}
		k := step.Filters[0].Key
		switch step.Basis {
		case "panel":
			if k != "ar" && k != "ev" && k != "es" {
				return false
			}
		case "pool", "secondary", "overlap":
			if !modifierKey.MatchString(k) || k[0] != 'x' || strings.Contains(k, "|") {
				return false
			}
		default:
			return false
		}
	}
	limit, detailLimit := 3, 80
	if buyer {
		sources := 0
		for _, f := range step.Filters {
			if sourceKey(f.Key) {
				sources++
			}
		}
		if sources > 8 {
			return false
		}
		if sources > 0 {
			detailLimit = 136
		}
		limit = 4 + sources
	}
	if !panelText(step.Detail, detailLimit) || !panelText(step.Change, 24) || len(step.Filters) < 1 || len(step.Filters) > limit {
		return false
	}
	seen := map[string]bool{}
	for _, f := range step.Filters {
		metric := buyer && decimalMinimum(f.Key)
		if !buyer && sourceKey(f.Key) {
			return false
		}
		if f.Min <= 0 || f.Min > 50000 || seen[f.Key] || (!metric && (math.Trunc(f.Min) != f.Min || labels[f.Key] == "" && !modifierKey.MatchString(f.Key))) {
			return false
		}
		if metric && (math.Round(f.Min*1000)/1000 != f.Min || (f.Key == "crit" || f.Key == "aps") && f.Min > 100) {
			return false
		}
		seen[f.Key] = true
	}
	if step.PossibleRune && !step.allowsSpecial("r") {
		return false
	}
	for k, domains := range step.Effects {
		if !buyer || !seen[k] {
			return false
		}
		if k == "res" && domains == "total" {
			continue
		}
		if !modifierKey.MatchString(k) || k[0] != 'x' || strings.Contains(k, "|") ||
			domains == "" || !effectPrefixes.MatchString(domains) {
			return false
		}
	}
	return true
}

func decodeAppraisalRound(data []byte) (Response, error) {
	r, err := decodeMarketData(data, false, true)
	if err != nil {
		return Response{}, err
	}
	if r.Special != "" && (r.Strategy != buyerStrategy || !effectPrefixes.MatchString(r.Special) || len(r.Offers) == 0 || r.Partial || r.Error != "") ||
		r.SampledAt < 0 || r.SampledAt > time.Now().Unix()+5 || (r.Reused && r.SampledAt == 0) ||
		r.Error == "" && (r.Wait != 0 || r.Total > 0 && len(r.Offers) == 0 && !r.Partial) {
		return Response{}, errors.New("invalid sample metadata")
	}
	if r.Strategy == buyerStrategy {
		if r.Error != "" || r.SampledAt <= 0 || r.Window < 0 || r.Window > r.Total ||
			r.Ranks == nil || len(r.Ranks) != min(10, r.Window) ||
			(!r.Partial && len(r.Offers) != min(10, r.Total)) ||
			r.NextStep != nil && (r.Partial || !r.NextStep.valid(true)) {
			return Response{}, errors.New("invalid spread sample")
		}
		last := 0
		for _, n := range r.Ranks {
			if n <= last || n > r.Window {
				return Response{}, errors.New("invalid sample rank")
			}
			last = n
		}
		if !r.Partial && len(r.Ranks) != len(r.Offers) {
			return Response{}, errors.New("missing spread offers")
		}
	}
	for _, v := range r.Offers {
		if (v.Better || v.Repeat || v.UnknownSeller || v.OtherDomain) && r.Strategy != buyerStrategy ||
			v.Better && (v.Extra || v.OtherDomain || v.Repeat || v.UnknownSeller) ||
			v.Repeat && (v.Extra || v.OtherDomain || v.UnknownSeller) || v.OtherDomain && v.Extra {
			return Response{}, errors.New("invalid comparison evidence")
		}
		if !validCurrency.MatchString(v.Currency) || v.Amount <= 0 || v.Amount >= 1e10 || math.IsNaN(v.Amount) {
			return Response{}, errors.New("invalid sample price")
		}
	}
	return r, nil
}
