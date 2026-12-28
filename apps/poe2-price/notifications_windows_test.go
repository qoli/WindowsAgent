package main

import (
	"flag"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lxn/win"
)

func stackExamples(now time.Time) []notification {
	currency := Card{
		Title: "奇術熔劑（等級 19） × 1", Source: "通貨交易所   ·   F8 雙擊 OCR",
		Price: "≈ 0.00379 D", Reference: "估值約 1.42 崇高石   ·   不含金幣手續費",
	}
	v := appraisalView{}
	for i, step := range samplePlan(3) {
		r := Response{Total: 13, Offers: sampleOffers("divine", 1, 2, 3, 4, 5), SampledAt: now.Unix()}
		if i == 0 {
			r.Total, r.Offers = 0, nil
		} else if i == 2 {
			r.Offers = sampleOffers("exalted", 1, 1, 1, 1, 2)
		}
		v.Rounds = append(v.Rounds, projectRound(step, appraisalRoundRequest{ID: string(rune('a' + i)), Round: i + 1}, r, map[string]float64{"exalted": .002}))
	}
	jewel := v.card(Item{Name: "星辰之心", Base: "綠寶石"}, "", "")
	jewel.Source += "   ·   進階"
	gem := (Response{Total: 2906, Offers: sampleOffers("regal", 1, 1, 1, 1, 1)}).price(Item{Name: "天墜", Rarity: "gem", Metrics: map[string]float64{"gemLevel": 20}}, "未汙染  ·  同名同級  ·  不限品質及插槽")
	gem.Source += "   ·   F8 雙擊 OCR"
	return []notification{{currency, "currency", now.Add(9 * time.Second)}, {jewel, "rare", now.Add(46 * time.Second)}, {gem, "gem", now.Add(displayTime)}}
}

func TestNotificationBitmap(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	now := time.Now()
	cards := stackExamples(now)
	var s Session
	defer s.clear()
	for _, n := range cards {
		completeQuote(t, &s, n.until.Add(-displayTime), n.rarity, n.card)
	}
	if s.recent[0].card.appraisal.SelectedRequestID != "b" || s.recent[0].card.Price != "≈ 2–4 D" {
		t.Fatal("wrong primary", s.recent[0].card)
	}
	for _, pct := range []int32{78, 85, 100, 111, 165} {
		name := ""
		if pct == 111 {
			name = "notification-stack.png"
		}
		img := writeTestBitmap(t, s, pct, name, now)
		c := canvas{pct: pct}
		_, y := frontDimensions(s)
		for _, n := range s.summaries() {
			for x := 0; x < img.Bounds().Max.X; x++ {
				p := img.RGBAAt(x, int(c.u(y+3)))
				if p.R != 0 || p.G != 0 || p.B != 0 {
					t.Fatalf("paint in transparent gap at %d", x)
				}
			}
			y += notificationGap
			height := summaryLayout(n.card).height()
			// Both the name and price line, plus secondary text and clock,
			// must produce glyphs in their own parts of the native bitmap.
			for _, b := range [][4]int32{{26, 3, 320, 42}, {430, 3, 694, 42}, {26, height - 34, 420, height - 4}, {616, height - 34, 694, height - 4}} {
				ink := 0
				for py := c.u(y + b[1]); py < c.u(y+b[3]); py++ {
					for px := c.u(b[0]); px < c.u(b[2]); px++ {
						pixel := img.RGBAAt(int(px), int(py))
						if pixel.G > 125 {
							ink++
						}
					}
				}
				if ink < 24 {
					t.Fatalf("missing text at scale %d, rect %v", pct, b)
				}
			}
			y += height
		}
		if int(c.u(y)) != img.Bounds().Dy() {
			t.Fatal("stack height mismatch")
		}
	}
	// A long set of mixed currencies and an explicitly dated cache entry.
	long := Card{Title: "星光之印  ·  多稜寶石", Source: "同類掛價   ·   進階", Price: "12 崇高石   ·   1 混沌石   ·   15 點金石\n20 增幅石   ·   10 神聖石", Detail: "物品等級 ≥ 82   ·   品質 ≥ 15%"}
	s.Card, s.Rarity = cards[1].card, "rare"
	s.recent[0].card, s.recent[0].rarity = long, "magic"
	s.recent[1].card = Card{Title: "黑陽之冠  ·  纏繞巨盔", Price: "≈ 0.95–1 E", Source: "快取  ·  12/28 01:15:03  ·  上次報價", CachedFrom: "cache"}
	s.recent[1].rarity = "unique"
	writeTestBitmap(t, s, 111, "notification-smart.png", now)
	q := summaryLayout(long)
	for _, currency := range []string{"崇高石", "混沌石", "點金石", "增幅石", "神聖石"} {
		if !strings.Contains(strings.Join(q.prices, ""), currency) {
			t.Fatal("missing currency", currency)
		}
	}
	if !strings.Contains(summaryLayout(s.recent[1].card).caption, "快取") {
		t.Fatal("lost historical price warning")
	}
}

var showStack = flag.Bool("show-notifications", false, "brief non-activating notification test over a foreground game")

// Opt in only. No hotkey, clipboard listener, market request or production journal.
// Backdate three synthetic results to exercise the last eight seconds of their
// independent deadlines with the real window, display timer and message pump.
func TestLiveNotificationStack(t *testing.T) {
	if !*showStack {
		t.Skip("requires a foreground game")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h, pid := game()
	if h == 0 {
		t.Fatal("game is not foreground")
	}
	a := app{results: make(chan result, 2)}
	if err := a.createWindow("PoEPriceStackAcceptance"); err != nil {
		t.Fatal(err)
	}
	defer closeTestWindow(t, a.h, "PoEPriceStackAcceptance")
	now := time.Now()
	for i, n := range stackExamples(now) {
		stamp := now.Add(time.Duration(4+2*i)*time.Second - displayTime)
		g, _ := a.state.start(stamp, pid, uintptr(h), Item{Rarity: n.rarity})
		n.card.Title = "測試  ·  " + n.card.Title
		if !a.state.finish(stamp, g, n.card) {
			t.Fatal("reject")
		}
	}
	a.position()
	if !win.IsWindowVisible(a.h) || win.SetTimer(a.h, tickID, 100, 0) == 0 {
		t.Fatal("test window unavailable")
	}
	var counts []int
	for time.Since(now) < 10*time.Second {
		var msg win.MSG
		for win.PeekMessage(&msg, 0, 0, 0, win.PM_REMOVE) {
			win.TranslateMessage(&msg)
			win.DispatchMessage(&msg)
		}
		if win.GetForegroundWindow() != h {
			t.Fatal("foreground changed")
		}
		n := 0
		if a.state.Active {
			n = 1 + len(a.state.summaries())
			var r win.RECT
			w, height := dimensions(a.state)
			c := canvas{pct: a.scale}
			if !win.IsWindowVisible(a.h) || !win.GetClientRect(a.h, &r) || r.Right != c.u(w) || r.Bottom != c.u(height) {
				t.Fatal("window bounds mismatch")
			}
		}
		if len(counts) == 0 || counts[len(counts)-1] != n {
			elapsed := time.Since(now)
			t.Logf("%d visible after %v", n, elapsed)
			if n != 3-len(counts) {
				t.Fatal("out of order expiry")
			}
			if n < 3 {
				want := time.Duration(8-2*n) * time.Second
				if elapsed < want-50*time.Millisecond || elapsed > want+650*time.Millisecond {
					t.Fatal("unexpected expiry duration")
				}
			}
			counts = append(counts, n)
		}
		if n == 0 {
			if len(counts) != 4 || win.IsWindowVisible(a.h) {
				t.Fatal("notification did not hide")
			}
			return
		}
		time.Sleep(12 * time.Millisecond)
	}
	t.Fatal("no expiration")
}
