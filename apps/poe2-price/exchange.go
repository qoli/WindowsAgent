package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Match the public poe2-exchange client's scope: the network receives the
// league and category only. Unit prices are primaryValue in Divine Orbs.
type exchangeTable struct {
	Fetched time.Time `json:"-"`
	Core    struct {
		Primary string
		Rates   struct{ Chaos, Exalted float64 }
	}
	Items []struct{ ID, Name string }
	Lines []struct {
		ID           string
		PrimaryValue float64
	}
}

var exchangeGroups = map[string]bool{
	"Currency": true, "Runes": true, "Essences": true, "SoulCores": true,
	"UncutGems": true, "Ritual": true, "Idols": true, "Fragments": true,
	"Breach": true, "Delirium": true, "Verisium": true, "Forgemarks": true,
	"Abyss": true, "Expedition": true, "LineageSupportGems": true,
}

func (e *Engine) exchangeRates(ctx context.Context, group string) (*exchangeTable, error) {
	if !exchangeGroups[group] {
		return nil, errors.New("exchange category")
	}
	e.exchangeMu.Lock()
	defer e.exchangeMu.Unlock()
	if table := e.exchanges[group]; table != nil && time.Since(table.Fetched) < 3*time.Minute {
		return table, nil
	}
	params := url.Values{"league": {e.Config.League}, "type": {group}}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://poe.ninja/poe2/api/economy/exchange/current/overview?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	client := http.Client{Timeout: 9 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("exchange HTTP %d", res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, (4<<20)+1))
	var x exchangeTable
	if err != nil || len(raw) > 4<<20 || json.Unmarshal(raw, &x) != nil || len(x.Lines) == 0 || len(x.Items) == 0 ||
		x.Core.Primary != "divine" || x.Core.Rates.Exalted <= 0 || x.Core.Rates.Chaos <= 0 {
		return nil, errors.New("invalid exchange table")
	}
	x.Fetched = time.Now()
	if e.exchanges == nil {
		e.exchanges = map[string]*exchangeTable{}
	}
	e.exchanges[group] = &x
	return &x, nil
}
func (x *exchangeTable) rate(en string) (float64, bool) {
	id := ""
	for _, i := range x.Items {
		if !strings.EqualFold(i.Name, en) {
			continue
		}
		if i.ID == "" || id != "" {
			return 0, false
		}
		id = i.ID
	}
	if id == "" {
		return 0, false
	}
	value := 0.0
	for _, p := range x.Lines {
		if p.ID != id {
			continue
		}
		if value > 0 || p.PrimaryValue <= 0 || p.PrimaryValue >= 1e10 || math.IsNaN(p.PrimaryValue) {
			return 0, false
		}
		value = p.PrimaryValue
	}
	return value, value > 0
}

// Include exact public currency IDs only. An absent or ambiguous rate
// leaves the original asking price intact and its conversion unknown.
func (x *exchangeTable) addRates(details map[string]any, offers []Offer) {
	if x == nil || x.Core.Primary != "divine" || time.Since(x.Fetched) > 3*time.Minute {
		return
	}
	wanted := map[string]bool{}
	for _, offer := range offers {
		wanted[offer.Currency] = true
	}
	seen := map[string]bool{}
	rates := map[string]float64{}
	for _, line := range x.Lines {
		id, n := line.ID, line.PrimaryValue
		if _, known := currencyNames[id]; (!known && !wanted[id]) || !validCurrency.MatchString(id) || id == "divine" {
			continue
		}
		if !seen[id] && n > 0 && n < 1e10 {
			rates[id] = n
		} else {
			delete(rates, id)
		}
		seen[id] = true
	}
	if len(rates) > 0 {
		details["rates"] = rates
		details["ratesAt"] = x.Fetched.Format(time.RFC3339Nano)
	}
}
func decimal(n float64, digits int) string {
	if n > 0 && n < math.Pow10(-digits) {
		return "<" + strconv.FormatFloat(math.Pow10(-digits), 'f', digits, 64)
	}
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(n, 'f', digits, 64), "0"), ".")
}
func (x *exchangeTable) card(it Item, en, league string) Card {
	unit, ok := x.rate(en)
	if !ok || it.Stack < 1 {
		return hint(it, "這項通貨暫無交易所報價", "無法確認唯一的交易所匯率")
	}
	total := unit * float64(it.Stack)
	detail := "每個 " + decimal(unit, 7) + " D"
	if unit < 1 {
		detail += "   ·   1 D ≈ " + decimal(1/unit, 2) + " 個"
	}
	return Card{
		Source: "通貨交易所", Title: fmt.Sprintf("%s   × %d", it.Name, it.Stack),
		unitD: unit, subtotalD: total, retrievedAt: x.Fetched.Format(time.RFC3339Nano),
		Price: "≈ " + decimal(total, 5) + " D", Detail: detail,
		Reference: "估值約 " + fmtNum(total*x.Core.Rates.Exalted) + " 崇高石   ·   不含金幣手續費",
		Note:      "poe.ninja   ·   " + x.Fetched.Local().Format("15:04:05") + " 讀取   ·   " + league,
	}
}

func (e *Engine) currency(ctx context.Context, it Item) Card {
	// Radar metadata can identify the exchange category of e.g. an essence.
	// Its quote is never used to price a currency.
	en, category := "", "Currency"
	v, matched := e.variant(it)
	if matched {
		en = v.BaseEN
	}
	if e.mu.TryLock() {
		if e.export != nil {
			row, n := e.export.match(it)
			if n == 1 && exchangeGroups[row.Type] && row.Name != "" && (en == "" || strings.EqualFold(en, row.Name)) {
				category, en = row.Type, row.Name
			}
		}
		e.mu.Unlock()
	}
	if en == "" {
		return hint(it, "無法確認交易所品項", "通貨名稱或分類無唯一匹配")
	}
	// The alloy recipes in the Forgemarks panel produce Verisium items.
	// This mapping also works before the public Radar table has arrived.
	if strings.HasSuffix(en, " Alloy") {
		category = "Verisium"
	} else if strings.HasPrefix(en, "Thaumaturgic Flux (Level ") || strings.HasSuffix(en, " Flux") {
		category = "Expedition"
	} else if uncutRE.MatchString(key(en)) {
		category = "UncutGems"
	}
	return e.exchangePrice(ctx, it, en, category)
}

func (e *Engine) exchangePrice(ctx context.Context, it Item, en, category string) Card {
	it.trace.event("query", map[string]any{"provider": "poe.ninja Exchange", "name": en, "category": category, "quantity": it.Stack})
	table, err := e.exchangeRates(ctx, category)
	if err != nil {
		it.trace.event("failure", map[string]any{"provider": "poe.ninja Exchange", "reason": "no valid table"})
		return hint(it, "通貨交易所暫時無法讀取", "請確認 poe.ninja 連線及聯盟設定")
	}
	if unit, ok := table.rate(en); ok {
		details := map[string]any{"provider": "poe.ninja Exchange", "name": en, "category": category, "quantity": it.Stack, "unitD": unit, "subtotalD": unit * float64(it.Stack), "retrievedAt": table.Fetched.Format(time.RFC3339Nano)}
		if category == "Currency" && e.Config.LogQuotes {
			table.addRates(details, nil)
		}
		it.trace.event("response", details)
	} else {
		it.trace.event("failure", map[string]any{"provider": "poe.ninja Exchange", "reason": "missing or ambiguous rate"})
	}
	return table.card(it, en, e.Config.League)
}
