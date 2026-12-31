// Foreground-only hotkeys. Memory mode never sends a key chord.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/lxn/win"
	"github.com/qoli/WindowsAgent/apps/poe2-price/internal/f8gate"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/windowsinput"
	"golang.org/x/sys/windows"
)

var (
	user       = windows.NewLazySystemDLL("user32.dll")
	getKey     = user.NewProc("GetAsyncKeyState")
	register   = user.NewProc("RegisterHotKey")
	unregister = user.NewProc("UnregisterHotKey")
	getSeq     = user.NewProc("GetClipboardSequenceNumber")
	checkMode  = user.NewProc("SendMessageTimeoutW")
	className  = ptr("PoEPriceCopyF8")
	overlay    = ptr("PoEPriceClipboardOverlay")
)

func ptr(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

const hotkey = 8
const trayID = win.WM_APP + 44
const msgCopyStart = win.WM_APP + 3
const msgCopyTimeout = win.WM_APP + 4
const msgCopyFailed = win.WM_APP + 5
const msgCheckMode = win.WM_APP + 8
const msgDirectOCR = win.WM_APP + 9
const msgHold = win.WM_APP + 10
const msgScanStart = win.WM_APP + 11
const msgMemory = win.WM_APP + 12
const gestureTimer = 2

type relay struct {
	press              f8Press
	gestureView        win.HWND
	window, game       win.HWND
	identity           foreground.Info
	mapped, memory     bool
	direct, copyActive bool
	retry              time.Time
	icon               win.NOTIFYICONDATA
	serial             uint64
	before             uint32
	until              time.Time
}

func accepted(exe string) bool {
	switch strings.ToLower(exe) {
	case "pathofexilesteam.exe", "pathofexile2.exe", "pathofexile2steam.exe":
		return true
	}
	return false
}
func (r *relay) reset() {
	r.cancelPress()
	if r.game != 0 {
		r.inspect("focus changed")
		if r.copyActive {
			unregister.Call(uintptr(r.window), hotkey)
			r.copyActive = false
		}
		r.retry = time.Time{}
		r.game = 0
		r.identity = foreground.Info{}
		log.Print("hotkeys released")
	}
}

// Observe the sequence number only. An update does not prove the game
// supplied a valid item. The separate clipboard listener records that.
func sequence() uint32 { v, _, _ := getSeq.Call(); return uint32(v) }

func (r *relay) inspect(interrupt string) {
	if r.until.IsZero() {
		return
	}
	n := sequence()
	switch {
	case n == 0 || r.before == 0:
		log.Printf("copy %d sequence unavailable", r.serial)
	case n != r.before && win.GetForegroundWindow() == r.game:
		log.Printf("copy %d clipboard changed", r.serial)
	case interrupt != "":
		log.Printf("copy %d observation ended (%s)", r.serial, interrupt)
	case time.Now().Before(r.until):
		return
	default:
		log.Printf("copy %d clipboard unchanged", r.serial)
		// Only a successfully verified, uninterrupted manual chord
		// may request one fallback. No retry and no further game input.
		if h := win.FindWindow(overlay, nil); h != 0 && r.focused() && n == r.before && time.Since(r.until) < 400*time.Millisecond {
			win.PostMessage(h, msgCopyTimeout, uintptr(r.window), uintptr(n))
		}
	}
	r.until = time.Time{}
}
func (r *relay) focused() bool {
	if r.game == 0 || win.GetForegroundWindow() != r.game {
		return false
	}
	actual, err := foreground.Snapshot()
	return err == nil && actual.ProcessID == r.identity.ProcessID && strings.EqualFold(actual.ExecutablePath, r.identity.ExecutablePath) && win.GetForegroundWindow() == r.game
}
func (r *relay) follow() {
	h := win.GetForegroundWindow()
	if win.FindWindow(overlay, nil) == 0 {
		r.reset()
		return
	}
	if h != r.game {
		r.reset()
	}
	if r.copyActive {
		return
	}
	if h == 0 || time.Now().Before(r.retry) {
		return
	}
	id, err := foreground.Snapshot()
	if err != nil || !accepted(id.ExecutableName) || win.GetForegroundWindow() != h {
		return
	}
	r.game = h
	r.identity = id
	// MOD_NOREPEAT emits exactly one notification per distinct key down.
	ok, _, _ := register.Call(uintptr(r.window), hotkey, 0x4000, win.VK_F8)
	if ok == 0 {
		r.retry = time.Now().Add(10 * time.Second)
		log.Print("F8 unavailable")
		return
	}
	r.copyActive = true
	log.Print("F8 active")
}
func down(code int) bool { n, _, _ := getKey.Call(uintptr(code)); return n&0x8000 != 0 }
func clean(ctrl, alt bool) bool {
	return down(17) == ctrl && down(18) == alt && !down(16) && !down(91) && !down(92) && !down('C')
}

// Read the overlay's current mode before tracking a gesture and again
// before committing a tap. A paused overlay must still receive holds.
func (r *relay) mode(view win.HWND) f8gate.Mode {
	if view == 0 || view != win.FindWindow(overlay, nil) || !r.focused() {
		return f8gate.Unavailable
	}
	var mode uintptr
	// SMTO_BLOCK | SMTO_ABORTIFHUNG. Do not queue delayed keystrokes.
	ok, _, _ := checkMode.Call(uintptr(view), msgCheckMode, uintptr(r.window), 0, 3, 250, uintptr(unsafe.Pointer(&mode)))
	if ok == 0 || view != win.FindWindow(overlay, nil) || win.GetForegroundWindow() != r.game {
		return f8gate.Unavailable
	}
	return f8gate.Mode(mode)
}

func (r *relay) copyOnce() (err error) {
	view := win.FindWindow(overlay, nil)
	if r.memory || !r.focused() || view == 0 {
		return errors.New("unavailable foreground or modifiers")
	}
	names := []string{"Key_LeftControl", "Key_LeftAlt", "Key_C"}
	if r.mapped {
		names = []string{"Key_Win", "Key_LeftControl", "Key_C"}
	}
	var d windowsinput.WindowsDriver
	var prepared []windowsinput.KeyRequest
	for _, name := range names {
		k, e := d.PrepareKey(name)
		if e != nil {
			return errors.New("cannot resolve key")
		}
		prepared = append(prepared, k)
	}
	ctx := context.Background()
	r.serial++
	r.before = sequence()
	// Discard the previous item's price before the next copy, even if
	// the game swallows the chord and leaves the clipboard unchanged.
	win.PostMessage(view, msgCopyStart, uintptr(r.window), uintptr(r.before))
	held := 0
	defer func() {
		for i := held - 1; i >= 0; i-- {
			if _, e := d.KeyUp(ctx, prepared[i]); e != nil {
				err = errors.Join(err, errors.New("key release failed"))
			}
			time.Sleep(6 * time.Millisecond)
		}
		if !clean(false, false) {
			err = errors.Join(err, errors.New("unexpected final modifier state"))
		}
	}()
	for i, k := range prepared {
		if !r.focused() || !clean(i >= 1, i >= 2) {
			return errors.New("focus or key state changed")
		}
		if _, e := d.KeyDown(ctx, k); e != nil {
			return errors.New("key down failed")
		}
		held++
		if i < 2 {
			time.Sleep(27 * time.Millisecond)
		} else {
			time.Sleep(24 * time.Millisecond)
			if !down('C') || !down(17) || !down(18) {
				return errors.New("Ctrl Alt C not observed")
			}
			time.Sleep(38 * time.Millisecond)
		}
	}
	return nil
}

func (r *relay) cancelPress() {
	r.press = f8Press{}
	r.gestureView = 0
	win.KillTimer(r.window, gestureTimer)
}

func (r *relay) dispatch(action gesture) {
	if action == idle {
		return
	}
	view := r.gestureView
	if !r.press.pending() {
		r.cancelPress()
	}
	if view == 0 || view != win.FindWindow(overlay, nil) || !r.focused() {
		r.cancelPress()
		return
	}
	switch action {
	case hold:
		r.until = time.Time{}
		if win.PostMessage(view, msgHold, uintptr(r.window), uintptr(r.identity.ProcessID)) != 0 {
			log.Print("F8 hold requested")
		}
	case doubleTap:
		if r.direct && r.mode(view).AllowsTap(r.memory) && win.PostMessage(view, msgDirectOCR, uintptr(r.window), uintptr(r.identity.ProcessID)) != 0 {
			log.Print("F8 double OCR requested")
		}
	case singleTap:
		if !r.mode(view).AllowsTap(r.memory) {
			return
		}
		if r.memory {
			r.until = time.Time{}
			if win.PostMessage(view, msgMemory, uintptr(r.window), uintptr(r.identity.ProcessID)) != 0 {
				log.Print("F8 single memory requested")
			}
			return
		}
		if err := r.copyOnce(); err != nil {
			log.Print(err)
			if view == win.FindWindow(overlay, nil) && r.focused() {
				win.PostMessage(view, msgCopyFailed, uintptr(r.window), uintptr(r.before))
			}
		} else {
			log.Printf("copy %d Ctrl+Alt+C key state verified", r.serial)
			r.until = time.Now().Add(700 * time.Millisecond)
			r.inspect("")
		}
	}
}
func (r *relay) samplePress() {
	if !r.press.pending() {
		return
	}
	if win.GetForegroundWindow() != r.game || r.gestureView != win.FindWindow(overlay, nil) {
		r.cancelPress()
		return
	}
	r.dispatch(r.press.sample(time.Now(), down(win.VK_F8)))
}
func (r *relay) startPress() {
	now := time.Now()
	r.inspect("next key")
	view := win.FindWindow(overlay, nil)
	if !r.mode(view).CanStartPress() || r.gestureView != 0 && view != r.gestureView {
		r.cancelPress()
		return
	}
	r.gestureView = view
	if win.SetTimer(r.window, gestureTimer, 15, 0) == 0 {
		r.cancelPress()
		log.Print("gesture timer unavailable")
		return
	}
	r.dispatch(r.press.press(now))
	r.samplePress()
}

func (r *relay) wnd(h win.HWND, m uint32, w, l uintptr) uintptr {
	switch m {
	case msgScanStart:
		if w != 0 && win.HWND(w) == win.FindWindow(overlay, nil) {
			r.cancelPress()
			r.until = time.Time{}
		}
	case win.WM_TIMER:
		if w == gestureTimer {
			r.samplePress()
			return 0
		}
		r.follow()
		r.inspect("")
	case win.WM_HOTKEY:
		if r.copyActive && w == hotkey && l>>16 == win.VK_F8 && l&0xf == 0 {
			r.startPress()
		}
	case trayID:
		if uint32(l) == win.WM_RBUTTONUP {
			win.DestroyWindow(h)
		}
	case win.WM_DESTROY:
		r.reset()
		win.Shell_NotifyIcon(win.NIM_DELETE, &r.icon)
		win.PostQuitMessage(0)
	default:
		return win.DefWindowProc(h, m, w, l)
	}
	return 0
}
func main() {
	runtime.LockOSThread()
	if len(os.Args) == 2 && os.Args[1] == "--quit" {
		if h := win.FindWindow(className, nil); h != 0 {
			win.PostMessage(h, win.WM_CLOSE, 0, 0)
		}
		return
	}
	lock, err := windows.CreateMutex(nil, false, ptr("Local\\PoE2Price.F8.v1"))
	if err != nil {
		return
	}
	defer windows.CloseHandle(lock)
	exe, err := os.Executable()
	if err != nil {
		return
	}
	dir := filepath.Dir(exe)
	f8Path := filepath.Join(dir, "F8.log")
	if fi, err := os.Stat(f8Path); err == nil && fi.Size() > 128<<10 {
		os.Remove(f8Path)
	}
	out, err := os.OpenFile(f8Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer out.Close()
	log.SetOutput(out)
	log.SetFlags(log.Ldate | log.Ltime | log.Lmicroseconds)
	var settings struct{ DirectOCR, MemoryTooltip bool }
	if cfg, err := os.ReadFile(filepath.Join(dir, "settings.json")); err != nil || json.Unmarshal(cfg, &settings) != nil {
		log.Print("invalid settings")
		return
	}
	r := relay{direct: settings.DirectOCR, memory: settings.MemoryTooltip}
	if !r.memory {
		binding, err := os.ReadFile(filepath.Join(dir, "copy-binding.txt"))
		mode := strings.TrimSpace(string(binding))
		if err != nil || mode != "WIN_CTRL_C" && mode != "CTRL_ALT_C" {
			log.Print("invalid binding")
			return
		}
		r.mapped = mode == "WIN_CTRL_C"
	}
	inst := win.GetModuleHandle(nil)
	wc := win.WNDCLASSEX{HInstance: inst, LpszClassName: className, LpfnWndProc: syscall.NewCallback(r.wnd)}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if win.RegisterClassEx(&wc) == 0 {
		log.Print("class unavailable")
		return
	}
	r.window = win.CreateWindowEx(win.WS_EX_TOOLWINDOW|win.WS_EX_NOACTIVATE, className, ptr("PoE 2 · F8"), win.WS_POPUP, 0, 0, 0, 0, 0, 0, inst, nil)
	if r.window == 0 || win.SetTimer(r.window, 1, 95, 0) == 0 {
		log.Print("window unavailable")
		return
	}
	icon, _, _ := user.NewProc("LoadIconW").Call(uintptr(inst), 1)
	if icon == 0 {
		icon, _, _ = user.NewProc("LoadIconW").Call(0, win.IDI_INFORMATION)
	}
	r.icon = win.NOTIFYICONDATA{HWnd: r.window, UID: 8, UFlags: win.NIF_ICON | win.NIF_TIP | win.NIF_MESSAGE, UCallbackMessage: trayID, HIcon: win.HICON(icon)}
	r.icon.CbSize = uint32(unsafe.Sizeof(r.icon))
	keys := "F8 單擊複製"
	if r.memory {
		keys = "F8 單擊讀取物品"
	}
	if r.direct {
		keys += " · 雙擊辨識"
	}
	keys += " · 長按收起或切換暫停"
	copy(r.icon.SzTip[:], utf16.Encode([]rune("PoE 2 · "+keys+" · 右鍵退出")))
	win.Shell_NotifyIcon(win.NIM_ADD, &r.icon)
	log.Print("listening")
	log.Printf("F8 double=%s hold=%s direct=%v memory=%v", doubleWindow, holdThreshold, r.direct, r.memory)
	r.follow()
	var msg win.MSG
	for win.GetMessage(&msg, 0, 0, 0) > 0 {
		win.TranslateMessage(&msg)
		win.DispatchMessage(&msg)
	}
}
