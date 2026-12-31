package main

import (
	"context"
	"strings"
	"time"
)

// The request to the market contains an allowlisted English type and (for
// uniques only) a validated name. Never search a seller note or OCR string.
type Variant struct {
	Rarity, NameEN, NameTW, BaseEN, BaseTW string
}

func (e *Engine) variant(it Item) (Variant, bool) {
	var found Variant
	matches := 0
	name, base := key(it.Name), key(it.Base)
	for _, v := range e.Variants {
		if v.Rarity != it.Rarity || (key(v.BaseTW) != base && key(v.BaseEN) != base) {
			continue
		}
		if it.Rarity == "unique" && (it.Unidentified || name == base || (key(v.NameTW) != name && key(v.NameEN) != name)) {
			continue
		}
		matches++
		found = v
	}
	return found, matches == 1
}

type step struct {
	request Request
	detail  string
	change  string
}

func (e *Engine) plan(it Item) []step {
	req := Request{League: e.Config.League, Rarity: it.Rarity, Corrupted: it.Corrupted, Unidentified: it.Unidentified}
	if isWombgift(it) {
		base, ok := it.wombgiftIdentity(e.Bases)
		if !ok {
			return nil
		}
		req.Base, req.Wombgift = base, it.wombgift
		return []step{{req, it.wombgift.detail(), ""}}
	}
	if isTrial(it) {
		base, ok := it.trialIdentity(e.Bases)
		if !ok {
			return nil
		}
		req.Base, req.Trial = base, it.trial
		return []step{{req, it.trial.detail(), ""}}
	}
	switch it.Rarity {
	case "unique", "gem":
		v, ok := e.variant(it)
		if !ok {
			return nil
		}
		req.Base = v.BaseEN
		req.Name = v.NameEN
		condition := "未汙染"
		if it.Corrupted {
			condition = "已汙染"
		}
		if it.Rarity == "gem" {
			if level := it.Metrics["gemLevel"]; level > 0 {
				req.GemLevel = int(level)
				return []step{{req, condition + "  ·  同名同級  ·  不限品質及插槽", ""}}
			}
			if it.Class == "輔助寶石" {
				return []step{{req, condition + "  ·  同名輔助寶石  ·  不限品質", ""}}
			}
			return []step{{req, condition + "  ·  同名寶石，未限定等級及品質", ""}}
		}
		exact := step{req, condition + "  ·  同名同基底，未限定詞綴數值", ""}
		req.AnyCorruption = true
		return []step{exact, {req, "同名同基底  ·  不限汙染  ·  僅供比較", "不限汙染"}}
	case "rare", "magic", "normal":
		base, ok := e.Bases.Resolve(it)
		if !ok {
			return nil
		}
		req.Base = base.EN
		req.Filters = filters(it, base)
		result := []step{{req, criteria(it, base, req.Filters), ""}}
		// Dropping exceptional quality would mix in ordinary white bases.
		// Only relax within the observed quality bracket.
		if e.Config.POE2Way && it.Rarity == "normal" && it.Metrics["quality"] > 20 {
			n := int(it.Metrics["quality"])
			if floor := qualityFloor(n); floor > 0 && floor < n {
				req.Filters = append([]Filter(nil), req.Filters...)
				for i := range req.Filters {
					if req.Filters[i].Key == "quality" {
						req.Filters[i].Min = float64(floor)
					}
				}
				result = append(result, step{req, criteria(it, base, req.Filters), "同級品質"})
			}
			return result
		}
		if len(req.Filters) >= 2 {
			// Keep the highest-priority metrics (e.g. ilvl or DPS).
			dropped := it.metricLabel(req.Filters[len(req.Filters)-1].Key)
			req.Filters = req.Filters[:len(req.Filters)-1]
			result = append(result, step{req, criteria(it, base, req.Filters) + "  ·  不限" + dropped, "不限" + dropped})
		}
		if len(req.Filters) > 0 {
			req.Filters = nil
			result = append(result, step{req, criteria(it, base, nil) + "  ·  不限數值，僅供比較", "不限數值"})
		}
		return result
	}
	return nil
}

// Only a successful, complete zero-match search can advance to the next
// condition. A failed fetch, missing price or rate limit is terminal.
func canWiden(r Response) bool {
	return r.Error == "" && !r.Partial && r.Total == 0 && r.Offers != nil && len(r.Offers) == 0 && r.Tooltip == nil
}

func (e *Engine) quick(ctx context.Context, it Item) Card {
	ch := make(chan *Export, 1)
	go func() {
		data, _ := e.radar(ctx)
		ch <- data
	}()
	var table *Export
	select {
	case table = <-ch:
	case <-ctx.Done():
	case <-time.After(1800 * time.Millisecond):
	}
	if table == nil {
		return hint(it, "Radar 暫時無法讀取", "請確認網路及聯盟設定")
	}
	card := table.price(it, time.Now())
	if !card.Notice {
		card.Source = "Radar 參考價"
	}
	return card
}

func (e *Engine) refresh(ctx context.Context, it Item, progress func(Card)) Card {
	if it.Rarity == "quest" {
		return hint(it, "任務物品", "不可交易，不列入倉庫估值")
	}
	if it.Rarity == "currency" && !isTrial(it) && !isWombgift(it) {
		return e.currency(ctx, it)
	}
	if e.Config.POE2Way && it.Rarity == "normal" && it.way.exceptional && it.Metrics["quality"] <= 20 {
		// The generic query cannot express the exceptional socket.
		if it.way.unsafe || it.way.sockets == 0 {
			return hint(it, "未能核對卓越版本", "需確認品質和完整插槽數")
		}
		return hint(it, "額外插槽需同版比較", "普通底材掛價未核對額外插槽")
	}
	if e.Config.POE2Way && it.lineageSupport() {
		if v, ok := e.variant(it); ok && v.BaseEN != "" {
			card := e.exchangePrice(ctx, it, v.BaseEN, "LineageSupportGems")
			if !card.Notice || ctx.Err() != nil {
				return card
			}
			// Keep the existing Radar and exact-name official routes if
			// the primary exchange has no verifiable entry in this league.
		}
	}
	steps := e.plan(it)
	official := e.Config.OfficialMarket && len(steps) > 0
	if official && (e.Config.LogQuotes || steps[0].request.exactProperties()) {
		// Warm the shared public rate table without delaying the listing query.
		go func() { _, _ = e.exchangeRates(ctx, "Currency") }()
	}
	var snapshot Card
	switch it.Rarity {
	case "currency":
		if isWombgift(it) {
			if !e.Config.OfficialMarket {
				return hint(it, "未連接官方市集", "胎贈需使用官方市集")
			}
			if !official {
				return hint(it, "胎贈資料不完整", "需核對物等與巢裔之血")
			}
			break
		}
		if !e.Config.OfficialMarket {
			return hint(it, "未連接官方市集", "試煉門票需使用官方市集")
		}
		if !official {
			return hint(it, "試煉資料不完整", "需確認區域等級與試煉數量")
		}
	case "unique", "gem", "card":
		// The generic Radar name has no gem level. Never use it to price
		// a specific level, including when the official query fails.
		if it.Rarity == "gem" && it.Metrics["gemLevel"] > 0 {
			if !official {
				return hint(it, "缺少同級寶石報價", "請確認市集設定及寶石名稱")
			}
			break
		}
		it.trace.event("query", map[string]any{"provider": "Radar", "name": it.Name, "base": it.Base, "corrupted": it.Corrupted})
		snapshot = e.quick(ctx, it)
		it.trace.report("response", snapshot)
		if !official {
			if !snapshot.Notice {
				snapshot.Note += "  ·  無對應市集條件"
			}
			return snapshot
		}
	case "rare", "magic", "normal":
		if !e.Config.OfficialMarket {
			return hint(it, "未連接官方市集", "請確認市集設定")
		}
		if !official {
			return hint(it, "無法確認交易基底", "名稱沒有唯一匹配，未送出查詢")
		}
	default:
		return hint(it, "無法交易", "這個物品類別不提供查價")
	}
	var previous time.Time
	var reference string
	if snapshot.Title != "" && !snapshot.Notice {
		reference = "Radar   " + snapshot.Price
		if parts := strings.Split(snapshot.Note, "  ·  "); len(parts) > 1 {
			reference += "   ·   " + parts[1]
		}
	}
	for n, s := range steps {
		if ctx.Err() != nil {
			break
		}
		status := "正在查詢官方市集…"
		if n > 0 {
			status = "查無掛單，放寬為" + s.change + "…"
		}
		stage := Card{Source: "正在查價", Title: it.title(), Price: status, Detail: s.detail, Note: "查詢完成後顯示 80 秒"}
		if reference != "" {
			stage = snapshot
			stage.Note = status
		} else if snapshot.Notice && n == 0 {
			stage.Note = "Radar 無同版可用報價  ·  繼續查官方市集"
		}
		progress(stage)
		if n > 0 {
			// Leave room for both the companion's rate gate and SFTP polling.
			wait := time.Until(previous.Add(3800 * time.Millisecond))
			if wait > 0 {
				select {
				case <-ctx.Done():
					return hint(it, "已取消查詢", s.detail)
				case <-time.After(wait):
				}
			}
		}
		previous = time.Now()
		token, err := requestID()
		if err != nil {
			return hint(it, "無法建立查詢", s.detail)
		}
		req := s.request
		req.ID = token
		req.At = previous.Unix()
		tierOnly := tierReference(req.Rarity, req.Base)
		query := map[string]any{"provider": "official", "attempt": n + 1, "status": "securable", "sort": "price asc", "limit": req.listingLimit(), "request": req, "widened": s.change, "conditions": s.detail}
		if tierOnly {
			query["referenceOnly"] = true
		}
		it.trace.event("query", query)
		reply, err := e.ask(ctx, req)
		var final Card
		if err != nil || reply.Tooltip != nil {
			if ctx.Err() == nil {
				it.trace.event("failure", map[string]any{"provider": "official", "requestId": token, "reason": "no valid response"})
			}
			final = hint(it, "市集連線未回應", "請確認 Mac 上的查價服務正在執行")
		} else {
			details := map[string]any{"provider": "official", "requestId": token, "attempt": n + 1, "offers": reply.Offers, "total": reply.Total, "partial": reply.Partial, "error": reply.Error, "wait": reply.Wait}
			if reply.BusyRetry {
				details["busyRetry"] = true
			}
			if len(reply.Offers) > 0 && (e.Config.LogQuotes || req.exactProperties()) && e.exchangeMu.TryLock() {
				e.exchanges["Currency"].addRates(details, reply.Offers)
				e.exchangeMu.Unlock()
			}
			if req.exactProperties() {
				final = propertyQuote(it, req, reply, details)
				it.trace.event("response", details)
				return final
			}
			if tierOnly {
				details["referenceOnly"] = true
			}
			it.trace.event("response", details)
			if n+1 < len(steps) && canWiden(reply) {
				continue
			}
			final = reply.price(it, s.detail)
			if tierOnly && !final.Notice {
				final.Notice, final.tierReferenceID = true, req.ID
				final.Source = "換界石同階參考"
				final.Note = "未比較地圖詞綴  ·  不納入估值"
				if reply.Partial {
					final.Note = "取樣不全  ·  " + final.Note
				}
			}
		}
		if final.Notice && reference != "" {
			// Retain a genuine Radar quote with its attribution, even
			// when the live market response is unusable.
			snapshot.Note = "官方市集  ·  " + final.Price
			snapshot.Reference = strings.Replace(reference, "Radar   "+snapshot.Price+"   ·   ", "Radar 更新於 ", 1)
			return snapshot
		}
		if n > 0 {
			final.Source = "放寬比價"
			if final.Notice {
				final.Source = "放寬後仍無報價"
			}
		}
		final.Reference = reference
		return final
	}
	return hint(it, "市集查詢已逾時", "請稍後再試")
}
