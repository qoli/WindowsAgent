package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

type wayCondition struct {
	// Index and Min may legitimately be zero. Omission is not evidence.
	Index *int     `json:"index"`
	Stat  string   `json:"stat"`
	Min   *float64 `json:"min"`
	Max   *float64 `json:"max"`
}
type wayRow struct {
	Ex         float64        `json:"ex"`
	N          int            `json:"n,omitempty"`
	Low        float64        `json:"low,omitempty"`
	High       float64        `json:"high,omitempty"`
	First      string         `json:"first,omitempty"`
	Last       string         `json:"last,omitempty"`
	Conditions []wayCondition `json:"conditions,omitempty"`
}
type wayQuote struct {
	Kind         string   `json:"kind"`
	Name         string   `json:"name"`
	Base         string   `json:"base"`
	Variant      string   `json:"variant"`
	Fetched      int64    `json:"fetched"`
	Cached       bool     `json:"cached"`
	ExPerDiv     float64  `json:"exPerDiv"`
	Day          string   `json:"day,omitempty"`
	Hour         int64    `json:"hour,omitempty"`
	Volume       float64  `json:"volume,omitempty"`
	Band         string   `json:"band,omitempty"`
	Groups       string   `json:"groups,omitempty"`
	GroupsAt     int64    `json:"groupsAt,omitempty"`
	GroupsCached bool     `json:"groupsCached,omitempty"`
	Rows         []wayRow `json:"rows"`
}

func wayBand(level int) string {
	switch {
	case level >= 83:
		return "83+"
	case level >= 80:
		return []string{"80", "81", "82"}[level-80]
	case level >= 75:
		return "75-79"
	default:
		return "<75"
	}
}

var wayStat = regexp.MustCompile(`^(explicit|implicit)\.stat_[0-9]{1,10}$`)

func wayFailure(s string) bool {
	switch s {
	case "REQUEST", "AMBIGUOUS", "NO_MATCH", "STALE", "DATA", "HTTP", "NETWORK", "THIN", "STORE", "LIMIT", "TIMEOUT", "CANCELLED":
		return true
	}
	return false
}

func (w wayQuote) valid(q wayRequest, now time.Time) bool {
	unix := now.Unix()
	if w.Kind != q.Kind || w.Name != q.Name || w.Base != q.Base || w.Variant != q.Variant ||
		w.ExPerDiv <= 0 || w.ExPerDiv >= 1e10 || w.Fetched > unix+5 || unix-w.Fetched > 10800 ||
		len(w.Rows) < 1 || len(w.Rows) > 4 {
		return false
	}
	first := w.Rows[0]
	if w.Kind != "unique" && (len(w.Rows) != 1 || w.Groups != "" || w.GroupsAt != 0 || w.GroupsCached) {
		return false
	}
	if w.Kind == "exchange" || w.Kind == "lineage" {
		return unix-w.Fetched <= 3600 && w.Hour%3600 == 0 && w.Hour <= unix+65 && unix-w.Hour <= 7200 &&
			w.Volume > 0 && w.Volume < 1e15 && w.Day == "" && w.Band == "" &&
			first.Ex > 0 && first.Ex < 1e10 && first.N == 0 && first.High == 0 && first.Low == 0 &&
			first.First == "" && first.Last == "" && len(first.Conditions) == 0
	}
	if w.Hour != 0 || w.Volume != 0 || len(first.Conditions) != 0 {
		return false
	}
	asof, err := time.Parse(time.DateOnly, w.Day)
	today := now.UTC().Truncate(24 * time.Hour)
	if err != nil || asof.After(today) || today.Sub(asof) > 24*time.Hour {
		return false
	}
	window := 7
	switch w.Kind {
	case "base":
		if w.Band != wayBand(q.Level) {
			return false
		}
		window = 14
	case "unique":
		if w.Band != "" || q.Rolls == nil || (len(w.Rows) > 1) != (w.Groups == "MATCH") ||
			(w.Groups == "NO_ROLLS") != (len(*q.Rolls) == 0) || (w.Groups != "MATCH" && w.Groups != "NO_GROUP" && w.Groups != "NO_ROLLS" && !wayFailure(w.Groups)) {
			return false
		}
		if w.GroupsAt != 0 {
			if w.GroupsAt > unix+5 || unix-w.GroupsAt > 10800 || (w.Groups != "MATCH" && w.Groups != "NO_GROUP") {
				return false
			}
		} else if w.GroupsCached || w.Groups == "MATCH" {
			return false
		}
	default:
		return false
	}
	seen := map[uint32]bool{}
	for i, r := range w.Rows {
		from, e1 := time.Parse(time.DateOnly, r.First)
		until, e2 := time.Parse(time.DateOnly, r.Last)
		if e1 != nil || e2 != nil || from.After(until) || until.After(asof) || asof.Sub(from) >= time.Duration(window)*24*time.Hour ||
			r.N < 3 || r.N > 1e8 || r.Low <= 0 || r.Low > r.Ex || r.Ex > r.High || r.High >= 1e10 {
			return false
		}
		if i == 0 {
			continue
		}
		if r.N < 5 || len(r.Conditions) < 1 || len(r.Conditions) > 2 || len(r.Conditions) != len(w.Rows[1].Conditions) || i > 1 && r.N > w.Rows[i-1].N {
			return false
		}
		var mask uint32
		for _, c := range r.Conditions {
			if c.Index == nil || *c.Index < 0 || *c.Index >= len(*q.Rolls) || *c.Index >= 32 || !wayStat.MatchString(c.Stat) || c.Min == nil || c.Max == nil {
				return false
			}
			roll := (*q.Rolls)[*c.Index]
			bit := uint32(1) << *c.Index
			if mask&bit != 0 || !strings.HasPrefix(c.Stat, roll.Kind+".") || *c.Min < 0 || *c.Max > 99999 ||
				roll.Value < *c.Min || roll.Value > *c.Max {
				return false
			}
			mask |= bit
		}
		if seen[mask] {
			return false
		}
		seen[mask] = true
	}
	return true
}

// Decode only the supplemental envelope. No result from this path can
// supply an official offer, valuation, query filter or display string.
func decodeWayReply(data []byte, q wayRequest, now time.Time) (Response, error) {
	var wire struct {
		ID, League, Error string
		At                int64
		Way               *wayQuote
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if !json.Valid(data) || decoder.Decode(&wire) != nil || wire.ID != q.ID || wire.League != q.League ||
		wire.At < q.At-4 || wire.At > now.Unix()+5 ||
		wire.Way == nil && !wayFailure(wire.Error) ||
		wire.Way != nil && (wire.Error != "" || !wire.Way.valid(q, now)) {
		return Response{}, errors.New("invalid POE2WAY response")
	}
	return Response{ID: wire.ID, League: wire.League, At: wire.At, Way: wire.Way, Error: wire.Error}, nil
}
