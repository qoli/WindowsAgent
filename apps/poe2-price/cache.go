package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"time"
)

// A quote key describes observed content. It cannot identify a unique
// physical item or a stash position.
func itemDigest(source, text string) string {
	sum := sha256.Sum256([]byte(source + "\x00" + text))
	return hex.EncodeToString(sum[:])
}
func clipboardKey(raw string) string {
	return itemDigest("clipboard", strings.TrimRight(strings.ReplaceAll(raw, "\r\n", "\n"), "\n"))
}

// Older visible prices assumed the ordinary modifier domain. Keep them
// in history, but do not present them for a source-neutral comparison.
func visibleDigest(source, rarity string, raw []byte) string {
	if rarity == "magic" || rarity == "rare" {
		source += "/effect-checked-v2"
	}
	return itemDigest(source, string(raw))
}

func (t Tooltip) digest() string {
	t.Stats = append([]string{}, t.Stats...)
	sort.Strings(t.Stats)
	raw, _ := json.Marshal(t)
	return visibleDigest("ocr", t.Rarity, raw)
}

type cacheRequest struct {
	ID      string `json:"id"`
	At      int64  `json:"at"`
	League  string `json:"league"`
	Mode    string `json:"mode"`
	Source  string `json:"source"`
	ItemKey string `json:"itemKey"`
	CheckID string `json:"checkId"`
}

type cachedPrice struct {
	Hit                                                           bool
	CheckID, DisplayAt, Title, Price, Detail, Reference, Provider string
}

var recordID = regexp.MustCompile("^[a-f0-9]{32}$")

func (c cachedPrice) card(now time.Time, current string) (Card, bool) {
	at, err := time.Parse(time.RFC3339Nano, c.DisplayAt)
	if err != nil || !c.Hit || c.CheckID == current || !recordID.MatchString(c.CheckID) || c.Price == "" || c.Title == "" || now.Sub(at) > 48*time.Hour || at.After(now.Add(4*time.Second)) {
		return Card{}, false
	}
	for _, s := range []string{c.Title, c.Price, c.Detail, c.Reference, c.Provider} {
		if len(s) > 768 || strings.ContainsAny(s, "\x00\r\t") {
			return Card{}, false
		}
	}
	return Card{Source: "快取  ·  " + at.Local().Format("01/02 15:04:05") + "  ·  正在更新", Title: c.Title, Price: c.Price,
		smartCache: strings.HasPrefix(c.Provider, "詞綴比價"),
		Detail:     c.Detail, Reference: c.Reference, Note: c.Provider + "  ·  上次有效報價", CachedFrom: c.CheckID}, true
}

func (e *Engine) cached(ctx context.Context, it Item) (Card, bool) {
	if !e.Config.PriceCache || it.itemKey == "" || it.Rarity == "quest" {
		return Card{}, false
	}
	// Older builds saved a general same-tier comparison as a price. Do
	// not preview or promote it on a failed refresh.
	if it.Rarity == "magic" || it.Rarity == "rare" {
		if b, ok := e.Bases.Resolve(it); ok && tierReference(it.Rarity, b.EN) {
			return Card{}, false
		}
	}
	source, check := it.trace.source, it.trace.check
	if source != "ocr" && source != "clipboard" && source != memorySource {
		return Card{}, false
	}
	id, err := requestID()
	if err != nil {
		return Card{}, false
	}
	if check == "" {
		check = id
	}
	begin := time.Now()
	req := cacheRequest{id, begin.Unix(), e.Config.League, "cache", source, it.itemKey, check}
	short, cancel := context.WithTimeout(ctx, 1150*time.Millisecond)
	defer cancel()
	reply, err := e.exchange(short, id, req.At, req.League, req)
	var card Card
	var ok bool
	status := "unavailable"
	if err == nil && reply.Cache != nil {
		card, ok = reply.Cache.card(time.Now(), check)
		status = "miss"
		if ok {
			status = "hit"
		}
	}
	it.trace.event("cache", map[string]any{"provider": "SQLite", "status": status, "snapshot": card.CachedFrom, "elapsedMs": time.Since(begin).Milliseconds()})
	return card, ok
}

func (e *Engine) lookup(ctx context.Context, it Item, progress func(Card)) Card {
	it.noCopyKey = e.Config.MemoryTooltip || it.trace.source == memorySource
	saved, hit := e.cached(ctx, it)
	if ctx.Err() != nil {
		return Card{}
	}
	primary := func(show func(Card)) Card {
		return e.primaryPrice(ctx, it, saved, hit, show)
	}
	if q, ok := e.wayInput(it); ok {
		return e.withWay(ctx, it, q, primary, progress)
	}
	return primary(progress)
}

func (e *Engine) primaryPrice(ctx context.Context, it Item, saved Card, hit bool, progress func(Card)) Card {
	if target, smart := e.smartTarget(it); smart {
		if hit {
			if !saved.smartCache {
				saved.Source = "舊版歷史參考  ·  " + saved.Source
				saved.Note = "尚未核對本次詞綴組合，請勿據此定價"
			}
			progress(saved)
		}
		return e.appraise(ctx, it, target, saved, progress)
	}
	var since time.Time
	specialBase := e.Config.POE2Way && it.Rarity == "normal" && (it.way.exceptional || it.Metrics["quality"] > 20)
	if hit {
		if specialBase {
			saved.Note = "歷史掛價未核對卓越版本，請勿據此定價"
		}
		progress(saved)
		since = time.Now()
	}
	fresh := e.refresh(ctx, it, func(stage Card) {
		if !hit {
			progress(stage)
			return
		}
		// A status message or a lower precision estimate must never blank
		// the already visible quote while the official results are pending.
		if stage.Source == "Radar 參考價" && !stage.Notice {
			preview := saved
			preview.Reference = "Radar  ·  " + stage.Price
			progress(preview)
		}
	})
	if !hit || ctx.Err() == context.Canceled {
		return fresh
	}
	// A locally available table can finish in less than one paint cycle.
	// Start refreshing immediately, but avoid a one-frame cache flash.
	if wait := 450*time.Millisecond - time.Since(since); wait > 0 {
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
	if !fresh.Notice {
		return fresh
	}
	it.trace.report("refreshFailed", fresh)
	if specialBase {
		// Older cache entries could have dropped quality or omitted sockets.
		fresh.Reference = "舊版未核對卓越條件  ·  " + strings.ReplaceAll(saved.Price, "\n", "  ")
		return fresh
	}
	saved.Source = strings.Replace(saved.Source, "正在更新", "上次報價", 1)
	saved.Note = "本次更新未取得報價  ·  " + fresh.Price
	return saved
}
