package main

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Each exact game copy has a separate transfer, independent of lookup
// cancellation, missing prices, or a rapid change to the next item.
type copyRecord struct {
	ID       string `json:"id"`
	CopiedAt string `json:"copiedAt"`
	Source   string `json:"source"`
	League   string `json:"league"`
	Raw      string `json:"raw"`
}

var itemHeader = regexp.MustCompile(`^(?:物品種類|物品類別|Item Class)[:：][^\r\n]{1,120}\r?\n(?:稀有度|Rarity)[:：][^\r\n]{1,60}\r?\n[^\r\n]{1,180}\r?\n(?:[^\r\n]{1,180}\r?\n)?--------(?:\r?\n|$)`)

func isItemCopy(s string) bool {
	return len(s) <= 65536 && utf8.ValidString(s) && !strings.ContainsRune(s, 0) && itemHeader.MatchString(strings.TrimPrefix(s, "\ufeff"))
}

func (e *Engine) enqueue(at time.Time, id string, event any) error {
	return e.enqueueIn("pending", 512, at, id, event)
}

// Snapshot copies have no price trace and cannot fill the manual queue.
type snapshotCopy struct {
	copyRecord
	InvocationID string `json:"invocationId"`
	Outcome      string `json:"outcome"`
}

// Admission is independent of archival success. A disabled or full scan
// outbox must never turn the same copy into a price check.
func (e *Engine) recordCopy(text string, at time.Time, scanID string) (priceTrace, bool) {
	if scanID != "" {
		if err := e.scanCopy(scanID, text, at); err != nil {
			log.Print("queue snapshot copy failed")
		}
		return priceTrace{}, false
	}
	trace := e.beginTrace("clipboard")
	if err := trace.copy(text, at); err != nil {
		log.Print("queue item failed")
	} else if e.Config.LogItems {
		log.Print("item queued")
	}
	return trace, true
}

func (e *Engine) scanCopy(invocation, text string, at time.Time) error {
	if !e.Config.LogItems || !isItemCopy(text) {
		return nil
	}
	if !actionID.MatchString(invocation) {
		return errors.New("invalid scan identity")
	}
	id, err := requestID()
	if err != nil {
		return err
	}
	item := snapshotCopy{copyRecord{id, at.Format(time.RFC3339Nano), snapshotAction, e.Config.League, text}, invocation, "copy_only"}
	return e.enqueueIn("scan-pending", 1024, at, id, item)
}

func (e *Engine) enqueueIn(folder string, limit int, at time.Time, id string, event any) error {
	e.queueMu.Lock()
	defer e.queueMu.Unlock()
	var err error
	dir := filepath.Join(e.Dir, folder)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(files) >= limit {
		return errors.New("pending item queue full")
	}

	buf, err := json.Marshal(event)
	if err != nil {
		return err
	}
	name := filepath.Join(dir, at.UTC().Format("20060102T150405.000000000Z")+"-"+id)
	if err = os.WriteFile(name+".tmp", buf, 0600); err != nil {
		return err
	}
	defer os.Remove(name + ".tmp")
	return os.Rename(name+".tmp", name+".json")
}

// ID is unique to an event. CheckID remains stable across the raw item,
// every market attempt and the final reported card, even during rapid input.
type quoteRecord struct {
	ID      string         `json:"id"`
	CheckID string         `json:"checkId"`
	At      string         `json:"at"`
	Source  string         `json:"source"`
	League  string         `json:"league"`
	Event   string         `json:"event"`
	Details map[string]any `json:"details"`
}

type priceTrace struct {
	e             *Engine
	check, source string
}

func (e *Engine) beginTrace(source string) priceTrace {
	if !e.Config.LogQuotes && !e.Config.LogItems {
		return priceTrace{source: source}
	}
	id, err := requestID()
	if err != nil {
		log.Print("history id unavailable")
		return priceTrace{source: source}
	}
	return priceTrace{e, id, source}
}

func (t priceTrace) copy(text string, at time.Time) error {
	if t.e == nil || !t.e.Config.LogItems || t.source != "clipboard" || !isItemCopy(text) {
		return nil
	}
	return t.e.enqueue(at, t.check, copyRecord{t.check, at.Format(time.RFC3339Nano), t.source, t.e.Config.League, text})
}

func (t priceTrace) event(event string, details map[string]any) {
	if t.e == nil || !t.e.Config.LogQuotes {
		return
	}
	id, err := requestID()
	at := time.Now()
	if err == nil {
		err = t.e.enqueue(at, id, quoteRecord{id, t.check, at.Format(time.RFC3339Nano), t.source, t.e.Config.League, event, details})
	}
	if err != nil {
		log.Print("queue quote failed")
	}
}
func (t priceTrace) report(event string, c Card) {
	details := map[string]any{"title": c.Title, "provider": c.Source, "price": c.Price, "conditions": c.Detail, "reference": c.Reference, "note": c.Note, "notice": c.Notice, "cachedFrom": c.CachedFrom}
	if c.tierReferenceID != "" {
		details["tierReferenceId"] = c.tierReferenceID
	}
	if w := c.way; w != nil {
		details["wayRequestId"], details["wayReference"], details["wayDiverged"] = w.requestID, w.primary || w.diverged, w.diverged
		details["wayCaption"], details["wayPrice"] = w.caption, w.price()
		if w.diverged {
			details["wayRatio"] = w.ratio
		}
	}
	if v := c.appraisal; v != nil {
		details["smart"], details["planId"], details["rounds"] = true, v.PlanID, v.Rounds
		if v.Impact != nil {
			details["impact"] = v.Impact
			details["strategy"] = buyerStrategy
		}
		if v.Reason != "" {
			details["reason"] = v.Reason
		}
		if event == "display" && v.SelectedRequestID != "" && !c.Notice {
			details["selectedRequestId"] = v.SelectedRequestID
		}
		if v.ComparisonOnlyID != "" {
			details["comparisonOnlyRequestId"] = v.ComparisonOnlyID
		}
		for _, r := range v.Rounds {
			if (r.RequestID == v.SelectedRequestID || r.RequestID == v.ComparisonOnlyID) && r.Strategy == buyerStrategy && r.RequestID != "" {
				details["strategy"] = buyerStrategy
			}
		}
	}
	if event == "response" && c.unitD > 0 && c.subtotalD > 0 {
		details["unitD"], details["subtotalD"], details["retrievedAt"] = c.unitD, c.subtotalD, c.retrievedAt
	}
	t.event(event, details)
}
func (t priceTrace) received(it Item) {
	t.event("received", map[string]any{"name": it.Name, "base": it.Base, "rarity": it.Rarity, "class": it.Class, "quantity": it.Stack, "advanced": it.Advanced, "corrupted": it.Corrupted, "unidentified": it.Unidentified, "itemKey": it.itemKey, "metrics": it.Metrics, "location": it.location, "visibleStats": it.visibleStats})
}
func (t priceTrace) end(reason string) {
	if t.e != nil {
		t.event("cancelled", map[string]any{"reason": reason})
	}
}
