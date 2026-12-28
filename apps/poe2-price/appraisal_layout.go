package main

import (
	"fmt"
	"strings"
)

// Reserve aligned, non-overlapping columns before measuring with the actual
// Windows font. Leave a little extra room for full-width Chinese glyphs.
type appraisalLayout struct {
	prices, conditions     []string
	priceSize, priceHeight int32
	stampWidth             int32
	quoted                 bool
}

func (r appraisalRound) layout(primary bool) appraisalLayout {
	l := appraisalLayout{
		quoted: r.Comparable > 0 && !r.Partial && r.Error == "",
	}
	// Cached times carry a prefix. Let live rows use that space for a third
	// condition; shorter rows leave more of the game visible.
	limit := 72
	if r.SampledAt != 0 {
		l.stampWidth, limit = 84, 66
		if r.Reused {
			l.stampWidth, limit = 132, 58
		}
	}
	label := r.Change
	if r.Strategy == buyerStrategy && r.Error == "" && !r.Partial && r.Sampled > 0 {
		label += fmt.Sprintf(" · 可比 %d", r.Comparable)
		if r.Repeated > 0 {
			label += fmt.Sprintf(" · 重複 %d", r.Repeated)
		}
		if r.OtherDomain > 0 {
			label += fmt.Sprintf(" · 異類詞 %d", r.OtherDomain)
		}
		if extra := r.Sampled - r.Comparable - r.Repeated - r.OtherDomain; extra > 0 {
			label += fmt.Sprintf(" · 強詞 %d", extra)
		}
		if r.Comparable >= 5 && r.LowD == 0 {
			label += " · 缺匯率"
		} else if len(r.Uncapped) > 0 {
			label += " · 已封頂"
		}
	}
	l.conditions = wrapCaption(label+"  ·  "+r.Detail, limit)
	// Reserve the full line height even before a price is painted. The
	// overlay and its in-memory bitmap must always agree on the row bounds.
	switch {
	case !l.quoted:
		l.priceSize, l.priceHeight = 20, 34
		l.prices = wrapCaption(r.Price, 31)
	case primary:
		l.priceSize, l.priceHeight = 40, 51
	default:
		l.priceSize, l.priceHeight = 31, 41
	}
	if l.quoted {
		l.prices = wrapCaption(r.Price, 24)
	}
	if len(l.prices) > 1 && l.quoted {
		l.priceSize = min(l.priceSize, 33)
		l.priceHeight = l.priceSize + 9
	}
	return l
}

func (l appraisalLayout) height() int32 {
	return l.priceHeight*int32(len(l.prices)) + int32(27*len(l.conditions)+12)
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
			if ch == '、' {
				split = i + len("、")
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
