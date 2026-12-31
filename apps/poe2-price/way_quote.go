package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// The reference is separate even when shown directly under a selected
// official round. The overlay never averages prices across providers.
type wayLine struct {
	label, stamp, price string
}
type wayDisplay struct {
	requestID, caption string
	lines              []wayLine
	primary, diverged  bool
	ratio              float64
}

func (q wayRequest) description() string {
	switch q.Kind {
	case "base":
		desc := "白裝底材  ·  物等 " + wayBand(q.Level)
		switch q.Variant {
		case "socket":
			desc += fmt.Sprintf("  ·  額外插槽（共 %d 孔）", *q.Sockets)
		case "q24", "q27":
			desc += "  ·  品質 ≥ " + q.Variant[1:] + "%"
		}
		return desc
	case "unique":
		if q.Variant == "corrupted" {
			return "同名同底  ·  已汙染"
		}
		return "同名同底  ·  未汙染"
	case "lineage":
		return "族裔輔助寶石"
	default:
		return "交易所"
	}
}

func (q wayRequest) label(row wayRow) string {
	if q.Kind != "unique" {
		return q.description()
	}
	if len(row.Conditions) == 0 {
		if q.Name == "Prism of Belief" {
			return q.description() + "  ·  未比對技能"
		}
		return q.description() + "  ·  不限詞綴"
	}
	var parts []string
	for _, c := range row.Conditions {
		roll := (*q.Rolls)[*c.Index]
		t := roll.Template
		switch t {
		case "#最大符文保護":
			t = "符文保護 #"
		case "增加#%護甲值":
			t = "護甲 +#%"
		case "你受到來自格擋擊中的#%傷害":
			t = "格擋承傷 #%"
		}
		n := fmtNum(*c.Min)
		if *c.Min != *c.Max {
			n += "–" + fmtNum(*c.Max)
		}
		parts = append(parts, strings.Replace(t, "#", n, 1))
	}
	return strings.Join(parts, "  ·  ")
}

func (w wayQuote) price(row wayRow, quantity int) string {
	ex := row.Ex * float64(quantity)
	d := ex / w.ExPerDiv
	if w.Hour != 0 {
		return decimal(d, 6) + " D  ≈  " + fmtNum(ex) + " E"
	}
	if d >= 1 {
		return fmtNum(d) + " D"
	}
	return fmtNum(ex) + " E"
}

func (r wayResult) display(it Item) *wayDisplay {
	q, w := r.req, r.quote
	d := &wayDisplay{requestID: q.ID, caption: q.description()}
	if w.Hour != 0 {
		label := d.caption
		if it.Stack > 1 {
			label += "  ·  每個 " + decimal(w.Rows[0].Ex/w.ExPerDiv, 7) + " D"
		}
		stamp := time.Unix(w.Hour, 0).Local().Format("01/02 15:04") + " 截止  ·  24h 量 " + fmtNum(w.Volume)
		d.lines = []wayLine{{label, stamp, w.price(w.Rows[0], it.Stack)}}
		return d
	}
	if q.Kind == "unique" {
		switch w.Groups {
		case "MATCH":
			d.caption += fmt.Sprintf("  ·  %d 組詞綴中位數", len(w.Rows)-1)
		case "NO_ROLLS":
			d.caption += "  ·  未取得擲值範圍"
		case "NO_GROUP":
			d.caption += "  ·  無相符詞綴組"
		default:
			d.caption += "  ·  詞綴分組暫不可用"
		}
		if q.Name == "Prism of Belief" && w.Groups != "MATCH" {
			d.caption = q.description() + "  ·  未比對技能"
		}
	}
	// Keep the all-rolls median last. Buckets can share listings.
	// Never aggregate their sample counts or sort by price.
	for i := 1; i <= len(w.Rows); i++ {
		row := w.Rows[i%len(w.Rows)]
		date := strings.ReplaceAll(row.Last[5:], "-", "/")
		if row.First != row.Last {
			date = strings.ReplaceAll(row.First[5:], "-", "/") + "–" + date
		}
		stamp := fmt.Sprintf("%s  ·  %d 筆掛單中位數", date, row.N)
		d.lines = append(d.lines, wayLine{q.label(row), stamp, w.price(row, 1)})
	}
	return d
}

func (d wayDisplay) price() string {
	n := len(d.lines)
	if n > 1 {
		n--
	}
	parts := make([]string, 0, n)
	for _, line := range d.lines[:n] {
		parts = append(parts, line.price)
	}
	return strings.Join(parts, " / ")
}

func (r wayResult) merge(it Item, original Card, final bool) Card {
	if r.quote == nil {
		if final && original.Notice && original.Reference == "" && r.code != "" && r.code != "CANCELLED" {
			reason := map[string]string{"NO_MATCH": "無同版行情", "THIN": "樣本不足", "STALE": "行情過期", "LIMIT": "暫時限流", "AMBIGUOUS": "版本不明", "TIMEOUT": "查詢逾時"}[r.code]
			if reason == "" {
				reason = "參考資料暫不可用"
			}
			original.Reference = "POE2WAY  ·  " + reason
		}
		return original
	}
	w := r.quote
	d := r.display(it)
	c := original
	c.way = d
	// A valid selected group, an existing loose comparison, and the last
	// successful SQLite result all retain their original provenance.
	if c.CachedFrom != "" || c.appraisal != nil && (c.appraisal.SelectedRequestID != "" || c.appraisal.ComparisonOnlyID != "") {
		return c
	}
	radar := c.Source == "Radar 參考價"
	if final && !radar && !c.Notice && c.Price != "" {
		if w.Hour != 0 && c.unitD > 0 && c.Source == "通貨交易所" {
			other := w.Rows[0].Ex / w.ExPerDiv
			ratio := math.Max(c.unitD, other) / math.Min(c.unitD, other)
			if ratio >= 2 {
				d.diverged = true
				d.ratio = ratio
				c.Notice = true
				c.Source = "poe.ninja 交易所"
				c.Reference = "兩站相差約 " + decimal(ratio, 1) + " 倍  ·  需複核，未納入估值"
			} else {
				// A matching second source is in the response journal.
				// Keep a routine exchange check compact.
				c.way = nil
			}
			return c
		}
		return c
	}
	d.primary = true
	c.Source = "POE2WAY 參考"
	c.Title = it.title()
	if it.Stack > 1 {
		c.Title = fmt.Sprintf("%s   × %d", it.Name, it.Stack)
	}
	c.Notice = true
	c.Price = d.price()
	c.Detail = d.caption
	c.unitD, c.subtotalD, c.retrievedAt = 0, 0, ""
	if radar {
		c.Reference = "Radar  ·  " + original.Price
	}
	if !final {
		c.Note = "僅供參考  ·  正在更新主報價"
		return c
	}
	reason := original.Price
	if radar {
		reason = original.Note
	}
	if c.appraisal != nil {
		reason = original.Detail
	}
	if w.Groups == "NO_ROLLS" && !it.Advanced {
		reason = "未比對詞綴數值  ·  僅供同版比較"
		if !it.noCopyKey {
			reason = "未比對詞綴數值  ·  單按 F8 取得進階資料"
		}
	}
	if r.req.Name == "Prism of Belief" && w.Groups != "MATCH" {
		reason = "技能會影響價格，僅供比較"
	}
	if it.Rarity == "magic" || it.Rarity == "rare" {
		c.Source = "POE2WAY 底材參考"
		c.Detail = "僅白裝底材，未計詞綴"
		reason = "僅白裝底材，未計詞綴  ·  " + reason
	}
	c.Note = "不納入估值"
	if reason != "" {
		c.Note = reason + "  ·  " + c.Note
	}
	return c
}

// The same wrap decisions drive measurement and GDI. Leave room for the
// longer dual-unit exchange amount and the original sample timestamp.
func (line wayLine) layout() (int32, []string) {
	if strings.Contains(line.price, "≈") {
		return 357, wrapCaption(line.label, 29)
	}
	return 469, wrapCaption(line.label, 40)
}
func (line wayLine) height() int32 {
	_, lines := line.layout()
	return int32(len(lines))*25 + 28
}
func (w wayDisplay) height() int32 {
	var n int32
	if !w.primary {
		n = 30
	}
	for _, line := range w.lines {
		n += line.height()
	}
	return n
}
