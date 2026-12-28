package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Keep the sample size and boundary evidence for each actual ask currency.
// These entries never stand for an exchange-rate equivalent.
type currencyQuote struct {
	Currency       string  `json:"currency"`
	Count          int     `json:"count"`
	Price          string  `json:"price"`
	Capped         bool    `json:"capped,omitempty"`
	Wide           bool    `json:"wide,omitempty"`
	Ceiling        float64 `json:"ceiling,omitempty"`
	UncappedMedian float64 `json:"uncappedMedian,omitempty"`
}

type priceSample struct {
	low, mid, high, ceiling float64
	uncapped                []float64
}

// A seller can supply at most one Better flag in the bridge. Require
// three independent better asks and a band-sized sample in the same currency.
func nativeCeilings(offers []Offer) map[string]float64 {
	counts := map[string]int{}
	better := map[string][]float64{}
	for _, o := range offers {
		counts[o.Currency]++
		if o.Better {
			better[o.Currency] = append(better[o.Currency], o.Amount)
		}
	}
	caps := map[string]float64{}
	for code, asks := range better {
		if counts[code] >= 5 && len(asks) >= 3 {
			sort.Float64s(asks)
			caps[code] = asks[2]
		}
	}
	return caps
}

func quartiles(values []float64) [3]float64 {
	sort.Float64s(values)
	var result [3]float64
	for q := range result {
		n := (len(values) - 1) * (q + 1)
		i := n / 4
		result[q] = values[i] + (values[i+1]-values[i])*float64(n%4)/4
	}
	return result
}

// The D projection clips each ask only against its own native ceiling before
// conversion. There is no single D ceiling across different currencies.
// Both quartiles use copies, leaving journal order and amounts intact.
func sampleBand(offers []Offer, buyer bool, rates map[string]float64, inD bool) (priceSample, bool) {
	var band priceSample
	if len(offers) < 5 {
		return band, false
	}
	var caps map[string]float64
	if buyer {
		caps = nativeCeilings(offers)
	}
	values, original := make([]float64, len(offers)), make([]float64, len(offers))
	for i, o := range offers {
		rate := 1.0
		if inD && o.Currency != "divine" {
			rate = rates[o.Currency]
		}
		n := o.Amount * rate
		if !inD && o.Currency != offers[0].Currency || !(n > 0) || math.IsInf(n, 0) {
			return priceSample{}, false
		}
		original[i], values[i] = n, n
		if cap := caps[o.Currency]; cap > 0 {
			values[i] = min(o.Amount, cap) * rate
			if i == 0 {
				band.ceiling = cap * rate
			}
		}
		if o.Currency != offers[0].Currency {
			band.ceiling = 0
		}
	}
	current, raw := quartiles(values), quartiles(original)
	band.low, band.mid, band.high = current[0], current[1], current[2]
	if current != raw {
		band.uncapped = raw[:]
	}
	return band, true
}

func shortUnit(id string) string {
	if short := shortCurrencies[id]; short != "" {
		return short
	}
	return currencyName(id)
}

func nativeQuote(offers []Offer, buyer, multiple bool) currencyQuote {
	q := currencyQuote{Currency: offers[0].Currency, Count: len(offers)}
	unit := shortUnit(q.Currency)
	if b, ok := sampleBand(offers, buyer, nil, false); ok {
		q.Ceiling = b.ceiling
		if len(b.uncapped) > 0 {
			q.Capped, q.UncappedMedian = true, b.uncapped[1]
		}
		a, z := bandAmount(b.low), bandAmount(b.high)
		q.Price = "≈ " + a
		if q.Capped && b.low == b.high {
			q.Price = "≤ " + a
		}
		if a != z {
			q.Price += "–" + z
		}
		q.Price += " " + unit
		return q
	}
	lo, hi := offers[0].Amount, offers[0].Amount
	for _, o := range offers[1:] {
		lo, hi = min(lo, o.Amount), max(hi, o.Amount)
	}
	q.Wide = len(offers) >= 3 && hi >= 3*lo
	q.Price = formatAsks(offers, multiple)
	return q
}

func currencyQuotes(offers []Offer, buyer bool) ([]currencyQuote, string) {
	byCurrency := map[string][]Offer{}
	var order []string
	for _, o := range offers {
		if len(byCurrency[o.Currency]) == 0 {
			order = append(order, o.Currency)
		}
		byCurrency[o.Currency] = append(byCurrency[o.Currency], o)
	}
	var versions []currencyQuote
	var prices []string
	for _, id := range order {
		q := nativeQuote(byCurrency[id], buyer, len(order) > 1)
		versions = append(versions, q)
		line := q.Price
		if len(order) > 1 {
			line += fmt.Sprintf("  (%d 筆)", q.Count)
		}
		prices = append(prices, line)
	}
	return versions, strings.Join(prices, "\n")
}

func (q currencyQuote) needsReview() bool {
	return q.Capped && q.Ceiling > 0 && q.UncappedMedian >= 2*q.Ceiling
}

func (q currencyQuote) caption() string {
	what := "原價"
	switch {
	case q.Capped:
		what = "已封頂"
	case q.Wide:
		what = "價差大"
	case q.Count >= 5:
		what = "中間 50%"
	}
	return fmt.Sprintf("%d 筆  ·  %s", q.Count, what)
}
