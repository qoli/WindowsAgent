package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type appraisalStep struct {
	Detail  string   `json:"detail"`
	Change  string   `json:"change"`
	Filters []Filter `json:"filters"`
}

// The Mac bridge owns the immutable search plan. Never echo model-provided
// labels, request bodies or arbitrary stat IDs into a market operation.
type appraisalRoundRequest struct {
	Mode   string `json:"mode"`
	ID     string `json:"id"`
	At     int64  `json:"at"`
	League string `json:"league"`
	PlanID string `json:"planId"`
	Round  int    `json:"round"`
}

var explicitKey = regexp.MustCompile(`^x[0-9]{1,10}$`)

func panelText(s string, maximum int) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= maximum &&
		strings.IndexFunc(s, func(r rune) bool {
			return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) || r == utf8.RuneError
		}) < 0
}

func decodeAppraisalPlan(data []byte) (Response, error) {
	var envelope struct {
		ID, League, Error string
		At                int64
		Plan              []appraisalStep
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if !json.Valid(data) || decoder.Decode(&envelope) != nil {
		return Response{}, errors.New("invalid planning envelope")
	}
	r := Response{ID: envelope.ID, League: envelope.League, At: envelope.At, Error: envelope.Error, Plan: envelope.Plan}
	if r.Error != "" {
		if r.Plan != nil || (r.Error != "NO_MATCH" && r.Error != "MODEL" && r.Error != "REQUEST") {
			return Response{}, errors.New("invalid planning failure")
		}
		return r, nil
	}
	if len(r.Plan) < 1 || len(r.Plan) > 3 {
		return Response{}, errors.New("invalid planning length")
	}
	for _, step := range r.Plan {
		if !panelText(step.Detail, 80) || !panelText(step.Change, 24) || len(step.Filters) < 1 || len(step.Filters) > 3 {
			return Response{}, errors.New("invalid planning step")
		}
		seen := map[string]bool{}
		for _, filter := range step.Filters {
			if filter.Min <= 0 || seen[filter.Key] || (labels[filter.Key] == "" && !explicitKey.MatchString(filter.Key)) {
				return Response{}, errors.New("invalid comparison filter")
			}
			seen[filter.Key] = true
		}
	}
	return r, nil
}

func decodeAppraisalRound(data []byte) (Response, error) {
	r, err := decodeReply(data, false)
	if err != nil {
		return Response{}, err
	}
	if r.SampledAt < 0 || r.SampledAt > time.Now().Unix()+5 || (r.Reused && r.SampledAt == 0) ||
		r.Error == "" && (r.Wait != 0 || r.Total > 0 && len(r.Offers) == 0 && !r.Partial) {
		return Response{}, errors.New("invalid sample metadata")
	}
	for _, v := range r.Offers {
		if !validCurrency.MatchString(v.Currency) || v.Amount <= 0 || v.Amount >= 1e10 || math.IsNaN(v.Amount) {
			return Response{}, errors.New("invalid sample price")
		}
	}
	return r, nil
}
