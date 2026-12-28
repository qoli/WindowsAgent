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
	Currency string `json:"currency"`
	Count    int    `json:"count"`
	Price    string `json:"price"`
	Capped   bool   `json:"capped,omitempty"`
	Wide     bool   `json:"wide,omitempty"`
}

type priceSample struct {
	low, mid, high, ceiling float64
	uncapped                []float64
}

// Interpolate on a sorted copy. The full sample in the journal keeps its
// official order. The caller either supplies one native currency or asks
// to reproduce the common D amounts using a single rates snapshot.
func sampleBand(offers []Offer, buyer bool, rates map[string]float64, inD bool) (priceSample, bool) {
	var band priceSample
	if len(offers) < 5 {
		return band, false
	}
	values, better := make([]float64, 0, len(offers)), []float64{}
	for _, o := range offers {
		n := o.Amount
		if inD && o.Currency != "divine" {
			n *= rates[o.Currency]
		}
		if !inD && o.Currency != offers[0].Currency || !(n > 0) || math.IsInf(n, 0) {
			return band, false
		}
		values = append(values, n)
		if buyer && o.Better {
			better = append(better, n)
		}
	}
	sort.Float64s(values)
	quartile := func(q int) float64 {
		n := (len(values) - 1) * q
		i := n / 4
		return values[i] + (values[i+1]-values[i])*float64(n%4)/4
	}
	band.low, band.mid, band.high = quartile(1), quartile(2), quartile(3)
	// The bridge marks at most one better ask per known seller.
	if len(better) >= 2 {
		sort.Float64s(better)
		band.ceiling = better[1]
		if band.ceiling < band.high {
			band.uncapped = []float64{band.low, band.mid, band.high}
			band.low = min(band.low, band.ceiling)
			band.mid = min(band.mid, band.ceiling)
			band.high = band.ceiling
		}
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
		q.Capped = len(b.uncapped) > 0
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
