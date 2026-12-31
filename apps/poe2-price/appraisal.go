package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	planningTimeout = 10 * time.Second
	roundSpacing    = 3800 * time.Millisecond
)

// Only the durable result of this generation may be linked to the ledger.
// A cached card or Radar quote stays a separately labelled reference.
func (e *Engine) appraise(ctx context.Context, it Item, target Request, saved Card, progress func(Card)) Card {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	view := appraisalView{}
	var reference string
	if target.Base == "" {
		view.Reason = "NO_BASE"
		return view.card(it, "", "")
	}
	// This table is league-wide. It is never a source of equipment prices.
	go func() { _, _ = e.exchangeRates(ctx, "Currency") }()
	if it.Rarity == "unique" {
		it.trace.event("query", map[string]any{"provider": "Radar", "name": it.Name, "base": it.Base, "corrupted": it.Corrupted})
		fast := e.quick(ctx, it)
		if ctx.Err() != nil {
			return Card{}
		}
		it.trace.report("response", fast)
		if !fast.Notice {
			reference = "Radar  ·  " + fast.Price
			if saved.CachedFrom == "" {
				fast.Note = "同版參考  ·  正在核對詞綴"
				progress(fast)
			}
		}
		if !it.Advanced && !hasRollRanges(it.affixes) {
			view.Reason = "ROLLS"
			return view.card(it, "", reference)
		}
	}
	if it.missingSource {
		view.Reason = "SOURCE"
		return view.card(it, "", reference)
	}
	if it.affixes == nil {
		view.Reason = "REQUEST"
		if e.templates == nil {
			view.Reason = "VOCAB"
		}
		return view.card(it, "", reference)
	}
	if saved.CachedFrom != "" {
		saved.Note = "正在核對詞綴與階級…"
		if reference != "" {
			saved.Reference = reference
		}
		progress(saved)
	} else if reference == "" {
		progress(view.card(it, "正在核對詞綴與階級…", ""))
	}

	plan, code := e.requestPlan(ctx, it, target)
	view.PlanID = plan.ID
	view.Impact = plan.Impact
	if code != "" {
		view.Reason = code
	} else {
		for _, step := range plan.Plan {
			view.FullFilterCount = max(view.FullFilterCount, len(step.Filters))
		}
		e.compare(ctx, it, target, plan, &view, func(status string) {
			if ctx.Err() != nil {
				return
			}
			stage := view.card(it, status, reference)
			if saved.CachedFrom != "" && len(view.Rounds) == 0 {
				stage = saved
				stage.Note = status
			}
			progress(stage)
		})
	}
	if ctx.Err() == context.Canceled {
		return Card{}
	}
	if view.Reason == "" && selectedRound(view.Rounds) == nil {
		view.Reason = "NO_OFFERS"
		for _, row := range view.Rounds {
			if row.Sampled > 0 {
				view.Reason = "NO_COMPARABLE"
			}
		}
	}
	final := view.card(it, "", reference)
	if final.Notice && saved.CachedFrom != "" && final.appraisal.ComparisonOnlyID == "" {
		// An explicit rejection must not promote an old base-only result.
		if saved.smartCache || (reference == "" && view.Reason != "NO_MATCH" && view.Reason != "NO_OFFERS" && view.Reason != "NO_COMPARABLE") {
			stamp := strings.TrimSuffix(saved.Source, "  ·  正在更新")
			final.Reference = stamp + "  ·  " + strings.ReplaceAll(saved.Price, "\n", "  ")
		}
	}
	return final
}

func transportCode(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "TIMEOUT"
	}
	return "BRIDGE"
}

func (e *Engine) requestPlan(ctx context.Context, it Item, target Request) (Response, string) {
	id, err := requestID()
	if err != nil || ctx.Err() != nil {
		return Response{}, transportCode(ctx.Err())
	}
	q := planningInput(it, target)
	q.Impact = e.Config.POE2Way && q.Source == "clipboard" && q.Advanced && (q.Rarity == "rare" || q.Rarity == "magic")
	q.ID, q.At = id, time.Now().Unix()
	short, cancel := context.WithTimeout(ctx, planningTimeout)
	defer cancel()
	it.trace.event("query", map[string]any{"provider": "詞綴權重", "smart": true, "requestId": id, "request": map[string]any{
		"id": id, "at": q.At, "mode": q.Mode, "base": q.Base, "rarity": q.Rarity, "source": q.Source, "advanced": q.Advanced, "lines": len(q.Lines), "metrics": q.Metrics, "strategy": q.Strategy, "impact": q.Impact,
	}})
	plan, err := e.exchange(short, id, q.At, q.League, q)
	if err != nil {
		code := transportCode(err)
		if !errors.Is(err, context.Canceled) {
			it.trace.event("failure", map[string]any{"provider": "詞綴權重", "smart": true, "requestId": id, "reason": code})
		}
		return Response{ID: id}, code
	}
	details := map[string]any{"provider": "詞綴權重", "smart": true, "requestId": id, "plan": plan.Plan, "error": plan.Error, "strategy": plan.Strategy, "weightsId": plan.WeightsID, "ranking": plan.Ranking}
	if plan.Impact != nil {
		details["impact"] = plan.Impact
	}
	it.trace.event("response", details)
	return plan, plan.Error
}

func waitForRound(ctx context.Context, previous time.Time) bool {
	if delay := time.Until(previous.Add(roundSpacing)); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
		}
	}
	return ctx.Err() == nil
}

// The Mac re-evaluates the next step with the observed hit count, including
// on cache hits. Never send a speculative follow-up or an edited filter.
func (e *Engine) compare(ctx context.Context, it Item, target Request, plan Response, view *appraisalView, progress func(string)) {
	var previous time.Time
	var table *exchangeTable
	steps := append([]appraisalStep(nil), plan.Plan...)
	buyer := plan.Strategy == buyerStrategy
	for n := 0; n < len(steps) && n < 3; n++ {
		step := steps[n]
		if buyer {
			progress(fmt.Sprintf("第 %d 組  ·  %s  ·  查詢中", n+1, step.Change))
		} else {
			progress(fmt.Sprintf("第 %d / %d 組  ·  %s  ·  查詢中", n+1, len(steps), step.Change))
		}
		if !waitForRound(ctx, previous) {
			view.Reason = "TIMEOUT"
			return
		}
		id, err := requestID()
		if err != nil {
			view.Reason = "REQUEST"
			return
		}
		previous = time.Now()
		q := appraisalRoundRequest{Mode: "appraise-round", ID: id, At: previous.Unix(), League: target.League, PlanID: plan.ID, Round: n + 1}
		// The logged query captures the effective server-side conditions.
		// The file on the wire contains only the checked plan reference.
		target.ID, target.At, target.Filters = id, q.At, step.Filters
		query := map[string]any{"provider": "official", "smart": true, "planId": plan.ID, "requestId": id, "attempt": q.Round,
			"status": "securable", "sort": "price asc", "limit": 5, "request": target, "widened": step.Change, "conditions": step.Detail}
		if buyer {
			query["limit"], query["sample"], query["strategy"] = 10, "spread", buyerStrategy
			if step.Role != "" {
				query["role"] = step.Role
			}
			if step.Basis != "" {
				query["basis"] = step.Basis
			}
			if step.PossibleRune {
				query["possibleRune"] = true
			}
			if len(step.Effects) > 0 {
				query["effects"] = step.Effects
			}
		}
		it.trace.event("query", query)
		reply, err := e.exchange(ctx, id, q.At, q.League, q)
		if ctx.Err() == context.Canceled {
			return
		}
		details := map[string]any{"provider": "official", "smart": true, "planId": plan.ID, "requestId": id, "attempt": q.Round}
		if buyer {
			details["strategy"] = buyerStrategy
		}
		if err == nil && reply.Error == "" && (reply.Strategy != plan.Strategy ||
			buyer && (!step.allowsSpecial(reply.Special) || !it.Corrupted && strings.Contains(reply.Special, "e") ||
				!validContinuation(plan.Plan, n, reply) || step.Role == "narrow" && reply.NextStep != nil ||
				reply.NextStep != nil && reply.NextStep.Role == "reference" && selectedRound(view.Rounds) != nil)) {
			err = errors.New("inconsistent appraisal strategy")
		}
		if err != nil {
			view.Reason = transportCode(err)
			details["reason"] = view.Reason
			it.trace.event("failure", details)
			view.Rounds = append(view.Rounds, view.projectRound(step, q, Response{Error: view.Reason, Strategy: plan.Strategy}, nil))
			return
		}
		details["total"], details["offers"], details["partial"] = reply.Total, reply.Offers, reply.Partial
		details["error"], details["wait"], details["reused"] = reply.Error, reply.Wait, reply.Reused
		if reply.BusyRetry {
			details["busyRetry"] = true
		}
		if reply.SampledAt != 0 {
			details["sampledAt"] = reply.SampledAt
		}
		if len(reply.Offers) > 0 {
			if table == nil && e.exchangeMu.TryLock() {
				table = e.exchanges["Currency"]
				e.exchangeMu.Unlock()
			}
			table.addRates(details, reply.Offers)
		}
		rates, _ := details["rates"].(map[string]float64)
		if reply.Error != "" {
			reply.Strategy = plan.Strategy
		}
		row := view.projectRound(step, q, reply, rates)
		details["comparable"] = row.Comparable
		if buyer && reply.Error == "" {
			details["window"], details["ranks"] = reply.Window, reply.Ranks
			details["projection"] = row
			if row.ComparisonOnly {
				details["comparisonOnly"] = true
			}
		}
		it.trace.event("response", details)
		view.Rounds = append(view.Rounds, row)
		if reply.Error != "" {
			view.Reason = reply.Error
			return
		}
		if reply.Partial {
			view.Reason = "PARTIAL"
			return
		}
		if buyer {
			if reply.NextStep == nil {
				return
			}
			steps = append(steps[:n+1], *reply.NextStep)
		}
	}
}
