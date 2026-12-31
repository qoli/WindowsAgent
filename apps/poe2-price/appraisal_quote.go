package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Preserve the original offer order in the response event. This projection
// is immutable after publication to the Windows thread. Each range comes
// from a single official query and the exchange table observed at that time.
type appraisalRound struct {
	impactLines  []impactLine
	cappedOffers []Offer
	appraisalStep
	Strategy       string          `json:"strategy,omitempty"`
	Window         int             `json:"window,omitempty"`
	Ranks          []int           `json:"ranks,omitempty"`
	Repeated       int             `json:"repeated,omitempty"`
	OtherDomain    int             `json:"otherDomain,omitempty"`
	Special        string          `json:"special,omitempty"`
	UnknownSellers int             `json:"unknownSellers,omitempty"`
	ComparisonOnly bool            `json:"comparisonOnly,omitempty"`
	RequestID      string          `json:"requestId"`
	Attempt        int             `json:"attempt"`
	Total          int             `json:"total"`
	Sampled        int             `json:"sampled"`
	Examined       int             `json:"examined,omitempty"`
	Comparable     int             `json:"comparable"`
	SampledAt      int64           `json:"sampledAt,omitempty"`
	Reused         bool            `json:"reused"`
	Partial        bool            `json:"partial"`
	Error          string          `json:"error,omitempty"`
	Wait           int             `json:"wait,omitempty"`
	Price          string          `json:"price"`
	Versions       []currencyQuote `json:"versions,omitempty"`
	LowD           float64         `json:"lowD,omitempty"`
	MedianD        float64         `json:"medianD,omitempty"`
	HighD          float64         `json:"highD,omitempty"`
	CeilingD       float64         `json:"ceilingD,omitempty"`
	Uncapped       []float64       `json:"uncapped,omitempty"`
}

type appraisalView struct {
	Impact            *impactReceipt
	PlanID            string
	Rounds            []appraisalRound
	SelectedRequestID string
	ComparisonOnlyID  string
	FullFilterCount   int
	Reason            string
}

var shortCurrencies = map[string]string{
	"divine": "D", "exalted": "E", "chaos": "C", "regal": "R", "vaal": "V",
	"alch": "點金", "aug": "增幅", "transmute": "蛻變",
}

func nativePrices(offers []Offer) string {
	return formatAsks(offers, false)
}

func formatAsks(offers []Offer, compact bool) string {
	// Coalesce equal asks, never turn a sparse sample into a min-max range.
	var order []Offer
	counts := make(map[Offer]int)
	for _, o := range offers {
		o = Offer{Amount: o.Amount, Currency: o.Currency}
		if counts[o] == 0 {
			order = append(order, o)
		}
		counts[o]++
	}
	parts := make([]string, 0, len(order))
	for _, o := range order {
		unit := currencyName(o.Currency)
		if compact || len(order) > 2 || o.Currency == "chaos" {
			unit = shortUnit(o.Currency)
		}
		s := strconv.FormatFloat(o.Amount, 'f', -1, 64) + " " + unit
		if counts[o] > 1 && !(compact && len(order) == 1) {
			s += fmt.Sprintf(" ×%d", counts[o])
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "、")
}

func bandAmount(n float64) string {
	// Keep everyday prices short while preserving small nonzero amounts.
	if n >= 1000 {
		return strconv.FormatFloat(n, 'f', 0, 64)
	}
	return decimal(n, max(2, min(10, 1-int(math.Floor(math.Log10(n))))))
}

func projectRound(step appraisalStep, req appraisalRoundRequest, r Response, rates map[string]float64) appraisalRound {
	return appraisalView{}.projectRound(step, req, r, rates)
}

func (v appraisalView) projectRound(step appraisalStep, req appraisalRoundRequest, r Response, rates map[string]float64) appraisalRound {
	row := appraisalRound{appraisalStep: step, Attempt: req.Round, RequestID: req.ID, Total: r.Total,
		Special:        r.Special,
		ComparisonOnly: step.Role == "reference" || step.PossibleRune || r.Special != "" || r.Strategy == buyerStrategy && len(step.Filters) < v.FullFilterCount,
		Strategy:       r.Strategy, Window: r.Window, Ranks: append([]int(nil), r.Ranks...),
		Sampled: len(r.Offers), SampledAt: r.SampledAt, Reused: r.Reused, Partial: r.Partial, Error: r.Error, Wait: r.Wait}
	var comparable []Offer
	for _, o := range r.Offers {
		if o.UnknownSeller {
			row.UnknownSellers++
		}
		if o.OtherDomain {
			row.OtherDomain++
		} else if o.Repeat {
			row.Repeated++
		} else if !o.Extra {
			comparable = append(comparable, o)
		}
	}
	row.Comparable = len(comparable)
	switch {
	case r.Error != "":
		row.Price = appraisalError(r.Error, r.Wait)
	case r.Partial:
		row.Price = "樣本不全，未採用"
	case len(r.Offers) == 0:
		row.Price = "無符合掛單"
	case row.Comparable == 0:
		row.Price = "無可比掛單，未採用"
	default:
		row.Versions, row.Price = currencyQuotes(comparable, r.Strategy == buyerStrategy && !row.ComparisonOnly)
		for _, q := range row.Versions {
			if q.Ceiling > 0 {
				row.cappedOffers = comparable
				break
			}
		}
		// A price in D is still needed by the ledger. It does not choose
		// a display currency or supply missing samples for a native band.
		if !row.ComparisonOnly && len(comparable) >= 5 {
			if b, ok := sampleBand(comparable, r.Strategy == buyerStrategy, rates, true); ok {
				row.LowD, row.MedianD, row.HighD = b.low, b.mid, b.high
				row.CeilingD, row.Uncapped = b.ceiling, b.uncapped
			}
		}
	}
	return row
}

func (r appraisalRound) largeAdjustment() bool {
	return len(r.Uncapped) == 3 && r.MedianD > 0 && r.Uncapped[1] >= 2*r.MedianD
}

func (r appraisalRound) needsReview() bool {
	if r.largeAdjustment() {
		return true
	}
	for _, q := range r.Versions {
		if q.needsReview() {
			return true
		}
	}
	return false
}

func (r appraisalRound) caption() string {
	if r.Error != "" {
		return "本輪未完成"
	}
	if r.Examined > 0 {
		return fmt.Sprintf("同級 %d  ·  可比 %d", r.Total, r.Comparable)
	}
	if r.Strategy == buyerStrategy {
		if r.Window > 0 && r.Total > r.Window {
			return fmt.Sprintf("命中 %d · 前 %d 取 %d", r.Total, r.Window, r.Sampled)
		}
		return fmt.Sprintf("命中 %d · 取 %d 筆", r.Total, r.Sampled)
	}
	s := fmt.Sprintf("取 %d / %d", r.Sampled, r.Total)
	if r.Sampled > r.Comparable {
		s += fmt.Sprintf("  ·  可比 %d，強詞 %d", r.Comparable, r.Sampled-r.Comparable)
	} else if r.Comparable > 0 && r.Comparable < 5 {
		s += "  ·  樣本少"
	} else if r.Comparable == 5 && !r.Partial {
		if r.LowD > 0 {
			s += "  ·  中間 3 筆"
		} else {
			s += "  ·  缺匯率"
		}
	}
	return s
}

// Preserve the fullest modifier combination before considering sample
// depth. Four similar jewels with the mark roll are better evidence than
// five without it. Inside a tier, the earlier, tighter query wins.
func selectedRound(rounds []appraisalRound) *appraisalRound {
	var best *appraisalRound
	for i := range rounds {
		r := &rounds[i]
		if r.Partial || r.Error != "" || r.Comparable == 0 {
			continue
		}
		if best == nil || r.prefer(best) {
			best = r
		}
	}
	return best
}

func (r appraisalRound) refinement() bool {
	return r.Strategy == buyerStrategy && r.Role == "narrow"
}

func (r appraisalRound) prefer(best *appraisalRound) bool {
	if (r.Role == "reference") != (best.Role == "reference") {
		return r.Role != "reference"
	}
	// A narrow extension of a saturated query is optional. A sparse
	// extension must not hide a complete original comparison.
	if r.refinement() && r.depthTier() < best.depthTier() {
		return false
	}
	// A tightened third query lies between the first two. With equal
	// sample depth prefer it over the wider second query only.
	if r.Strategy == buyerStrategy && r.Role == "tighten" && best.Attempt == 2 &&
		len(r.Filters) == len(best.Filters) && r.depthTier() == best.depthTier() {
		return true
	}
	return len(r.Filters) > len(best.Filters) ||
		len(r.Filters) == len(best.Filters) && r.depthTier() > best.depthTier()
}

// The full card and the compact notification must give the same reason
// for a reference. A source conflict does not itself relax any filter.
func (v appraisalView) comparisonLabel(r appraisalRound) string {
	if r.Role != "reference" && len(r.Filters) >= v.FullFilterCount {
		for _, seen := range v.Rounds {
			if seen.Special != "" || seen.PossibleRune {
				return "同效果參考"
			}
		}
	}
	return r.referenceLabel()
}

func (r appraisalRound) referenceLabel() string {
	if r.Role != "reference" {
		return "寬鬆參考"
	}
	switch r.Basis {
	case "secondary":
		return "次要詞參考"
	case "overlap":
		return "同型詞參考"
	}
	panel := len(r.Filters) > 0
	for _, f := range r.Filters {
		if f.Key == "ilvl" {
			return "物等參考"
		}
		panel = panel && (f.Key == "ar" || f.Key == "ev" || f.Key == "es")
	}
	if panel {
		return "面板參考"
	}
	if len(r.Filters) == 1 {
		return "單詞參考"
	}
	return "條件參考"
}

func (r appraisalRound) depthTier() int {
	if r.Comparable >= 5 {
		return 3
	}
	if r.Comparable >= 3 {
		return 2
	}
	return 1
}

func appraisalError(code string, wait int) string {
	switch code {
	case "NO_MATCH":
		return "沒有合適的詞綴組合"
	case "NO_BASE":
		return "基底或版本無法確認"
	case "SOURCE":
		return "工藝、破裂或符文效果未能核對，需複核"
	case "VOCAB":
		return "本機詞綴字典不可用"
	case "ROLLS":
		return "未見傳奇擲值範圍，請按 F8 進階複製"
	case "WEIGHTS", "MODEL":
		return "本機詞綴權重表暫時不可用"
	case "TIMEOUT":
		return "本次查詢已逾時"
	case "BRIDGE":
		return "查價服務回應無效"
	case "PARTIAL":
		return "樣本不全，已停止查詢"
	case "NO_OFFERS":
		return "各組條件均無掛單"
	case "NO_COMPARABLE":
		return "沒有同類可比的掛單"
	}
	return (Response{Error: code, Wait: wait}).price(Item{}, "").Price
}

func (r appraisalRound) sampledTime() string {
	if r.SampledAt == 0 {
		return ""
	}
	s := time.Unix(r.SampledAt, 0).Local().Format("15:04:05")
	if r.Reused {
		return "快取 " + s
	}
	return s
}

// Make a fresh immutable snapshot for each progress update and the final
// card. In particular do not share a goroutine's growing slice with GDI.
func (v appraisalView) card(it Item, progress, reference string) Card {
	v.Rounds = append([]appraisalRound(nil), v.Rounds...)
	v.SelectedRequestID, v.ComparisonOnlyID = "", ""
	special := ""
	possibleRune := false
	for _, r := range v.Rounds {
		possibleRune = possibleRune || r.PossibleRune
		special += r.Special
		if !r.refinement() {
			v.FullFilterCount = max(v.FullFilterCount, len(r.Filters))
		}
	}
	if special != "" || possibleRune {
		// A later round can reveal a provenance conflict even when the
		// selected, stricter round contains only ordinary listings.
		for i := range v.Rounds {
			r := &v.Rounds[i]
			r.ComparisonOnly = true
			if len(r.cappedOffers) > 0 {
				r.Versions, r.Price = currencyQuotes(r.cappedOffers, false)
				r.cappedOffers = nil
			}
			r.LowD, r.MedianD, r.HighD, r.CeilingD, r.Uncapped = 0, 0, 0, 0, nil
		}
	}
	c := Card{Title: it.title(), Source: "詞綴比價", Reference: reference, appraisal: &v}
	if chosen := selectedRound(v.Rounds); chosen != nil {
		// An untagged line can match more than one market domain. State
		// the interpretation used by the query, including on small cards.
		if len(chosen.Effects) > 0 || special != "" || possibleRune {
			c.Source = "詞綴比價 · 同效果"
		} else if !it.Advanced && (it.trace.source == memorySource || it.trace.source == "ocr") {
			for _, f := range chosen.Filters {
				if strings.HasPrefix(f.Key, "x") {
					c.Source = "詞綴比價 · 按一般詞查"
					break
				}
			}
		}
		if special != "" || possibleRune {
			v.ComparisonOnlyID = chosen.RequestID
			c.Notice = true
			label := v.comparisonLabel(*chosen)
			c.Price, c.Detail = label+"  ·  "+chosen.Price, chosen.Detail
			if special == "" {
				c.Note = "數值可能來自符文  ·  不納入估值"
				return c
			}
			var names []string
			for _, entry := range []struct{ prefix, name string }{{"c", "工藝"}, {"d", "褻瀆"}, {"e", "附魔"}, {"f", "破裂"}, {"r", "符文"}} {
				if strings.Contains(special, entry.prefix) {
					names = append(names, entry.name)
				}
			}
			c.Note = "掛單含" + strings.Join(names, "、") + "  ·  不納入估值"
			return c
		}
		if chosen.Role == "reference" {
			v.ComparisonOnlyID = chosen.RequestID
			c.Notice = true
			label := chosen.referenceLabel()
			c.Price, c.Detail = label+"  ·  "+chosen.Price, chosen.Detail
			why := "僅比較列出的條件"
			switch label {
			case "物等參考":
				why = "同底材與稀有度，未比較詞綴"
			case "面板參考":
				why = "只比較防禦面板"
			case "單詞參考":
				why = "只比較一條詞綴"
			case "次要詞參考":
				why = "只比較次要詞"
			case "同型詞參考":
				why = "與固定詞同型，僅取較低值"
			}
			c.Note = why + "  ·  不納入估值"
			return c
		}
		if len(chosen.Filters) < v.FullFilterCount {
			v.ComparisonOnlyID = chosen.RequestID
			c.Notice = true
			c.Price = "寬鬆參考  ·  " + chosen.Price
			c.Detail = chosen.Detail
			c.Note = "缺同組掛單，僅供比較  ·  不納入估值"
			if progress != "" {
				c.Note = progress
			} else if v.Reason != "" {
				c.Note += "  ·  查詢未完成"
			}
			return c
		}
		v.SelectedRequestID = chosen.RequestID
		c.Price = chosen.Price
		c.Detail = chosen.Detail
		c.Note = "官方低掛  ·  非成交價"
		if chosen.Strategy == buyerStrategy {
			c.Note = "分散取樣  ·  中間 50% 掛價  ·  非成交價"
			if len(chosen.Uncapped) > 0 {
				c.Note = "依同幣別第三低的較優賣家掛價封頂  ·  非成交價"
			} else if chosen.LowD == 0 {
				c.Note = "匯率不全  ·  顯示原幣，未納入估值"
			} else if chosen.UnknownSellers > 0 {
				c.Note = "部分賣家不明  ·  中間 50% 掛價  ·  需複核"
			}
		}
		if len(chosen.Versions) > 1 {
			c.Note = "各幣分開取樣  ·  不足 5 筆列原價  ·  非成交價"
			if chosen.Comparable >= 5 && chosen.LowD == 0 {
				c.Note = "各幣分開取樣  ·  匯率不全，未納入估值"
			}
		}
		if chosen.Comparable < 5 {
			c.Note = "樣本少，僅列原幣掛價  ·  需複核"
		}
		if chosen.needsReview() && chosen.LowD > 0 {
			c.Note = "封頂後中位數減半或更低  ·  需複核"
		}
		for _, r := range v.Rounds {
			if chosen.Strategy != buyerStrategy && r.Sampled > r.Comparable+r.Repeated {
				c.Note = "已排除額外強詞  ·  " + c.Note
				break
			}
		}
	} else {
		c.Price = "需複核"
		c.Detail = "沒有足夠可比資料，未採用基底價"
		c.Note = "暫無可用估值"
		c.Notice = true
	}
	if progress != "" {
		c.Note = progress
		if v.SelectedRequestID == "" {
			c.Price = progress
			c.Detail = "僅比較已核對的詞綴條件"
			if len(v.Rounds) == 0 {
				c.Note = "查詢完成後顯示 80 秒"
			}
			c.Notice = false
		}
	} else if v.Reason != "" {
		wait := 0
		if n := len(v.Rounds); n > 0 {
			wait = v.Rounds[n-1].Wait
		}
		msg := appraisalError(v.Reason, wait)
		if it.noCopyKey && v.Reason == "ROLLS" {
			msg = "未見傳奇擲值範圍，僅供同版比較"
		}
		if c.Notice && len(v.Rounds) == 0 {
			c.Detail = msg
			c.Note = "未取得可比掛價  ·  不納入估值"
		} else if c.Notice {
			c.Detail = msg
			c.Note = "需複核  ·  " + msg
		} else if last := v.Rounds[len(v.Rounds)-1]; last.Error != "" || last.Partial {
			c.Note = "已保留先前掛價  ·  非成交價"
		} else {
			c.Note = msg + "  ·  保留已完成掛價"
		}
	}
	return c
}
