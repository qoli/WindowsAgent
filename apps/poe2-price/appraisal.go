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
	if it.affixes == nil {
		view.Reason = "REQUEST"
		if e.templates == nil {
			view.Reason = "VOCAB"
		}
		return view.card(it, "", reference)
	}
	if saved.CachedFrom != "" {
		saved.Note = "正在選擇可比詞綴…"
		if reference != "" {
			saved.Reference = reference
		}
		progress(saved)
	} else if reference == "" {
		progress(view.card(it, "正在選擇可比詞綴…", ""))
	}

	plan, code := e.requestPlan(ctx, it, target)
	view.PlanID = plan.ID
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
	q.ID, q.At = id, time.Now().Unix()
	short, cancel := context.WithTimeout(ctx, planningTimeout)
	defer cancel()
	it.trace.event("query", map[string]any{"provider": "Qwen4", "smart": true, "requestId": id, "request": map[string]any{
		"id": id, "at": q.At, "mode": q.Mode, "base": q.Base, "rarity": q.Rarity, "source": q.Source, "advanced": q.Advanced, "lines": len(q.Lines), "metrics": q.Metrics,
	}})
	plan, err := e.exchange(short, id, q.At, q.League, q)
	if err != nil {
		code := transportCode(err)
		if !errors.Is(err, context.Canceled) {
			it.trace.event("failure", map[string]any{"provider": "Qwen4", "smart": true, "requestId": id, "reason": code})
		}
		return Response{ID: id}, code
	}
	it.trace.event("response", map[string]any{"provider": "Qwen4", "smart": true, "requestId": id, "plan": plan.Plan, "error": plan.Error})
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

// Compare every approved candidate, even after a match. Never enqueue a new
// request after cancellation, an incomplete response or a market error.
func (e *Engine) compare(ctx context.Context, it Item, target Request, plan Response, view *appraisalView, progress func(string)) {
	var previous time.Time
	var table *exchangeTable
	for n, step := range plan.Plan {
		progress(fmt.Sprintf("第 %d / %d 組  ·  %s  ·  查詢中", n+1, len(plan.Plan), step.Change))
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
		it.trace.event("query", map[string]any{"provider": "official", "smart": true, "planId": plan.ID, "requestId": id, "attempt": q.Round,
			"status": "securable", "sort": "price asc", "limit": 5, "request": target, "widened": step.Change, "conditions": step.Detail})
		reply, err := e.exchange(ctx, id, q.At, q.League, q)
		if ctx.Err() == context.Canceled {
			return
		}
		details := map[string]any{"provider": "official", "smart": true, "planId": plan.ID, "requestId": id, "attempt": q.Round}
		if err != nil {
			view.Reason = transportCode(err)
			details["reason"] = view.Reason
			it.trace.event("failure", details)
			view.Rounds = append(view.Rounds, projectRound(step, q, Response{Error: view.Reason}, nil))
			return
		}
		details["total"], details["offers"], details["partial"] = reply.Total, reply.Offers, reply.Partial
		details["error"], details["wait"], details["reused"] = reply.Error, reply.Wait, reply.Reused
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
		row := projectRound(step, q, reply, rates)
		details["comparable"] = row.Comparable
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
	}
}
