package main

import (
	"testing"
	"time"
)

func completeQuote(t *testing.T, s *Session, at time.Time, rarity string, c Card) {
	t.Helper()
	g, _ := s.start(at, 123, 456, Item{Rarity: rarity, Name: c.Title})
	if !s.finish(at, g, c) {
		t.Fatal("quote rejected")
	}
}

func checkVisible(t *testing.T, s *Session, titles ...string) {
	t.Helper()
	var got []string
	if s.Active {
		got = append(got, s.Card.Title)
		for _, n := range s.summaries() {
			got = append(got, n.card.Title)
		}
	}
	if len(got) != len(titles) || len(got) > 3 {
		t.Fatalf("visible %q, want %q", got, titles)
	}
	for i := range titles {
		if got[i] != titles[i] {
			t.Fatalf("visible %q, want %q", got, titles)
		}
	}
}

func TestNotificationOrderAndIndependentExpiry(t *testing.T) {
	var s Session
	base := time.Unix(1000, 0)
	defer s.clear()
	for i, name := range []string{"一", "二", "三", "四"} {
		at := base.Add(time.Duration(i*1250) * time.Millisecond)
		g, _ := s.start(at, 123, 456, Item{Name: name})
		// Cache, Radar and multiple market rounds share the same slot.
		for _, source := range []string{"快取", "Radar", "第 1 組", "第 2 組"} {
			s.Card = Card{Title: name, Source: source}
			if len(s.summaries()) > 2 {
				t.Fatal("too many previews")
			}
		}
		if !s.finish(at.Add(time.Second), g, Card{Title: name, Source: "官方市集"}) {
			t.Fatal("finish")
		}
		if s.finish(at.Add(time.Second), g, Card{Title: "duplicate"}) {
			t.Fatal("duplicate final")
		}
	}
	checkVisible(t, &s, "四", "三", "二")
	if s.summaries()[1].card.Source != "官方市集" || len(s.recent) != 2 {
		t.Fatal("held on to a preview or evicted result")
	}
	for _, tc := range []struct {
		ms   int
		want [3]int64
	}{
		{4750, [3]int64{80, 79, 78}},
		{5250, [3]int64{80, 79, 77}},
		{5500, [3]int64{80, 78, 77}},
		{82249, [3]int64{3, 2, 1}},
		{82250, [3]int64{3, 2, 0}},
		{83500, [3]int64{2, 0, 0}},
		{84749, [3]int64{1, 0, 0}},
		{84750, [3]int64{}},
	} {
		now := base.Add(time.Duration(tc.ms) * time.Millisecond)
		if s.check(now, 123, 456) != (tc.ms < 84750) || s.Active && s.countdowns(now) != tc.want {
			t.Fatalf("%d ms got %v want %v", tc.ms, s.countdowns(now), tc.want)
		}
		if tc.ms == 82250 {
			checkVisible(t, &s, "四", "三")
		}
		if tc.ms == 83500 {
			checkVisible(t, &s, "四")
		}
	}
	checkVisible(t, &s)
}

func TestNotificationTransientDoesNotDisplaceResults(t *testing.T) {
	var s Session
	defer s.clear()
	base := time.Unix(1000, 0)
	for i, name := range []string{"甲", "乙", "丙"} {
		completeQuote(t, &s, base.Add(time.Duration(i)*time.Second), "gem", Card{Title: name, Price: "1 富豪石"})
	}
	now := base.Add(4 * time.Second)
	_, first := s.start(now, 123, 456, Item{})
	s.Card = Card{Compact: true, Price: "已收到"}
	checkVisible(t, &s, "")
	gen, _ := s.start(now.Add(time.Second), 123, 456, Item{})
	if first.Err() == nil || !s.finish(now.Add(2*time.Second), gen, frameMiss("RECIPE_TITLE", true)) {
		t.Fatal("missing timeout cancellation")
	}
	checkVisible(t, &s, s.Card.Title, "丙", "乙")
	if !s.check(now.Add(6*time.Second), 123, 456) || s.Loading || s.Rarity != "gem" || s.Until != base.Add(82*time.Second) {
		t.Fatal("OCR miss failed to restore the previous timer")
	}
	checkVisible(t, &s, "丙", "乙", "甲")
	gen, ctx := s.start(base.Add(58*time.Second), 123, 456, Item{Name: "新"})
	s.Card = Card{Title: "暫時報價", CachedFrom: "cache"}
	checkVisible(t, &s, "暫時報價", "丙", "乙")
	if !s.check(base.Add(81*time.Second), 123, 456) || s.countdowns(base.Add(81*time.Second)) != [3]int64{0, 1, 0} {
		t.Fatal("expiry blocked by new lookup")
	}
	if s.check(base.Add(82*time.Second), 123, 456) || ctx.Err() == nil || s.finish(base.Add(82*time.Second), gen, Card{Title: "late"}) {
		t.Fatal("restored an expired notification")
	}
}

func TestNotificationRestoreInvalidatesPendingOnly(t *testing.T) {
	var s Session
	defer s.clear()
	base := time.Unix(1000, 0)
	completeQuote(t, &s, base, "currency", Card{Title: "通貨"})
	gen, ctx := s.start(base.Add(8*time.Second), 123, 456, Item{Name: "中途取消"})
	if !s.restore(base.Add(10*time.Second)) || ctx.Err() == nil || s.Gen == gen || s.finish(base.Add(11*time.Second), gen, Card{Title: "遲到"}) {
		t.Fatal("stale result accepted")
	}
	checkVisible(t, &s, "通貨")
	if s.Until != base.Add(80*time.Second) {
		t.Fatal("reset prior timer")
	}
	g, _ := s.start(base.Add(11*time.Second), 123, 456, Item{Name: "新結果"})
	if s.finish(base.Add(12*time.Second), gen, Card{Title: "過時回應"}) || !s.finish(base.Add(15*time.Second), g, Card{Title: "新結果"}) {
		t.Fatal("generation mismatch")
	}
	checkVisible(t, &s, "新結果", "通貨")
	if !s.check(base.Add(80*time.Second), 123, 456) {
		t.Fatal("early expiry")
	}
	checkVisible(t, &s, "新結果")
	if s.check(base.Add(95*time.Second), 123, 456) {
		t.Fatal("extended expiry")
	}
}

func TestNotificationStackCannotCrossOwnersOrResurface(t *testing.T) {
	for _, reason := range []string{"pid", "window", "new owner", "dismiss", "scan"} {
		t.Run(reason, func(t *testing.T) {
			var s Session
			defer s.clear()
			now := time.Unix(1000, 0)
			for _, name := range []string{"A", "B", "C"} {
				completeQuote(t, &s, now, "rare", Card{Title: name})
			}
			g, ctx := s.start(now, 123, 456, Item{})
			switch reason {
			case "pid":
				s.check(now, 124, 456)
			case "window":
				s.check(now, 123, 457)
			case "new owner":
				s.start(now, 124, 457, Item{})
				if len(s.recent) != 0 {
					t.Fatal("history crossed game instances")
				}
				s.clear()
			default:
				s.clear()
			}
			if ctx.Err() == nil || s.Active || len(s.recent) != 0 || s.finish(now, g, Card{Title: "late"}) || s.restore(now) {
				t.Fatal("stack reappeared")
			}
			completeQuote(t, &s, now, "gem", Card{Title: "fresh"})
			checkVisible(t, &s, "fresh")
		})
	}
}

func TestHoldHintDoesNotCountAsPriceOrEnterHistory(t *testing.T) {
	now := time.Unix(100, 0)
	var s Session
	defer s.clear()
	if s.showingLookup(123, 456) {
		t.Fatal("empty interface treated as quote")
	}
	for _, title := range []string{"a", "b", "c"} {
		completeQuote(t, &s, now, "rare", Card{Title: title})
	}
	if !s.showingLookup(123, 456) || s.showingLookup(123, 457) || s.showingLookup(999, 456) {
		t.Fatal("wrong target for hide")
	}
	old, ctx := s.start(now, 123, 456, Item{})
	s.Card = Card{Compact: true, Price: "正在辨識畫面…"}
	if !s.showingLookup(123, 456) {
		t.Fatal("active reading should hide")
	}
	s.clear()
	if ctx.Err() == nil || s.showingLookup(123, 456) {
		t.Fatal("pending lookup not canceled")
	}
	for _, paused := range []bool{true, false, true} {
		s.showMode(now, 123, 456, paused)
		if !s.Active || s.showingLookup(123, 456) || s.settled || s.Loading || s.cancel != nil || len(s.summaries()) > 0 || !s.Card.Notice || !s.Card.Compact || s.Card.Shortcut != "長按 F8" || s.Card.Price == "" {
			t.Fatal("mode hint participated in lookup", s)
		}
		if s.finish(now, old, Card{Title: "late"}) || s.finish(now, s.Gen, Card{Title: "late"}) {
			t.Fatal("stale result accepted")
		}
		if !s.check(now.Add(modeNoticeTime-time.Millisecond), 123, 456) {
			t.Fatal("hint hidden too early")
		}
		now = now.Add(time.Second)
	}
	if s.check(s.Until, 123, 456) || s.Active || len(s.recent) != 0 {
		t.Fatal("hint did not expire")
	}
	s.showMode(now, 123, 456, false)
	completeQuote(t, &s, now, "rare", Card{Title: "after resume"})
	checkVisible(t, &s, "after resume")
	s.showMode(now, 123, 456, true)
	if s.check(now, 123, 5) {
		t.Fatal("hint survived focus loss")
	}
}
