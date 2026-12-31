package main

import (
	"fmt"
	"strconv"
	"strings"
)

var trialHints = map[string]string{"Victorious": "勝利", "Cowardly": "怯懦", "Deadly": "致命"}

// Both of these map items say "Currency" on the clipboard. Their area
// level and number of trials belong to one ticket, not to a stack.
type trialSpec struct {
	AreaLevel int    `json:"areaLevel"`
	Count     int    `json:"count"`
	Hint      string `json:"hint,omitempty"`
}

func trialBase(name string) (en, class string) {
	switch key(name) {
	case "巨靈之幣", "djinnbarya":
		return "Djinn Barya", "試煉代幣"
	case "最後通牒雕刻", "inscribedultimatum":
		return "Inscribed Ultimatum", "最後通牒雕刻"
	}
	return "", ""
}

func isTrial(it Item) bool {
	base, _ := trialBase(it.Base)
	return base != ""
}

// Only the two individually traded property families use a currency
// heading on the controller. The catalog and properties are checked again
// before a market request can be built.
func propertyClass(name string) string {
	if wombgiftName(name) {
		return "胎贈"
	}
	_, class := trialBase(name)
	return class
}

func (it Item) visibleProperties(c Catalog, count int) bool {
	if isWombgift(it) {
		_, ok := it.wombgiftIdentity(c)
		return ok && count == 2
	}
	_, ok := it.trialIdentity(c)
	return ok && (count == 2 && it.trial.Hint == "" || count == 3 && it.trial.Hint != "")
}

func trialHint(text string) string {
	for en, tw := range trialHints {
		if text == tw || text == en {
			return en
		}
	}
	return ""
}

// Only accept the property block immediately following the title. Neither
// item level, seller text nor remembered progression thresholds establish
// either value. OCR uses the same strict pair after visual confirmation.
func readTrial(lines []string) *trialSpec {
	var fields trialSpec
	for _, s := range lines {
		if s == "--------" || itemNote(s) {
			break
		}
		label, raw, ok := strings.Cut(s, ":")
		if !ok {
			if s == "" {
				continue
			}
			if fields.Hint != "" {
				return nil
			}
			fields.Hint = trialHint(s)
			if fields.Hint == "" {
				return nil
			}
			continue
		}
		var dest *int
		switch key(label) {
		case "區域等級", "arealevel":
			dest = &fields.AreaLevel
		case "試煉數量", "numberoftrials":
			dest = &fields.Count
		default:
			return nil
		}
		raw = strings.TrimSpace(raw)
		n, err := strconv.Atoi(raw)
		if *dest != 0 || err != nil || n < 1 || n > 100 || strconv.Itoa(n) != raw {
			return nil
		}
		*dest = n
	}
	if fields.AreaLevel == 0 || fields.Count == 0 {
		return nil
	}
	return &fields
}

func (it Item) trialIdentity(c Catalog) (string, bool) {
	en, class := trialBase(it.Base)
	if en == "" || it.Rarity != "currency" || it.Name != it.Base || it.Stack != 1 ||
		it.Corrupted || it.Unidentified || it.trial == nil ||
		(it.trial.Hint != "" && (en != "Inscribed Ultimatum" || trialHints[it.trial.Hint] == "")) {
		return "", false
	}
	if it.Class != class {
		english := key(it.Class)
		switch en {
		case "Djinn Barya":
			if english != "trialcoins" && english != "trialcoin" {
				return "", false
			}
		case "Inscribed Ultimatum":
			if english != "inscribedultimatums" && english != "inscribedultimatum" {
				return "", false
			}
		}
	}
	base, ok := c.Resolve(it)
	return en, ok && base.Group == "map" && base.EN == en
}

func (s trialSpec) detail() string {
	detail := fmt.Sprintf("區域等級 %d  ·  試煉數量 %d", s.AreaLevel, s.Count)
	if s.Hint != "" {
		detail += "  ·  " + trialHints[s.Hint]
	}
	return detail
}

func (s *trialSpec) limit() int {
	if s != nil && s.Hint != "" {
		return 10
	}
	return 5
}

func (q Request) exactProperties() bool { return q.Trial != nil || q.Wombgift != nil }

func (q Request) listingLimit() int {
	if q.Wombgift != nil {
		return 10
	}
	return q.Trial.limit()
}

func (q Request) validPropertyReply(r Response, sent int64) bool {
	if r.Error != "" {
		return true
	}
	if r.Reused || r.Wait != 0 || r.SampledAt < sent-4 || r.SampledAt > r.At+1 ||
		r.Examined < len(r.Offers) || r.Examined > min(q.listingLimit(), r.Total) ||
		(!r.Partial && r.Examined != min(q.listingLimit(), r.Total)) {
		return false
	}
	for _, o := range r.Offers {
		if o.Extra || o.Better || o.Repeat || o.UnknownSeller || o.OtherDomain || o.Amount <= 0 || o.Amount >= 1e10 || !validCurrency.MatchString(o.Currency) {
			return false
		}
	}
	return true
}

// A deterministic single comparison reuses the existing five-sample
// display and ledger. It never asks the equipment planner for a plan.
func propertyQuote(it Item, req Request, reply Response, event map[string]any) Card {
	rates, _ := event["rates"].(map[string]float64)
	step := appraisalStep{Change: "精確"}
	label, missing := "試煉", "本次同級低掛中未見相符門票"
	if req.Wombgift != nil {
		label, missing = "胎贈", "同級樣本中未見相同巢裔之血需求"
		step.Detail = req.Wombgift.detail()
	} else {
		step.Detail = req.Trial.detail()
	}
	row := projectRound(step, appraisalRoundRequest{ID: req.ID, Round: 1}, reply, rates)
	event["smart"], event["planId"], event["comparable"] = true, req.ID, row.Comparable
	event["examined"] = reply.Examined
	row.Examined = reply.Examined
	if reply.SampledAt != 0 {
		event["sampledAt"] = reply.SampledAt
	}
	v := appraisalView{PlanID: req.ID, Rounds: []appraisalRound{row}}
	switch {
	case row.Error != "":
		v.Reason = row.Error
	case row.Partial:
		v.Reason = "PARTIAL"
	case row.Comparable == 0:
		v.Reason = "NO_OFFERS"
	}
	card := v.card(it, "", "")
	card.Source = label + "比價"
	if row.LowD > 0 && len(row.Versions) == 1 {
		card.Reference = "原幣掛價  ·  " + nativePrices(reply.Offers)
	}
	if row.Partial {
		if row.Comparable > 0 {
			card.Reference = "已核對掛價  ·  " + nativePrices(reply.Offers)
		}
		card.Note = label + "取樣不全  ·  不納入估值"
	} else if row.Error == "" && row.Comparable == 0 {
		card.Note = missing
	} else if row.Error == "" && reply.Examined > row.Comparable {
		card.Note = fmt.Sprintf("同級低掛取樣 %d 筆  ·  ", reply.Examined) + card.Note
	}
	return card
}
