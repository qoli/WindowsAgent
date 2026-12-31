package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/lxn/win"
	"github.com/qoli/WindowsAgent/apps/poe2-price/internal/f8gate"
	"golang.org/x/sys/windows"
)

const (
	tickID  = 1
	retryID = 2
	// Hidden cards stop the display timer. Keep scan completion independent.
	scanTimerID    = 3
	msgPrice       = win.WM_APP + 1
	msgTray        = win.WM_APP + 2
	msgCopyStart   = win.WM_APP + 3
	msgCopyTimeout = win.WM_APP + 4
	msgCopyFailed  = win.WM_APP + 5
	msgDirectOCR   = win.WM_APP + 9
	msgHold        = win.WM_APP + 10
	msgScanStart   = win.WM_APP + 11
	msgMemory      = win.WM_APP + 12
	msgScanPoll    = win.WM_APP + 7
	msgCheckMode   = win.WM_APP + 8
)

var (
	getSequence = user.NewProc("GetClipboardSequenceNumber")
	getOwner    = user.NewProc("GetClipboardOwner")
	globalSize  = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalSize")
)

type result struct {
	gen      uint64
	card     Card
	progress bool
	frame    *Item
	frameSeq uint32
}
type app struct {
	scan          scanMonitor
	pendingScan   string
	activeTrace   priceTrace
	lastRedraw    [maxNotifications]int64
	h             win.HWND
	tray          win.NOTIFYICONDATA
	engine        *Engine
	state         Session
	scale         int32
	results       chan result
	last, waiting uint32
	retries       int
	pendingH      win.HWND
	pendingPID    uint32
	attempt       copyAttempt
	ocrSeq        uint32
	direct        bool
	paused        bool // Process-local. Session.clear and scan completion leave this alone.
}

func game() (win.HWND, uint32) {
	h := win.GetForegroundWindow()
	var pid uint32
	win.GetWindowThreadProcessId(h, &pid)
	if h == 0 || pid == 0 {
		return 0, 0
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, 0
	}
	defer windows.CloseHandle(p)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(p, 0, &buf[0], &n) != nil {
		return 0, 0
	}
	switch strings.ToLower(filepath.Base(windows.UTF16ToString(buf[:n]))) {
	case "pathofexilesteam.exe", "pathofexile2.exe", "pathofexile2steam.exe":
		return h, pid
	}
	return 0, 0
}
func sequence() uint32 { seq, _, _ := getSequence.Call(); return uint32(seq) }

// Called only under an open clipboard lock for a fresh sequence. PoE can
// leave the owner unset. Reject any nonzero owner belonging to another app.
func readItem(seq, pid uint32) (string, bool) {
	const none = ""
	if sequence() != seq || !win.IsClipboardFormatAvailable(win.CF_UNICODETEXT) {
		return none, false
	}
	owner, _, _ := getOwner.Call()
	if owner != 0 {
		var who uint32
		win.GetWindowThreadProcessId(win.HWND(owner), &who)
		if who != pid {
			return none, false
		}
	}
	handle := win.GetClipboardData(win.CF_UNICODETEXT)
	if handle == 0 {
		return none, false
	}
	size, _, _ := globalSize.Call(uintptr(handle))
	if size < 32 || size > 131072 {
		return none, false
	}
	data := win.GlobalLock(win.HGLOBAL(handle))
	if data == nil {
		return none, false
	}
	defer win.GlobalUnlock(win.HGLOBAL(handle))
	s := unsafe.Slice((*uint16)(data), int(size/2))
	if s[0] != '物' && s[0] != 'I' && s[0] != 0xfeff {
		return none, false
	}
	for i, c := range s {
		if c == 0 {
			text := string(utf16.Decode(s[:i]))
			return text, isItemCopy(text)
		}
	}
	return none, false
}
func (a *app) scanChanged(id string) {
	if id == "" {
		// Consume the last sequence. A pending retry keeps its original
		// attribution. Nothing is submitted or redisplayed on exit.
		a.last = sequence()
		return
	}
	if a.waiting != 0 && a.pendingScan == "" {
		a.pendingScan = id
	}
	if relay := win.FindWindow(ptr("PoEPriceCopyF8"), nil); relay != 0 {
		win.PostMessage(relay, msgScanStart, uintptr(a.h), 0)
	}
	a.hide(snapshotAction)
}

func (a *app) changed() {
	seq := sequence()
	if seq == 0 || seq == a.last {
		return
	}
	a.last = seq
	if a.ocrSeq != 0 {
		a.cancelRead("new clipboard")
	}
	win.KillTimer(a.h, retryID)
	a.pendingH, a.pendingPID = game()
	a.waiting = 0
	a.pendingScan = ""
	a.retries = 0
	if a.pendingH != 0 {
		a.waiting = seq
		a.pendingScan = a.scan.copySource()
		if a.pendingScan != "" {
			if a.state.Active {
				a.hide(snapshotAction)
			}
			// Let the scanner consume its own copy first. Only accept the
			// unchanged sequence, and never queue a replay for after the scan.
			if !a.engine.Config.LogItems || win.SetTimer(a.h, retryID, 25, 0) == 0 {
				a.waiting = 0
			}
			return
		}
		a.read()
	}
}
func (a *app) read() {
	win.KillTimer(a.h, retryID)
	scanID := a.scan.classify(a.pendingScan, "")
	if a.paused && scanID == "" {
		// Consume the update without opening the clipboard or logging
		// a manual item. Explicit snapshot copies retain their provenance.
		a.waiting = 0
		return
	}
	if a.waiting == 0 || a.pendingH == 0 || sequence() != a.waiting || win.GetForegroundWindow() != a.pendingH {
		a.waiting = 0
		return
	}
	if !win.OpenClipboard(a.h) {
		a.retries++
		if a.retries <= 10 && win.SetTimer(a.h, retryID, 22, 0) != 0 {
			return
		}
		a.waiting = 0
		log.Print("clipboard busy")
		if scanID == "" {
			a.rejectCopy("剪貼簿忙碌中，請再試一次")
		}
		return
	}
	seq := a.waiting
	a.waiting = 0
	text, ok := readItem(seq, a.pendingPID)
	win.CloseClipboard()
	if sequence() != seq || win.GetForegroundWindow() != a.pendingH {
		return
	}
	if !ok {
		log.Print("clipboard update rejected (source, format or item)")
		if scanID == "" {
			a.rejectCopy("收到資料，無法辨識物品格式")
		}
		return
	}
	trace, price := a.engine.recordCopy(text, time.Now(), scanID)
	if !price {
		return
	}
	it, parsed := parseWithIndex(text, a.engine.templates)
	if !parsed {
		trace.event("unsupported", map[string]any{"reason": "item format"})
		log.Print("unsupported item")
		a.rejectCopy("已收到物品，暫不支援這個類別")
		return
	}
	a.engine.identifyJewel(&it, strings.Split(text, "\n"))
	it.itemKey = clipboardKey(text)
	it.trace = trace
	a.show(it, a.pendingH, a.pendingPID)
}
func (a *app) show(it Item, h win.HWND, pid uint32) {
	a.attempt = copyAttempt{}
	a.direct = false
	a.ocrSeq = 0
	a.lookup(it, h, pid)
}

func (a *app) lookup(it Item, h win.HWND, pid uint32) {
	if a.activeTrace.check != it.trace.check {
		a.activeTrace.end("superseded")
	}
	a.activeTrace = it.trace
	it.trace.received(it)
	gen, ctx := a.state.start(time.Now(), pid, uintptr(h), it)
	kind := "剪貼簿"
	if it.trace.source == memorySource {
		kind = memoryLabel
		a.state.Card.Source = kind
		a.state.Card.Detail = "已讀取選中物品，正在比對可見屬性"
	} else if a.ocrSeq != 0 || a.direct {
		kind = "畫面辨識 OCR"
		if a.direct {
			kind = "F8 雙擊 OCR"
		}
		a.state.Card.Source = kind
		a.state.Card.Detail = "僅比較可辨識的資料，請核對名稱和條件"
	} else if it.Advanced {
		kind = "進階"
	}
	log.Printf("lookup %d %s advanced=%v source=%s", gen, it.Rarity, it.Advanced, it.trace.source)
	a.position()
	if !a.state.Active {
		return
	}
	win.SetTimer(a.h, tickID, 100, 0)
	go func() {
		card := a.engine.lookup(ctx, it, func(stage Card) {
			if ctx.Err() != nil {
				return
			}
			stage.Source += "   ·   " + kind
			a.deliver(result{gen: gen, card: stage, progress: true})
		})
		card.Source += "   ·   " + kind
		a.deliver(result{gen: gen, card: card})
	}()
}
func (a *app) deliver(r result) {
	select {
	case a.results <- r:
		win.PostMessage(a.h, msgPrice, 0, 0)
	case <-time.After(time.Second):
	}
}

func (a *app) feedback(h win.HWND, pid uint32, label string, loading bool, lifetime time.Duration) (uint64, context.Context) {
	a.activeTrace.end("superseded")
	a.activeTrace = priceTrace{}
	now := time.Now()
	gen, ctx := a.state.start(now, pid, uintptr(h), Item{})
	a.state.Loading = loading
	a.state.Until = now.Add(lifetime)
	key := "PL / F8"
	if a.direct {
		key = "F8 ×2"
	}
	a.state.Card = Card{Shortcut: key, Compact: true, Price: label, Notice: !loading}
	a.position()
	if a.state.Active {
		win.SetTimer(a.h, tickID, 100, 0)
	}
	return gen, ctx
}
func (a *app) rejectCopy(label string) {
	if a.attempt.relay == 0 {
		return
	}
	h, pid := game()
	old := a.attempt
	a.attempt = copyAttempt{}
	if uintptr(h) == old.game && pid == old.pid {
		a.feedback(h, pid, label, false, 3500*time.Millisecond)
	}
}
func (a *app) copyEvent(msg uint32, w, l uintptr) {
	if w == 0 || win.HWND(w) != win.FindWindow(ptr("PoEPriceCopyF8"), nil) {
		return
	}
	h, pid := game()
	if h == 0 || pid == 0 {
		return
	}
	if msg == msgHold {
		if l != uintptr(pid) {
			return
		}
		if a.state.showingLookup(pid, uintptr(h)) && win.IsWindowVisible(a.h) {
			a.dismiss()
			return
		}
	} else if a.paused {
		return
	}
	a.scan.check()
	if a.scan.id != "" || win.GetForegroundWindow() != h {
		return
	}
	if msg == msgHold {
		a.togglePause(time.Now(), h, pid, sequence())
		a.position()
		if a.state.Active && win.SetTimer(a.h, tickID, 100, 0) == 0 {
			a.hide("mode notice timer unavailable")
		}
		return
	}
	if msg == msgDirectOCR || msg == msgMemory {
		if l != uintptr(pid) || msg == msgMemory && !a.engine.Config.MemoryTooltip || msg == msgDirectOCR && !a.engine.Config.DirectOCR {
			return
		}
		a.disarmManualCopy()
		a.attempt = copyAttempt{}
		if msg == msgMemory {
			a.startMemory(h, pid)
		} else {
			a.startOCR(h, pid, true)
		}
		return
	}
	// A late message from an old relay cannot start a copy-timeout OCR.
	if a.engine.Config.MemoryTooltip {
		return
	}
	if msg == msgCopyFailed {
		a.rejectCopy("送鍵未完成，請鬆開修飾鍵再試")
		return
	}
	if uint32(l) != a.last || a.last == 0 || sequence() != a.last {
		return
	}
	if msg == msgCopyStart {
		a.direct = false
		a.ocrSeq = 0
		a.attempt = copyAttempt{relay: w, game: uintptr(h), pid: pid, before: a.last, at: time.Now()}
		a.feedback(h, pid, "已收到，正在讀取物品…", true, 2200*time.Millisecond)
		log.Print("acknowledged")
		return
	}
	if !a.attempt.consume(time.Now(), w, uintptr(h), pid, a.last) {
		return
	}
	if !a.engine.Config.TooltipOnTimeout {
		a.engine.beginTrace("relay").event("copyTimeout", map[string]any{"ocr": false})
		a.feedback(h, pid, "未複製物品，倉庫請先開聊天面板", false, 3500*time.Millisecond)
		return
	}
	a.startOCR(h, pid, false)
}

func (a *app) startMemory(h win.HWND, pid uint32) {
	a.ocrSeq, a.direct = 0, false
	gen, ctx := a.feedback(h, pid, "已收到，正在讀取選中物品…", true, 4*time.Second)
	if !a.state.Active {
		return
	}
	trace := a.engine.beginTrace(memorySource)
	a.activeTrace = trace
	trace.event("memoryRequested", map[string]any{"trigger": "F8-single"})
	go func() {
		start := time.Now()
		m, status := currentTooltip(ctx, uintptr(h), pid)
		var it Item
		if status == "ITEM" {
			var ok bool
			it, ok = a.engine.memoryObservation(m)
			if !ok {
				status = "UNSUPPORTED"
			}
		}
		if ctx.Err() != nil {
			return
		}
		ms := time.Since(start).Milliseconds()
		log.Printf("memory %d %s %dms", gen, status, ms)
		if status != "ITEM" {
			trace.event("memoryMiss", map[string]any{"reason": status, "elapsedMs": ms})
			a.deliver(result{gen: gen, card: memoryMiss(status, a.engine.Config.DirectOCR)})
			return
		}
		it.trace = trace
		a.deliver(result{gen: gen, frame: &it})
	}()
}

func (a *app) startOCR(h win.HWND, pid uint32, direct bool) {
	a.direct = direct
	seq, trigger, label := a.last, "timeout", "剪貼簿逾時，正在辨識畫面…"
	if direct {
		// The dedicated hotkey never reads or waits for the clipboard.
		seq, trigger, label = 0, directTrigger, "已收到，正在辨識畫面…"
	}
	a.ocrSeq = seq
	gen, ctx := a.feedback(h, pid, label, true, 9*time.Second)
	if !a.state.Active {
		return
	}
	log.Printf("%s OCR %d", trigger, gen)
	trace := a.engine.beginTrace("ocr")
	a.activeTrace = trace
	if direct {
		trace.event("ocrRequested", map[string]any{"trigger": trigger})
	} else {
		trace.event("copyTimeout", map[string]any{"ocr": true})
	}
	go func() {
		it, reason := a.engine.readFrame(ctx, pid, trigger, trace.check)
		if ctx.Err() != nil {
			return
		}
		if reason != "" {
			trace.event("ocrMiss", map[string]any{"reason": reason})
			log.Print("OCR skipped ", reason)
			a.deliver(result{gen: gen, card: frameMiss(reason, direct), frameSeq: seq})
			return
		}
		it.trace = trace
		a.deliver(result{gen: gen, frame: &it, frameSeq: seq})
	}()
}

// A scan-owned archival read must keep its original attribution.
func (a *app) disarmManualCopy() {
	if a.pendingScan == "" {
		win.KillTimer(a.h, retryID)
		a.pendingH = 0
		a.waiting = 0
		a.pendingPID = 0
	}
}
func (a *app) dismiss() {
	a.disarmManualCopy()
	a.hide("F8 hold")
}

func (a *app) togglePause(now time.Time, h win.HWND, pid, seq uint32) {
	a.disarmManualCopy()
	a.endAttempt("F8 mode change")
	// Ignore already queued clipboard notifications on either transition.
	a.last = seq
	a.paused = !a.paused
	if a.paused {
		a.scan.stopWarming()
	}
	a.state.showMode(now, pid, uintptr(h), a.paused)
	if a.tray.HWnd != 0 {
		a.setTrayTip()
		win.Shell_NotifyIcon(win.NIM_MODIFY, &a.tray)
	}
	log.Printf("F8 pricing paused=%t", a.paused)
}

func (a *app) setTrayTip() {
	tip := "PoE 2 查價 · 右鍵退出"
	if a.paused {
		tip = "PoE 2 查價已暫停 · 遊戲內長按 F8 恢復 · 右鍵退出"
	}
	clear(a.tray.SzTip[:])
	copy(a.tray.SzTip[:], utf16.Encode([]rune(tip)))
}
func (a *app) hide(reason string) {
	win.ShowWindow(a.h, win.SW_HIDE)
	win.KillTimer(a.h, tickID)
	a.state.clear()
	a.endAttempt(reason)
	log.Print("hidden ", reason)
}
func (a *app) endAttempt(reason string) {
	a.activeTrace.end(reason)
	a.activeTrace = priceTrace{}
	a.direct = false
	a.attempt = copyAttempt{}
	a.ocrSeq = 0
}

// A new clipboard sequence invalidates only the outstanding fallback OCR.
// Focus loss, scans and a deliberate dismissal always clear the entire stack.
func (a *app) cancelRead(reason string) {
	if !a.state.restore(time.Now()) {
		a.hide(reason)
		return
	}
	a.endAttempt(reason)
	a.position()
}

func (a *app) tick(now time.Time) {
	h := win.GetForegroundWindow()
	var pid uint32
	win.GetWindowThreadProcessId(h, &pid)
	if a.ocrSeq != 0 && sequence() != a.ocrSeq {
		a.cancelRead("clipboard changed")
		return
	}
	gen, count := a.state.Gen, len(a.state.summaries())
	if !a.state.check(now, pid, uintptr(h)) {
		a.hide("timeout-or-focus")
		return
	}
	if a.state.Gen != gen {
		a.endAttempt("timeout")
		a.position()
	} else if count != len(a.state.summaries()) {
		a.position()
	} else if seconds := a.state.countdowns(now); seconds != a.lastRedraw {
		// Countdowns have independent second boundaries, including while
		// a new price is pending. Keep the 100ms focus check inexpensive.
		a.lastRedraw = seconds
		a.redraw()
	}
}
func (a *app) handle(msg uint32, w, l uintptr) uintptr {
	switch msg {
	case msgCheckMode:
		if w == 0 || win.HWND(w) != win.FindWindow(ptr("PoEPriceCopyF8"), nil) {
			return uintptr(f8gate.Unavailable)
		}
		a.scan.check()
		return uintptr(f8gate.Current(a.scan.id != "", a.paused, a.engine.Config.MemoryTooltip))
	case msgScanPoll:
		a.scan.consume()
	case msgCopyStart, msgCopyTimeout, msgCopyFailed, msgDirectOCR, msgHold, msgMemory:
		a.copyEvent(msg, w, l)
	case win.WM_CLIPBOARDUPDATE:
		a.changed()
	case win.WM_TIMER:
		if w == scanTimerID {
			a.scan.poll(a.state.Active)
			return 0
		}
		if w == retryID {
			a.read()
			return 0
		}
		if w != tickID || !a.state.Active {
			return 0
		}
		a.tick(time.Now())
	case msgPrice:
		select {
		case r := <-a.results:
			if a.paused || a.scan.id != "" || r.gen != a.state.Gen || !a.state.Active || !a.state.Loading {
				return 0
			}
			// The scan may have started while this response was in flight.
			a.scan.check()
			if a.scan.id != "" || r.gen != a.state.Gen {
				return 0
			}
			if a.ocrSeq != 0 && (sequence() != a.ocrSeq || r.frameSeq != 0 && r.frameSeq != a.ocrSeq) {
				a.cancelRead("clipboard changed")
				return 0
			}
			if r.progress {
				if time.Now().Before(a.state.Until) {
					a.state.Card = r.card
					a.position()
					if a.state.Active {
						a.activeTrace.report("interim", r.card)
					}
					log.Printf("interim %d %s", r.gen, r.card.Source)
				}
				return 0
			}
			if r.frame != nil {
				h, pid := game()
				memory := r.frame.trace.source == memorySource && a.engine.Config.MemoryTooltip
				if (memory || a.direct || a.ocrSeq != 0) && h != 0 && a.state.PID == pid && a.state.Window == uintptr(h) && time.Now().Before(a.state.Until) {
					a.lookup(*r.frame, h, pid)
				} else {
					a.cancelRead("stale observation")
				}
				return 0
			}
			if a.state.finish(time.Now(), r.gen, r.card) {
				a.ocrSeq = 0
				a.direct = false
				a.position()
				if a.state.Active {
					a.activeTrace.report("display", r.card)
					a.activeTrace = priceTrace{}
					log.Printf("display %d %s %.1fs cards=%d", r.gen, r.card.Source, time.Until(a.state.Until).Seconds(), 1+len(a.state.summaries()))
				}
			}
		default:
		}
	case win.WM_ERASEBKGND:
		return 1
	case win.WM_PAINT:
		a.paint()
	case win.WM_MOUSEACTIVATE:
		return 3 // MA_NOACTIVATE
	case win.WM_NCHITTEST:
		return ^uintptr(0) // HTTRANSPARENT
	case msgTray:
		if uint32(l) == win.WM_RBUTTONUP {
			log.Print("exit requested by tray")
			win.DestroyWindow(a.h)
		}
	case win.WM_CLOSE:
		log.Print("window close requested")
		return win.DefWindowProc(a.h, msg, w, l)
	case win.WM_DESTROY:
		win.KillTimer(a.h, scanTimerID)
		a.activeTrace.end("exit")
		if a.tray.HWnd != 0 {
			stopF8()
		}
		a.state.clear()
		user.NewProc("RemoveClipboardFormatListener").Call(uintptr(a.h))
		win.Shell_NotifyIcon(win.NIM_DELETE, &a.tray)
		win.PostQuitMessage(0)
	default:
		return win.DefWindowProc(a.h, msg, w, l)
	}
	return 0
}
func (a *app) createWindow(class string) error {
	user.NewProc("SetProcessDpiAwarenessContext").Call(^uintptr(3))
	name := ptr(class)
	inst := win.GetModuleHandle(nil)
	wc := win.WNDCLASSEX{HInstance: inst, LpszClassName: name, LpfnWndProc: syscall.NewCallback(func(h win.HWND, m uint32, w, l uintptr) uintptr {
		if a.h == 0 {
			return win.DefWindowProc(h, m, w, l)
		}
		return a.handle(m, w, l)
	})}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if win.RegisterClassEx(&wc) == 0 {
		return errors.New("register window")
	}
	a.h = win.CreateWindowEx(win.WS_EX_TOPMOST|win.WS_EX_NOACTIVATE|win.WS_EX_TOOLWINDOW|win.WS_EX_TRANSPARENT|win.WS_EX_LAYERED, name, ptr("PoE 2 · 查價"), win.WS_POPUP, 0, 0, 0, 0, 0, 0, inst, nil)
	if a.h == 0 {
		return errors.New("create window")
	}
	// Pure black is reserved for transparent gaps between notifications.
	if ok, _, _ := setLayered.Call(uintptr(a.h), 0, 236, 3 /* LWA_COLORKEY | LWA_ALPHA */); ok == 0 {
		return errors.New("opacity")
	}
	return nil
}
func (a *app) run() error {
	if err := a.createWindow("PoEPriceClipboardOverlay"); err != nil {
		return err
	}
	fonts := overlayFonts()
	log.Printf("overlay fonts title=%q text=%q price=%q", fonts.title.name, fonts.regular.name, fonts.price.name)
	inst := win.GetModuleHandle(nil)
	a.last = sequence()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	h := a.h
	a.scan = scanMonitor{
		reader: newSnapshotReader(os.Getenv("LOCALAPPDATA")), ctx: ctx,
		result: make(chan scanPoll, 1), transition: a.scanChanged,
		wake: func() { win.PostMessage(h, msgScanPoll, 0, 0) },
	}
	if win.SetTimer(a.h, scanTimerID, uint32(snapshotPoll/time.Millisecond), 0) == 0 {
		return errors.New("register snapshot timer")
	}
	a.scan.check()
	if !win.AddClipboardFormatListener(a.h) {
		return errors.New("register listener")
	}
	icon, _, _ := user.NewProc("LoadIconW").Call(uintptr(inst), 1)
	if icon == 0 {
		icon, _, _ = user.NewProc("LoadIconW").Call(0, win.IDI_APPLICATION)
	}
	a.tray = win.NOTIFYICONDATA{HWnd: a.h, UID: 1, UFlags: win.NIF_ICON | win.NIF_TIP | win.NIF_MESSAGE, UCallbackMessage: msgTray, HIcon: win.HICON(icon)}
	a.tray.CbSize = uint32(unsafe.Sizeof(a.tray))
	a.setTrayTip()
	if !win.Shell_NotifyIcon(win.NIM_ADD, &a.tray) {
		log.Print("tray unavailable")
	}
	log.Print("listening")
	log.Printf("F8 memory=%v directOCR=%v", a.engine.Config.MemoryTooltip, a.engine.Config.DirectOCR)
	if len(os.Args) == 2 && os.Args[1] == "--with-f8" {
		launchF8(a.engine.Dir)
	}
	if a.scan.id == "" {
		a.warmTables(ctx)
	}
	var m win.MSG
	for win.GetMessage(&m, 0, 0, 0) > 0 {
		win.TranslateMessage(&m)
		win.DispatchMessage(&m)
	}
	log.Print("stopped")
	return nil
}

// Prefetch public, account-independent tables. No items are sent.
func (a *app) warmTables(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	a.scan.warming = cancel
	a.scan.warmDone = ctx.Done()
	go func() {
		if _, err := a.engine.exchangeRates(ctx, "Currency"); err != nil {
			log.Print("exchange unavailable")
		} else {
			log.Print("exchange ready")
		}
	}()
	go func() {
		if _, err := a.engine.radar(ctx); err != nil {
			log.Print("market table unavailable")
		} else {
			log.Print("market table ready")
		}
	}()
}
func loadEngine(dir string) (*Engine, error) {
	var e Engine
	e.Dir = dir
	conf, err := boundedRead(filepath.Join(dir, "settings.json"), 4096)
	if err != nil || json.Unmarshal(conf, &e.Config) != nil || !e.Config.valid() {
		return nil, errors.New("check settings.json")
	}
	if e.Config.OfficialMarket || e.Config.TooltipOnTimeout || e.Config.DirectOCR || e.Config.MemoryTooltip || e.Config.POE2Way {
		b, err := boundedRead(filepath.Join(dir, "bases.json"), 2<<20)
		if err != nil || json.Unmarshal(b, &e.Bases) != nil || len(e.Bases) < 1 {
			return nil, errors.New("check bases.json")
		}
		v, err := boundedRead(filepath.Join(dir, "variants.json"), 2<<20)
		if err != nil || json.Unmarshal(v, &e.Variants) != nil || len(e.Variants) < 1 {
			return nil, errors.New("check variants.json")
		}
		stats, err := boundedRead(filepath.Join(dir, "jewels.json"), 1<<20)
		if err != nil || json.Unmarshal(stats, &e.Jewels) != nil || len(e.Jewels) == 0 {
			return nil, errors.New("check jewels.json")
		}
		if e.Config.SmartPricing && e.Config.OfficialMarket || e.Config.POE2Way {
			e.templates, err = loadModifierIndex(dir)
			if err != nil {
				log.Print("smart pricing unavailable: ", err)
			} else {
				log.Printf("smart pricing ready: %d templates", len(e.templates))
			}
		}
	}
	return &e, nil
}
func launchF8(dir string) {
	if win.FindWindow(ptr("PoEPriceCopyF8"), nil) != 0 {
		return
	}
	cmd := exec.Command(filepath.Join(dir, "PoE2CopyF8.exe"))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if cmd.Start() == nil {
		cmd.Process.Release()
	} else {
		log.Print("F8 launch failed")
	}
}
func stopF8() {
	if h := win.FindWindow(ptr("PoEPriceCopyF8"), nil); h != 0 {
		win.PostMessage(h, win.WM_CLOSE, 0, 0)
	}
}
func main() {
	runtime.LockOSThread()
	if len(os.Args) == 2 && os.Args[1] == "--read-tooltip" {
		if err := reportTooltip(os.Stdout); err != nil {
			os.Exit(1)
		}
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	dir := filepath.Dir(exe)
	if len(os.Args) == 2 && os.Args[1] == "--quit" {
		stopF8()
		h := win.FindWindow(ptr("PoEPriceClipboardOverlay"), nil)
		if h != 0 {
			win.PostMessage(h, win.WM_CLOSE, 0, 0)
		}
		return
	}
	lock, err := windows.CreateMutex(nil, false, ptr("Local\\PoE2Price.Clipboard.v1"))
	if err != nil {
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) && len(os.Args) == 2 && os.Args[1] == "--with-f8" && win.FindWindow(ptr("PoEPriceClipboardOverlay"), nil) != 0 {
			launchF8(dir)
		}
		return
	}
	defer windows.CloseHandle(lock)
	path := filepath.Join(dir, "status.log")
	if st, err := os.Stat(path); err == nil && st.Size() > 128<<10 {
		os.Remove(path)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	log.SetOutput(f)
	log.SetFlags(log.Ldate | log.Ltime | log.Lmicroseconds)
	e, err := loadEngine(dir)
	if err != nil {
		log.Print(err)
		return
	}
	fmt.Fprintln(f, "---")
	a := app{results: make(chan result, 8), engine: e}
	if err := a.run(); err != nil {
		log.Print(err)
	}
}
