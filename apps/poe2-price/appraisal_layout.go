package main

import (
	"fmt"
	"strings"
)

// Reserve aligned, non-overlapping columns before measuring with the actual
// Windows font. Leave extra room for full-width Chinese glyphs.
type appraisalLayout struct {
	prices, captions, conditions []string
	impact                       []impactLine
	priceSize, priceHeight       int32
	stampWidth                   int32
	quoted                       bool
}

// Promote the selected quote on screen only. The ledger, source offers
// and request order stay intact. Compare the remaining groups to the
// promoted one so a repeated condition only has to be read once.
func (v appraisalView) displayRows() []appraisalRound {
	idx := -1
	for i, r := range v.Rounds {
		if r.Strategy == buyerStrategy && r.RequestID != "" && (r.RequestID == v.SelectedRequestID || r.RequestID == v.ComparisonOnlyID) {
			idx = i
			break
		}
	}
	if idx < 0 {
		return v.Rounds
	}
	main := v.Rounds[idx]
	main.impactLines = v.Impact.lines(main, v.Rounds)
	rows := []appraisalRound{main}
	for i, r := range v.Rounds {
		if i == idx {
			continue
		}
		if detail, ok := r.difference(main); ok {
			r.Detail = detail
			if strings.HasPrefix(r.Change, "不限") {
				r.Change = "放寬條件"
				if r.ComparisonOnly {
					r.Change = "寬鬆參考"
				}
			}
		}
		rows = append(rows, r)
	}
	return rows
}

// Only use the compact rendering when every displayed condition has
// exactly one corresponding filter. Keep the full text on older plans.
func (r appraisalRound) difference(main appraisalRound) (string, bool) {
	old, newer := strings.Split(main.Detail, "  "), strings.Split(r.Detail, "  ")
	if len(old) != len(main.Filters) || len(newer) != len(r.Filters) {
		return "", false
	}
	mins := map[string]float64{}
	for i, f := range main.Filters {
		if !strings.Contains(old[i], "≥") {
			return "", false
		}
		mins[f.Key] = f.Min
	}
	var changed []string
	for i, f := range r.Filters {
		if !strings.Contains(newer[i], "≥") {
			return "", false
		}
		if n, ok := mins[f.Key]; !ok {
			changed = append(changed, "加查"+newer[i])
		} else if n != f.Min {
			changed = append(changed, newer[i])
		}
		delete(mins, f.Key)
	}
	for i, f := range main.Filters {
		if _, ok := mins[f.Key]; ok {
			label, _, _ := strings.Cut(old[i], "≥")
			changed = append(changed, "不限"+label)
		}
	}
	return strings.Join(changed, "  "), len(changed) > 0
}

func (r appraisalRound) layout(primary bool) appraisalLayout {
	l := appraisalLayout{quoted: r.Comparable > 0 && !r.Partial && r.Error == ""}
	limit := 72
	if r.SampledAt != 0 {
		l.stampWidth, limit = 84, 66
		if r.Reused {
			l.stampWidth, limit = 132, 58
		}
	}
	label, caption := r.Change, r.caption()
	wide := len(r.Versions) == 1 && r.Versions[0].Wide && l.quoted
	if wide {
		caption = r.Versions[0].caption()
	}
	if r.Strategy == buyerStrategy && r.Total == 0 && r.Error == "" && !r.Partial {
		caption = ""
		if r.Change == "原值" || r.Change == "微調" || r.Change == "放寬數值" {
			caption, label = r.Change, ""
		}
	}
	multi := len(r.Versions) > 1 && l.quoted
	if multi || (wide && r.Total > r.Sampled) {
		label += "  ·  " + r.caption()
	}
	if r.Strategy == buyerStrategy && l.quoted {
		if !wide || r.Comparable != r.Sampled {
			label += fmt.Sprintf(" · 可比 %d", r.Comparable)
		}
		if r.Repeated > 0 {
			label += fmt.Sprintf(" · 重複 %d", r.Repeated)
		}
		if r.OtherDomain > 0 {
			label += fmt.Sprintf(" · 異類詞 %d", r.OtherDomain)
		}
		if extra := r.Sampled - r.Comparable - r.Repeated - r.OtherDomain; extra > 0 {
			label += fmt.Sprintf(" · 強詞 %d", extra)
		}
		if !r.ComparisonOnly && r.Comparable >= 5 && r.LowD == 0 {
			label += " · 缺匯率"
		}
		if multi && r.largeAdjustment() {
			label += " · 合併估值減半或更低，需複核"
		}
		for _, q := range r.Versions {
			if !multi && q.Capped {
				label += " · 已封頂"
			}
			if q.needsReview() {
				// Keep the median and its currency together on wrapped rows.
				r.Detail = "原中位 " + bandAmount(q.UncappedMedian) + " " + shortUnit(q.Currency) + " · 需複核  " + r.Detail
			}
		}
	}
	if r.Strategy == buyerStrategy {
		if primary && r.Role == "reference" && r.Change == r.referenceLabel() {
			// The first column already names the kind of reference.
			label = strings.TrimLeft(strings.TrimPrefix(label, r.Change), " ·")
		}
		// A dropped-stat list can include '、'. Keep individual filters
		// intact instead of treating the rest of the line as a price list.
		l.conditions = wrapFields(label, r.Detail, limit)
		l.impact = r.impactLines
	} else {
		l.conditions = wrapCaption(label+"  ·  "+r.Detail, limit)
	}
	switch {
	case !l.quoted:
		l.priceSize, l.priceHeight = 20, 34
	case primary:
		l.priceSize, l.priceHeight = 40, 51
	default:
		l.priceSize, l.priceHeight = 31, 41
	}
	add := func(text, caption string, limit int) {
		for _, line := range wrapCaption(text, limit) {
			l.prices = append(l.prices, line)
			l.captions = append(l.captions, caption)
			caption = ""
		}
	}
	switch {
	case multi:
		for _, version := range r.Versions {
			add(version.Price, version.caption(), 24)
		}
	case l.quoted:
		add(r.Price, caption, 24)
	default:
		add(r.Price, caption, 31)
	}
	if len(l.prices) > 1 && l.quoted {
		l.priceSize = min(l.priceSize, 33)
		if len(l.prices) >= 4 {
			l.priceSize = 27
		}
		l.priceHeight = l.priceSize + 9
	}
	return l
}

func (l appraisalLayout) height() int32 {
	return l.priceHeight*int32(len(l.prices)) + int32(27*(len(l.conditions)+len(l.impact))+12)
}

func wrapFields(label, detail string, limit int) []string {
	var lines []string
	buf := ""
	for i, field := range append([]string{label}, strings.Split(detail, "  ")...) {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		sep := "  "
		if i == 1 {
			sep = "  ·  "
		}
		text := field
		if buf != "" {
			text = buf + sep + field
		}
		if len(wrapCaption(text, limit)) > 1 && buf != "" {
			lines = append(lines, buf)
			text = field
		}
		parts := wrapCaption(text, limit)
		lines = append(lines, parts[:len(parts)-1]...)
		buf = parts[len(parts)-1]
	}
	if buf != "" {
		lines = append(lines, buf)
	}
	return lines
}

func wrapCaption(text string, limit int) []string {
	var out []string
	for text != "" {
		length, split, cut := 0, 0, 0
		// A currency belongs to its amount. Prefer separator boundaries
		// over the last space in a long price list.
		priceList := strings.Contains(text, "、")
		for i, ch := range text {
			if ch > 127 {
				length += 2
			} else {
				length++
			}
			if length > limit {
				cut = i
				if split > 0 {
					cut = split
				}
				break
			}
			if ch == '、' || ch == '＋' {
				split = i + len(string(ch))
			} else if !priceList && ch == ' ' && length >= limit/2 {
				split = i
			}
		}
		if cut == 0 {
			out = append(out, text)
			break
		}
		out = append(out, strings.TrimSpace(text[:cut]))
		text = strings.TrimSpace(text[cut:])
	}
	return out
}
