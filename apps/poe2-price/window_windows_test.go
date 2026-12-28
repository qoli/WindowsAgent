package main

import (
	"context"
	"encoding/hex"
	"flag"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/lxn/win"
)

// Each registration captures its own app in the window procedure. Retire
// the class before another test run can reuse the same class name.
func closeTestWindow(t *testing.T, h win.HWND, class string) {
	t.Helper()
	if !win.DestroyWindow(h) {
		t.Error("destroy test window")
	}
	ok, _, err := user.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(ptr(class))), uintptr(win.GetModuleHandle(nil)))
	if ok == 0 {
		t.Error("unregister test window", err)
	}
}

// Deliberate interactive acceptance only. Runs the same lookup, painting and
// expiry paths, without acquiring keyboard focus or modifying the clipboard.
var preview = flag.String("overlay-sample", "", "exchange, alloy, quiver, jewel, cache, cache-failure, market, normal or F8-double, only on a test host")
var cacheKey = flag.String("overlay-cache-key", "", "opt-in digest of a previously priced 31 Chaos Orb stack on the test host")
var brief = flag.Bool("overlay-brief", false, "close the sample after 6 seconds")

func TestPassiveOverlay(t *testing.T) {
	if *preview == "" {
		t.Skip("requires an interactive Windows session")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	exe, _ := os.Executable()
	dir := filepath.Dir(exe)
	engine, err := loadEngine(dir)
	if err != nil {
		t.Fatal(err)
	}
	engine.Config.LogItems, engine.Config.LogQuotes = false, false
	var item Item
	switch *preview {
	case "normal":
		item, _ = parseItem(qualityTiara)
	case "market":
		item, _ = parseItem("物品種類: 細杖\n稀有度: 稀有\n測試樣本\n剃刃細杖\n--------\n物理傷害: 88 到 148\n閃電傷害: 3 到 74\n暴擊率: 13.10%\n每秒攻擊次數: 1.35\n--------\n{ 前綴 (階層:6) }")
	case "jewel":
		item, _ = parseItem(testJewel)
		engine.identifyJewel(&item, strings.Split(testJewel, "\n"))
		if plan := engine.plan(item); len(plan) != 3 || len(plan[0].request.Filters) != 2 {
			t.Fatal("missing jewel filters")
		}
	case "cache", "cache-failure":
		if b, err := hex.DecodeString(*cacheKey); err != nil || len(b) != 32 {
			t.Fatal("explicit digest required")
		}
		item, _ = parseItem("物品種類: 可堆疊通貨\n稀有度: 通貨\n混沌石\n--------\n堆疊數量: 31/40")
		item.trace = priceTrace{source: "clipboard"}
		item.itemKey = *cacheKey
		if *preview == "cache-failure" {
			engine.Variants = nil
		}
	case "exchange":
		item, _ = parseItem("物品種類: 可堆疊通貨\n稀有度: 通貨\n混沌石\n--------\n堆疊數量: 6/20")
	case "alloy":
		item, _ = (&Tooltip{Rarity: "currency", Name: "氣旋合金", Base: "氣旋合金", Action: "recipe", Stack: 1}).item(engine.Bases)
	case "quiver":
		item, _ = (&Tooltip{Rarity: "magic", Name: "聖禮箭袋美洲豹之", Base: "聖禮箭袋美洲豹之", Action: "stash", Corrupted: new(bool), Stats: []string{"+30點敏捷"}}).item(engine.Bases)
	case "F8-double":
	default:
		t.Fatal("bad fixture")
	}
	if *preview != "F8-double" && item.Name == "" {
		t.Fatal("cannot parse sample")
	}
	h, pid := game()
	if h == 0 {
		t.Fatal("game is not foreground")
	}
	a := app{results: make(chan result, 8), engine: engine}
	if err = a.createWindow("PoEPriceAcceptance"); err != nil {
		t.Fatal(err)
	}
	defer closeTestWindow(t, a.h, "PoEPriceAcceptance")
	if _, err = os.Stat(filepath.Join(dir, "query.json")); !os.IsNotExist(err) {
		t.Fatal("another lookup is active")
	}
	seq := sequence()
	if *preview == "F8-double" {
		relay := win.FindWindow(ptr("PoEPriceCopyF8"), nil)
		a.copyEvent(msgDirectOCR, uintptr(relay), uintptr(pid))
		if !a.state.Active || !a.state.Loading || !a.direct || a.state.Card.Shortcut != "F8 ×2" || a.attempt.relay != 0 {
			t.Fatal("F8-double acknowledgement missing")
		}
		t.Log("F8-double acknowledged without a copy attempt")
	} else if *preview == "quiver" || *preview == "alloy" {
		a.direct = true
		a.lookup(item, h, pid)
	} else {
		a.show(item, h, pid)
	}
	var shown time.Time
	var sawCache bool
	var final Card
	start := time.Now()
	for time.Since(start) < 106*time.Second {
		var msg win.MSG
		for win.PeekMessage(&msg, 0, 0, 0, win.PM_REMOVE) {
			win.TranslateMessage(&msg)
			win.DispatchMessage(&msg)
		}
		if h != win.GetForegroundWindow() {
			t.Fatal("foreground changed")
		}
		if a.state.Active && a.state.Loading && a.state.Card.CachedFrom != "" && !sawCache {
			if !win.IsWindowVisible(a.h) || !strings.Contains(a.state.Card.Title, "混沌石") || !strings.Contains(a.state.Card.Source, "正在更新") {
				t.Fatal("incorrect cache card")
			}
			t.Logf("visible SQLite hit after %s", time.Since(start))
			sawCache = true
		}
		if a.state.Active && !a.state.Card.Compact && *preview != "market" && !strings.HasPrefix(a.state.Card.Title, "測試樣本") {
			a.state.Card.Title = "測試樣本  ·  " + a.state.Card.Title
			a.redraw()
		}
		if a.state.Active && !a.state.Loading && shown.IsZero() {
			if !win.IsWindowVisible(a.h) {
				t.Fatal("window hidden at delivery")
			}
			shown = time.Now()
			final = a.state.Card
			t.Logf("pid=%d source=%s delay=%s", pid, final.Source, shown.Sub(start))
			if *preview == "F8-double" && final.Notice && final.Source == "畫面辨識 OCR" {
				if final.Price != "無法確認選中物品" {
					t.Fatal(final.Price)
				}
				t.Log("no verified tooltip, no quote")
				if *brief {
					a.hide("no verified tooltip")
					if seq != sequence() {
						t.Fatal("clipboard changed")
					}
					return
				}
			}
		}
		if *brief && !shown.IsZero() && time.Since(shown) > 6*time.Second {
			a.hide("preview complete")
		}
		if !a.state.Active {
			elapsed := time.Since(shown)
			t.Logf("hidden after %s, unchanged clipboard=%v", elapsed, seq == sequence())
			target := displayTime
			if *brief {
				target = 6 * time.Second
			}
			if shown.IsZero() || elapsed < target-100*time.Millisecond || elapsed > target+500*time.Millisecond || win.IsWindowVisible(a.h) || seq != sequence() {
				t.Fatal("unexpected lifetime")
			}
			if strings.HasPrefix(*preview, "cache") {
				if !sawCache {
					t.Fatal("did not paint a cached price")
				}
				if *preview == "cache-failure" {
					if final.CachedFrom == "" || !strings.Contains(final.Note, "未取得報價") {
						t.Fatal("unlabelled stale quote")
					}
					return
				}
				if final.CachedFrom != "" {
					t.Fatal("price was not refreshed")
				}
			}
			if final.Notice || !strings.Contains(final.Source, "Radar") && !strings.Contains(final.Source, "掛價") && !strings.Contains(final.Source, "交易所") && !strings.Contains(final.Source, "放寬比價") {
				t.Fatal(final.Price)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no expiration")
}

// No real tray icon, hotkey, clipboard read, visible card or game input.
func TestHoldCancelsPendingOverlay(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a := app{results: make(chan result, 2)}
	if err := a.createWindow("PoEPriceHoldTest"); err != nil {
		t.Fatal(err)
	}
	defer closeTestWindow(t, a.h, "PoEPriceHoldTest")
	for _, scan := range []string{"", "synthetic-scan"} {
		a.waiting = 7
		a.pendingScan = scan
		a.attempt = copyAttempt{relay: 10}
		a.direct = true
		a.ocrSeq = 3
		generation, ctx := a.state.start(time.Now(), 1, 2, Item{})
		a.dismiss()
		if ctx.Err() == nil || a.state.Active || a.state.Loading || a.direct || a.attempt.relay != 0 || a.ocrSeq != 0 || win.IsWindowVisible(a.h) {
			t.Fatal("dismiss left pending UI")
		}
		if (a.waiting != 0) != (scan != "") {
			t.Fatal("incorrect clipboard retry disposition")
		}
		for _, late := range []result{{gen: generation, frame: &Item{}}, {gen: generation, card: Card{Price: "late"}}} {
			a.results <- late
			a.handle(msgPrice, 0, 0)
			if a.state.Active || a.state.Card.Price != "" || win.IsWindowVisible(a.h) {
				t.Fatal("late result reopened the overlay")
			}
		}
	}
}

// No visible window, tray icon, keyboard registration, clipboard listener or market.
func TestPauseResumeOffscreen(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a := app{results: make(chan result, 2)}
	const class = "PoEPriceModeTest"
	if err := a.createWindow(class); err != nil {
		t.Fatal(err)
	}
	defer closeTestWindow(t, a.h, class)
	const pid = uint32(123)
	const gameWindow = win.HWND(456)
	now := time.Now()
	warm, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.scan.warming = cancel
	a.scan.warmDone = warm.Done()
	a.waiting = 33
	a.pendingH = gameWindow
	a.attempt = copyAttempt{relay: 11}
	a.direct = true
	a.ocrSeq = 10
	gen, ctx := a.state.start(now, pid, uintptr(gameWindow), Item{})
	a.dismiss()
	if a.paused || ctx.Err() == nil || a.state.Active {
		t.Fatal("first hold should only dismiss")
	}
	a.togglePause(now, gameWindow, pid, 34)
	if !a.paused || !a.state.modeNotice || a.state.Loading || a.last != 34 || warm.Err() == nil || a.waiting != 0 || a.ocrSeq != 0 || a.attempt.relay != 0 || a.direct {
		t.Fatal("pause left work pending")
	}
	if !strings.Contains(a.state.Card.Price, "暫停") || !strings.Contains(a.state.Card.Price, "長按") {
		t.Fatal("missing pause instructions")
	}
	a.setTrayTip()
	if !strings.Contains(syscall.UTF16ToString(a.tray.SzTip[:]), "暫停") {
		t.Fatal("missing tray status")
	}
	for _, late := range []result{{gen: gen, frame: &Item{}}, {gen: gen, card: Card{Price: "late"}}} {
		a.results <- late
		a.handle(msgPrice, 0, 0)
	}
	if !a.state.modeNotice || a.state.Card.Price == "late" {
		t.Fatal("old price overlaid pause")
	}
	a.pendingH, a.waiting = gameWindow, 35
	a.read()
	if a.waiting != 0 {
		t.Fatal("paused retry survived")
	}
	writeTestBitmap(t, a.state, 111, "price-paused.png", now)
	// The second hold lands while the first hint is still on screen.
	a.togglePause(now.Add(time.Second), gameWindow, pid, 36)
	if a.paused || !a.state.modeNotice || !strings.Contains(a.state.Card.Price, "恢復") || a.last != 36 {
		t.Fatal("did not resume immediately")
	}
	a.setTrayTip()
	if strings.Contains(syscall.UTF16ToString(a.tray.SzTip[:]), "暫停") {
		t.Fatal("stale tray status")
	}
	writeTestBitmap(t, a.state, 111, "price-resumed.png", now)
	a.togglePause(now.Add(2*time.Second), gameWindow, pid, 37)
	a.hide("test focus loss")
	if !a.paused || a.state.Active || win.IsWindowVisible(a.h) {
		t.Fatal("pause lost with focus")
	}
	a.pendingScan, a.waiting = "synthetic-scan", 37
	a.togglePause(now.Add(3*time.Second), gameWindow, pid, 38)
	if a.paused || a.pendingScan != "synthetic-scan" || a.waiting != 37 || a.last != 38 || len(a.state.recent) != 0 {
		t.Fatal("lost scan attribution or replayed manual work")
	}
	if win.IsWindowVisible(a.h) {
		t.Fatal("test window became visible")
	}
}
