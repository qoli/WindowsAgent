//go:build windows && amd64

package intent

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/lxn/win"
	"github.com/qoli/WindowsAgent/internal/codexremote"
	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/rules"
	"github.com/qoli/WindowsAgent/internal/screenosd"
	"github.com/qoli/WindowsAgent/internal/wgcworker"
	"golang.org/x/sys/windows"
)

const (
	trayEvent = win.WM_APP + 1
	hotkeyID  = 9
)

var (
	user       = windows.NewLazySystemDLL("user32.dll")
	register   = user.NewProc("RegisterHotKey")
	unregister = user.NewProc("UnregisterHotKey")
	msgTime    = user.NewProc("GetMessageTime")
)

func WindowClass() *uint16 { return windows.StringToUTF16Ptr("WindowsAgent.Intent.F9.v1") }

// The Capture Agent owns its named manual-reset event. Do not reset that
// signal from a second process. Report this companion's accepted requests
// separately in its status, without ever logging the observed pixels.
type activity struct{ last atomic.Int64 }

func (a *activity) Pulse() error {
	a.last.Store(time.Now().UnixMilli())
	return nil
}

func newNative(dir, ruleRoot string) (*native, error) {
	rs, err := rules.OpenInstalled(ruleRoot)
	if err != nil {
		return nil, err
	}
	n := &native{dir: dir, store: rs}
	ctx, cancel := context.WithTimeout(context.Background(), wgcworker.MaxInitializationDuration)
	defer cancel()
	// The existing, version-negotiated worker owns WGC, GPU readback and
	// WinRT lifetime on one locked thread. An access violation in WGC must
	// never take down the hotkey listener, its journal or a displayed answer.
	path := filepath.Join(filepath.Dir(ruleRoot), "bin", "windows-wgc-worker.exe")
	n.Capturer, err = wgcworker.New(ctx, path, 3*time.Second, false, &n.activity, slog.New(slog.NewTextHandler(log.Writer(), nil)))
	if err != nil {
		return nil, err
	}
	return n, nil
}

type native struct {
	activity activity
	*wgcworker.Capturer
	dir   string
	store *rules.Store
	epoch atomic.Uint64
}

func (n *native) Selection() (*rules.Store, error) { return n.store.View() }

func primary(h win.HWND) bool {
	var m win.MONITORINFO
	m.CbSize = uint32(unsafe.Sizeof(m))
	return h != 0 && win.GetMonitorInfo(win.MonitorFromWindow(h, 0), &m) && m.DwFlags&win.MONITORINFOF_PRIMARY != 0
}

func (n *native) Current(p Press) bool {
	cfg, err := ReadProfiles(n.dir)
	if err != nil || !cfg.contains(p.Profile) || n.epoch.Load() != p.Epoch {
		return false
	}
	h := win.GetForegroundWindow()
	if uintptr(h) != p.Window || !primary(h) {
		return false
	}
	f, err := foreground.Snapshot()
	return err == nil && p.Profile.Accepts(f) && p.Identity.Matches(f) && win.GetForegroundWindow() == h
}

type status struct {
	Remote       remoteStatus `json:"remote"`
	Queue        QueueStatus  `json:"queue"`
	CaptureMs    int64        `json:"captureMs,omitempty"`
	OSD          presentation `json:"osd"`
	Version      int          `json:"version"`
	PID          int          `json:"pid"`
	Updated      int64        `json:"updatedMs"`
	Registration string       `json:"registration"`
	Last         Notice       `json:"last"`
}

// Off-game, only re-read the full foreground snapshot when the window,
// owner or profiles change, or after a short interval. A miss never
// authorizes a press. Positive matches still go through native.Current.
type inactiveWindow struct {
	window win.HWND
	pid    uint32
	until  time.Time
}

func (i inactiveWindow) matches(h win.HWND, now time.Time) bool {
	if h == 0 || i.window != h || !now.Before(i.until) {
		return false
	}
	var pid uint32
	return win.GetWindowThreadProcessId(h, &pid) != 0 && pid != 0 && pid == i.pid
}

type listener struct {
	remote                           *forwarder
	offered                          string
	queue                            *queue
	held                             *keyDecision
	waitForUp, menuOpen, queueFailed bool
	nextQueue, flashUntil            time.Time
	banner, flash                    string
	drawn                            bool
	restored                         *Batch
	serial                           uint64
	overlay                          *overlay

	native                     *native
	window, focus              win.HWND
	inactive                   inactiveWindow
	owner                      foreground.Identity
	profiles                   Profiles
	profile                    Profile
	icon                       win.NOTIFYICONDATA
	nextRead, retry, nextWrite time.Time
	keys                       chan Press
	notices                    chan Notice
	done                       chan error
	status                     status
	dirty                      bool
}

func (l *listener) state(name string) {
	if name != l.status.Registration {
		l.status.Registration = name
		l.dirty = true
		log.Println("registration", name)
	}
}

func (l *listener) release() {
	if l.focus != 0 {
		l.native.epoch.Add(1)
		if ok, _, err := unregister.Call(uintptr(l.window), hotkeyID); ok == 0 {
			log.Printf("unregister_failed: %v", err)
			win.PostMessage(l.window, win.WM_CLOSE, 0, 0)
		}
		l.focus = 0
	}
}

func (l *listener) follow(now time.Time) {
	h := win.GetForegroundWindow()
	if !now.Before(l.nextRead) {
		profiles, policy, err := Policy(l.native.dir)
		l.nextRead = now.Add(500 * time.Millisecond)
		if err != nil || policy != l.remote.binding.Policy {
			profiles = nil
		}
		if !slices.Equal(l.profiles, profiles) {
			if l.focus != 0 && !profiles.contains(l.profile) {
				l.release()
			}
			if l.overlay != nil && !profiles.contains(l.status.Last.press.Profile) {
				l.dismiss("profile_changed")
			}
			l.profiles = profiles
			l.retry = time.Time{}
			l.inactive = inactiveWindow{}
		}
	}
	if h != l.focus {
		l.release()
	}
	if len(l.profiles) == 0 {
		l.state("invalid_profile")
		return
	}
	if !slices.ContainsFunc(l.profiles, func(p Profile) bool { return p.Enabled }) {
		l.state("disabled")
		return
	}
	if !primary(h) {
		l.release()
		l.state("inactive")
		return
	}
	if l.focus != 0 || l.held != nil || l.waitForUp || l.inactive.matches(h, now) {
		return
	}
	l.inactive = inactiveWindow{}
	f, err := foreground.Snapshot()
	if err != nil || win.GetForegroundWindow() != h {
		l.state("inactive")
		return
	}
	selected, ok := l.profiles.match(f)
	if !ok {
		l.inactive = inactiveWindow{window: h, pid: f.ProcessID, until: now.Add(2 * time.Second)}
		l.state("inactive")
		return
	}
	if now.Before(l.retry) {
		l.state("unavailable")
		return
	}
	// MOD_NOREPEAT. No other key or modifier is reserved.
	if ok, _, err := register.Call(uintptr(l.window), hotkeyID, 0x4000, win.VK_F9); ok == 0 {
		l.retry = now.Add(5 * time.Second)
		log.Printf("F9 unavailable: %v", err)
		l.state("unavailable")
		return
	}
	// Registration follows focus. The sealed task keeps its original Profile.
	l.profile = selected
	l.owner = foreground.IdentityOf(f)
	l.focus = h
	l.native.epoch.Add(1)
	l.state("armed")
}

func (l *listener) press() {
	if l.held != nil {
		l.decide(time.Now(), false)
	}
	if l.focus == 0 || l.waitForUp {
		return
	}
	// GetMessageTime and GetTickCount are 32-bit millisecond ticks; unsigned
	// subtraction accounts for wrap. Keep key time separate from WGC observation.
	tick, _, _ := msgTime.Call()
	elapsed := uint32(windows.DurationSinceBoot().Milliseconds()) - uint32(tick)
	p := Press{Serial: l.serial + 1, At: time.Now().Add(-time.Duration(elapsed) * time.Millisecond), Profile: l.profile, Identity: l.owner, Window: uintptr(l.focus), Epoch: l.native.epoch.Load()}
	if !l.native.Current(p) {
		l.release()
		l.state("inactive")
		return
	}
	l.held = &keyDecision{start: p.At, release: make(chan bool, 1)}
	p.release = l.held.release
	var xy win.POINT
	if win.GetCursorPos(&xy) {
		p.Cursor = &Point{X: xy.X, Y: xy.Y}
	}
	select {
	case l.keys <- p:
		log.Printf("F9 pid=%d event_age_ms=%d", l.owner.ProcessID, elapsed)
		win.SetTimer(l.window, holdTimer, 16, 0)
		l.decide(time.Now(), f9Down())
	default:
		l.held = nil
		log.Print("capture_queue_full")
		l.release()
		l.state("overload")
		win.PostMessage(l.window, win.WM_CLOSE, 0, 0)
	}
}

func (l *listener) writeStatus(now time.Time) {
	if !l.dirty && now.Before(l.nextWrite) {
		return
	}
	l.status.Updated = now.UnixMilli()
	l.status.CaptureMs = l.native.activity.last.Load()
	if err := publishJSON(filepath.Join(l.native.dir, "status.json"), l.status); err != nil {
		log.Printf("status_failed: %v", err)
		l.nextWrite = now.Add(time.Second)
		l.dirty = false
		return
	}
	if l.dirty {
		remote := l.status.Remote.State
		if l.status.Remote.Paused {
			remote = "已暫停"
		}
		tip := fmt.Sprintf("F9 · %s · Remote %s · %s · 右鍵管理", l.status.Registration, remote, l.status.Queue.label())
		clear(l.icon.SzTip[:])
		copy(l.icon.SzTip[:len(l.icon.SzTip)-1], utf16.Encode([]rune(tip)))
		win.Shell_NotifyIcon(win.NIM_MODIFY, &l.icon)
	}
	l.nextWrite = now.Add(10 * time.Second)
	l.dirty = false
}

func (l *listener) wnd(h win.HWND, m uint32, w, v uintptr) uintptr {
	switch m {
	case win.WM_ERASEBKGND:
		return 1
	case win.WM_MOUSEACTIVATE:
		return 3 // MA_NOACTIVATE
	case win.WM_NCHITTEST:
		return ^uintptr(0) // HTTRANSPARENT
	case win.WM_PAINT:
		l.paint(h)
	case win.WM_DISPLAYCHANGE:
		// A display change affects geometry, never the destination.
		if o := l.overlay; o != nil {
			o.screen = screenSize()
			o.marks, o.check, o.targets = nil, nil, nil
			o.note = "畫面已變更"
			if o.until.IsZero() {
				o.begin(time.Now())
			}
			win.ShowWindow(l.window, win.SW_HIDE)
			l.render("display_changed")
		}
	case win.WM_TIMER:
		now := time.Now()
		if l.held != nil {
			l.decide(now, f9Down())
		}
		if w == holdTimer {
			return 0
		}
		if l.waitForUp && !f9Down() {
			l.waitForUp = false
		}
		l.follow(now)
		for {
			select {
			case n := <-l.notices:
				restoring := n.State == "idle" && l.restored != nil
				if restoring {
					b := l.restored
					// A restart can occur while the target answers. Restoration
					// uses the sealed binding even if another app is in front.
					if p, ok := l.profiles.bound(b.Route, b.Rule.ID); ok {
						n = Notice{State: "ready", Batch: b.ID, Revision: n.Revision, Count: len(b.Frames), frame: b.Frames[len(b.Frames)-1], rule: b.Rule, press: Press{Serial: l.serial, Profile: p}}
					}
					l.restored = nil
				}
				l.status.Last = n
				l.pollQueue(now, true)
				if !restoring && l.status.Last.Batch == n.Batch && l.status.Last.State == n.State {
					l.saved(n)
				}
				l.dirty = true
			default:
				l.pollQueue(now, false)
				l.updateOverlay(now)
				l.writeStatus(now)
				return 0
			}
		}
	case win.WM_HOTKEY:
		if w == hotkeyID && v>>16 == win.VK_F9 && v&15 == 0 {
			l.press()
		}
	case trayEvent:
		if uint32(v) == win.WM_RBUTTONUP || uint32(v) == win.WM_LBUTTONUP {
			l.showTrayMenu()
		}
	case win.WM_DESTROY:
		if l.held != nil {
			l.held.release <- false
			l.held = nil
		}
		l.banner = ""
		l.dismiss("stopped")
		l.release()
		win.Shell_NotifyIcon(win.NIM_DELETE, &l.icon)
		win.PostQuitMessage(0)
	default:
		return win.DefWindowProc(h, m, w, v)
	}
	return 0
}

// Listen runs on the caller's locked Windows message thread.
func Listen(dir, ruleRoot string, controller *codexremote.Controller) error {
	_, policy, err := Policy(dir)
	if err != nil {
		return err
	}
	binding := controller.Binding()
	if controller.State() != "enrolled" || binding.Policy != policy {
		return codexremote.Code("remote_binding_required")
	}
	if ok, _, e := user.NewProc("SetThreadDpiAwarenessContext").Call(^uintptr(3)); ok == 0 {
		return fmt.Errorf("DPI context: %w", e)
	}
	n, err := newNative(dir, ruleRoot)
	if err != nil {
		return err
	}
	defer func() {
		if e := n.Close(); e != nil {
			log.Printf("wgc_close: %v", e)
		}
	}()
	journal, err := Open(dir)
	if err != nil {
		return err
	}
	q, err := newQueue(dir)
	if err != nil {
		return fmt.Errorf("initialize F9 queue: %w", err)
	}
	remote, err := newForwarder(journal, binding, func(ctx context.Context) (conversation, error) {
		c, err := controller.Connect(ctx)
		if err != nil {
			return nil, err
		}
		return c, nil
	})
	if err != nil {
		return err
	}
	l := &listener{remote: remote, native: n, queue: q, keys: make(chan Press, Limit), notices: make(chan Notice, 8), done: make(chan error, 1), status: status{Version: Version, PID: os.Getpid(), OSD: presentation{Phase: "idle"}}}
	if b := journal.last(); b != nil && b.State == "ready" {
		copy := *b
		l.restored = &copy
	}
	inst := win.GetModuleHandle(nil)
	wc := win.WNDCLASSEX{HInstance: inst, LpszClassName: WindowClass(), LpfnWndProc: syscall.NewCallback(l.wnd)}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if win.RegisterClassEx(&wc) == 0 {
		return errors.New("register window class failed")
	}
	l.window = win.CreateWindowEx(overlayStyles, wc.LpszClassName, windows.StringToUTF16Ptr("Windows Intent"), win.WS_POPUP, 0, 0, 0, 0, 0, 0, inst, nil)
	if l.window == 0 || win.SetTimer(l.window, 1, 65, 0) == 0 {
		return errors.New("create intent window failed")
	}
	icon, _, _ := user.NewProc("LoadIconW").Call(0, win.IDI_INFORMATION)
	l.icon = win.NOTIFYICONDATA{HWnd: l.window, UID: hotkeyID, UFlags: win.NIF_ICON | win.NIF_TIP | win.NIF_MESSAGE, UCallbackMessage: trayEvent, HIcon: win.HICON(icon)}
	l.icon.CbSize = uint32(unsafe.Sizeof(l.icon))
	if !win.Shell_NotifyIcon(win.NIM_ADD, &l.icon) {
		return errors.New("tray unavailable")
	}
	go func() {
		e := Run(journal, l.keys, func(p Press) (Observation, error) { return Observe(p, l.native) }, func(n Notice) { l.notices <- n })
		l.done <- e
		if e != nil {
			win.PostMessage(l.window, win.WM_CLOSE, 0, 0)
		}
	}()
	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); remote.run(ctx) }()
	log.Print("windows-intent listening remote=v3 mode=steer")
	pumpErr := screenosd.PumpMessages()
	stop()
	close(l.keys)
	for {
		select {
		case n := <-l.notices:
			l.status.Last = n
		case e := <-l.done:
			<-stopped
			l.status.Remote.State = "stopped"
			l.state("stopped")
			l.writeStatus(time.Now())
			return errors.Join(pumpErr, e)
		}
	}
}
