package main

import (
	"context"
	"time"
)

type wayResult struct {
	req   wayRequest
	quote *wayQuote
	code  string
}

func (e *Engine) queryWay(ctx context.Context, it Item, q wayRequest) wayResult {
	if ctx.Err() != nil {
		return wayResult{}
	}
	id, err := requestID()
	if err != nil {
		return wayResult{}
	}
	start := time.Now()
	q.ID, q.At = id, start.Unix()
	it.trace.event("query", map[string]any{"request": q, "provider": "POE2WAY", "conditions": q.description(), "attempt": 1, "referenceOnly": true})
	short, cancel := context.WithTimeout(ctx, 11*time.Second)
	defer cancel()
	reply, err := e.exchange(short, id, q.At, q.League, q)
	code := reply.Error
	if err != nil {
		switch short.Err() {
		case context.Canceled:
			code = "CANCELLED"
		case context.DeadlineExceeded:
			code = "TIMEOUT"
		default:
			code = "BRIDGE"
		}
	}
	it.trace.event("response", map[string]any{"provider": "POE2WAY", "requestId": id, "attempt": 1, "elapsedMs": time.Since(start).Milliseconds(), "referenceOnly": true, "error": code, "way": reply.Way})
	return wayResult{req: q, quote: reply.Way, code: code}
}

// The reference has its own mailbox. One owner serializes all display
// updates so a late market answer cannot replace a stronger final quote.
func (e *Engine) withWay(ctx context.Context, it Item, q wayRequest, primary func(func(Card)) Card, progress func(Card)) Card {
	if it.Rarity == "rare" || it.Rarity == "magic" {
		// A white base is not evidence for a rare's affixes. Only request
		// it after the official search has exhausted the comparable groups.
		card := primary(progress)
		if ctx.Err() != nil || !card.Notice || card.appraisal != nil && card.appraisal.ComparisonOnlyID != "" {
			return card
		}
		stage := card
		stage.Note = "無可比掛價  ·  正在查詢白裝底材參考"
		progress(stage)
		result := e.queryWay(ctx, it, q)
		if ctx.Err() == context.Canceled {
			return Card{}
		}
		return result.merge(it, card, true)
	}
	aux, cancel := context.WithCancel(ctx)
	defer cancel()
	ch := make(chan wayResult, 1)
	go func() { ch <- e.queryWay(aux, it, q) }()
	type update struct {
		card  Card
		final bool
	}
	stages := make(chan update, 1)
	go func() {
		card := primary(func(stage Card) { stages <- update{stage, false} })
		stages <- update{card, true}
	}()
	var result wayResult
	var latest Card
	for {
		select {
		case msg := <-stages:
			latest = msg.card
			if msg.final {
				if ch != nil {
					// A ready primary quote is immediately visible. Give a
					// secondary cross-check only a short grace period.
					stage := latest
					if stage.Notice {
						stage.Note = "正在核對 POE2WAY 參考"
					}
					if ctx.Err() == nil {
						progress(stage)
					}
					var limit <-chan time.Time
					if !latest.Notice && latest.CachedFrom == "" && latest.Source != "Radar 參考價" {
						timer := time.NewTimer(3 * time.Second)
						defer timer.Stop()
						limit = timer.C
					}
					select {
					case result = <-ch:
					case <-limit:
						cancel()
						<-ch // retire this mailbox before returning to the notification stack
					case <-ctx.Done():
						<-ch
					}
				}
				if ctx.Err() == context.Canceled {
					return Card{}
				}
				return result.merge(it, latest, true)
			}
			if ctx.Err() == nil {
				progress(result.merge(it, latest, false))
			}
		case result = <-ch:
			ch = nil
			if ctx.Err() == nil && result.quote != nil {
				progress(result.merge(it, latest, false))
			}
		}
	}
}
