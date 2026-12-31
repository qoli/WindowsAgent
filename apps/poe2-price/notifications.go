package main

import (
	"context"
	"time"
)

const maxNotifications = 3
const modeNoticeTime = 2500 * time.Millisecond

// A completed quote is an immutable display snapshot. It owns no request,
// trace or timer. Returning to it must never send another query or log it twice.
type notification struct {
	card   Card
	rarity string
	until  time.Time
}

// Only the window thread changes the session. The front slot owns the single
// in-flight lookup. Older results keep their original deadlines, newest first.
type Session struct {
	Rarity     string
	Gen        uint64
	Active     bool
	Loading    bool
	PID        uint32
	Window     uintptr
	Until      time.Time
	Card       Card
	cancel     context.CancelFunc
	settled    bool
	modeNotice bool
	recent     []notification
}

func (s *Session) clear() {
	if s.cancel != nil {
		s.cancel()
	}
	*s = Session{Gen: s.Gen + 1}
}

// A pause/resume notice never becomes a quote. A second hold can switch
// modes immediately, even before the previous notice has disappeared.
func (s *Session) showingLookup(pid uint32, h uintptr) bool {
	return s.Active && !s.modeNotice && s.PID == pid && s.Window == h
}

func (s *Session) showMode(now time.Time, pid uint32, h uintptr, paused bool) {
	s.clear()
	s.PID, s.Window = pid, h
	s.Active, s.modeNotice = true, true
	s.Until = now.Add(modeNoticeTime)
	label := "查價已恢復"
	if paused {
		label = "查價已暫停　·　再長按即可恢復"
	}
	s.Card = Card{Compact: true, Notice: true, Shortcut: "長按 F8", Price: label}
}

// All saved results have the same lifetime, so only a suffix can expire.
func (s *Session) prune(now time.Time) {
	for n := len(s.recent); n > 0 && !now.Before(s.recent[n-1].until); n-- {
		s.recent[n-1] = notification{}
		s.recent = s.recent[:n-1]
	}
}

func (s *Session) start(now time.Time, pid uint32, h uintptr, it Item) (uint64, context.Context) {
	var recent []notification
	if s.Active && s.PID == pid && s.Window == h {
		s.prune(now)
		recent = s.recent
		if s.settled && now.Before(s.Until) {
			recent = append([]notification{{s.Card, s.Rarity, s.Until}}, recent...)
		}
	}
	s.clear()
	s.recent = recent
	s.Active = true
	s.Loading = true
	s.PID = pid
	s.Window = h
	s.Rarity = it.Rarity
	s.Until = now.Add(24 * time.Second)
	s.Card = pending(it)
	ctx, cancel := context.WithTimeout(context.Background(), 22*time.Second)
	s.cancel = cancel
	return s.Gen, ctx
}

func (s *Session) finish(now time.Time, gen uint64, result Card) bool {
	if !s.Active || !s.Loading || s.Gen != gen || !now.Before(s.Until) {
		return false
	}
	s.cancel()
	s.cancel = nil
	s.prune(now)
	s.Card = result
	s.Loading = false
	s.Until = now.Add(displayTime)
	if result.Notice && (result.Source == "畫面辨識 OCR" || result.Source == memoryLabel) {
		// A missed frame borrows the front slot briefly without evicting
		// the oldest real result.
		s.Until = now.Add(ocrNoticeTime)
		return true
	}
	s.settled = true
	if len(s.recent) == maxNotifications {
		s.recent[maxNotifications-1] = notification{}
		s.recent = s.recent[:maxNotifications-1]
	}
	return true
}

// Reclaim the front slot when acknowledgement, OCR feedback or a pending
// lookup ends without a result. Invalidate any queued work from that lookup.
func (s *Session) restore(now time.Time) bool {
	s.prune(now)
	pid, h, recent := s.PID, s.Window, s.recent
	s.clear()
	if len(recent) == 0 {
		return false
	}
	first := recent[0]
	s.Active, s.settled = true, true
	s.PID, s.Window = pid, h
	s.Card, s.Rarity, s.Until = first.card, first.rarity, first.until
	s.recent = recent[1:]
	return true
}

func (s *Session) check(now time.Time, pid uint32, h uintptr) bool {
	if !s.Active {
		return false
	}
	if s.PID != pid || s.Window != h {
		s.clear()
		return false
	}
	if !now.Before(s.Until) {
		return s.restore(now)
	}
	s.prune(now)
	return true
}

// During the one-frame read only the small acknowledgement remains, at
// the very bottom of the game. Overlay text must not obscure the next item.
func (s *Session) summaries() []notification {
	if s.Card.Compact && s.Loading {
		return nil
	}
	return s.recent[:min(len(s.recent), maxNotifications-1)]
}

func secondsLeft(until, now time.Time) int64 {
	return int64((max(time.Duration(0), until.Sub(now)) + time.Second - 1) / time.Second)
}

func (s *Session) countdowns(now time.Time) [maxNotifications]int64 {
	var seconds [maxNotifications]int64
	if !s.Loading && !s.Card.Compact {
		seconds[0] = secondsLeft(s.Until, now)
	}
	for i, n := range s.summaries() {
		seconds[i+1] = secondsLeft(n.until, now)
	}
	return seconds
}
