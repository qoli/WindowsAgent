package main

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Preserve the original offer order in the response event. This projection
// is immutable after publication to the Windows thread. Each range comes
// from one official query and at most five listings.
type appraisalRound struct {
	appraisalStep
	RequestID  string  `json:"requestId"`
	Attempt    int     `json:"attempt"`
	Total      int     `json:"total"`
	Sampled    int     `json:"sampled"`
	Examined   int     `json:"examined,omitempty"`
	Comparable int     `json:"comparable"`
	SampledAt  int64   `json:"sampledAt,omitempty"`
	Reused     bool    `json:"reused"`
	Partial    bool    `json:"partial"`
	Error      string  `json:"error,omitempty"`
	Wait       int     `json:"wait,omitempty"`
	Price      string  `json:"price"`
	LowD       float64 `json:"lowD,omitempty"`
	HighD      float64 `json:"highD,omitempty"`
}

type appraisalView struct {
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
	// Coalesce equal asks, never turn a sparse sample into a min-max range.
	var order []Offer
	counts := make(map[Offer]int)
	for _, o := range offers {
		if counts[o] == 0 {
			order = append(order, o)
		}
		counts[o]++
	}
	parts := make([]string, 0, len(order))
	for _, o := range order {
		unit := currencyName(o.Currency)
		if short := shortCurrencies[o.Currency]; short != "" && len(order) > 2 {
			unit = short
		}
		s := strconv.FormatFloat(o.Amount, 'f', -1, 64) + " " + unit
		if counts[o] > 1 {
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
	row := appraisalRound{appraisalStep: step, Attempt: req.Round, RequestID: req.ID, Total: r.Total,
		Sampled: len(r.Offers), SampledAt: r.SampledAt, Reused: r.Reused, Partial: r.Partial, Error: r.Error, Wait: r.Wait}
	var comparable []Offer
	for _, o := range r.Offers {
		if !o.Extra {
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
		row.Price = "全有額外強詞，未採用"
	case row.Comparable < 5:
		row.Price = nativePrices(comparable)
	default:
		var values []float64
		for _, o := range comparable {
			fx := rates[o.Currency]
			if o.Currency == "divine" {
				fx = 1
			}
			n := o.Amount * fx
			if !(n > 0) || math.IsInf(n, 0) {
				row.Price = nativePrices(comparable)
				return row
			}
			values = append(values, n)
		}
		sort.Float64s(values)
		row.LowD, row.HighD = values[1], values[3]
		low, high, unit := row.LowD, row.HighD, " D"
		if e := rates["exalted"]; row.HighD < 1 && e > 0 && e < 1e10 {
			low, high, unit = low/e, high/e, " E"
		}
		a, b := bandAmount(low), bandAmount(high)
		row.Price = "≈ " + a
		if a != b {
			row.Price += "–" + b
		}
		row.Price += unit
	}
	return row
}

func (r appraisalRound) caption() string {
	if r.Error != "" {
		return "本輪未完成"
	}
	if r.Examined > 0 {
		return fmt.Sprintf("同級 %d  ·  可比 %d", r.Total, r.Comparable)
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
		if best == nil || len(r.Filters) > len(best.Filters) ||
			len(r.Filters) == len(best.Filters) && r.depthTier() > best.depthTier() {
			best = r
		}
	}
	return best
}

func (r appraisalRound) depthTier() int {
	if r.Comparable == 5 {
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
	case "VOCAB":
		return "本機詞綴字典不可用"
	case "ROLLS":
		return "未見傳奇擲值範圍，請按 F8 進階複製"
	case "MODEL":
		return "本機選詞模型暫時不可用"
	case "TIMEOUT":
		return "本次查詢已逾時"
	case "BRIDGE":
		return "查價服務回應無效"
	case "PARTIAL":
		return "樣本不全，已停止查詢"
	case "NO_OFFERS":
		return "各組條件均無掛單"
	case "NO_COMPARABLE":
		return "只有額外強詞的掛單"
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
	for _, r := range v.Rounds {
		v.FullFilterCount = max(v.FullFilterCount, len(r.Filters))
	}
	c := Card{Title: it.title(), Source: "智能比價", Reference: reference, appraisal: &v}
	if chosen := selectedRound(v.Rounds); chosen != nil {
		if len(chosen.Filters) < v.FullFilterCount {
			v.ComparisonOnlyID = chosen.RequestID
			c.Notice = true
			c.Price = "寬鬆參考  ·  " + chosen.Price
			c.Detail = chosen.Detail
			c.Note = "缺同組掛單，僅供比較"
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
		if chosen.Comparable < 5 {
			c.Note = "樣本少，僅列原幣掛價  ·  需複核"
		}
		for _, r := range v.Rounds {
			if r.Sampled > r.Comparable {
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
