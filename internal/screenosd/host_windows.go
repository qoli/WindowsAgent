//go:build windows && amd64

package screenosd

import (
	"context"
	"errors"
	"image"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/wgcworker"
	"golang.org/x/sys/windows"
)

// Each channel owns one short-lived overlay. Its only interface is the
// checked request file. No system hotkeys, input, window tracking or ports.
type host struct {
	dir, worker     string
	hwnd            win.HWND
	layer           *Layer
	size            image.Point
	targets         *Targets
	wgc             *wgcworker.Capturer
	drawn           bool
	status          Status
	nextCheck, idle time.Time
}

type localActivity struct{}

func (localActivity) Pulse() error { return nil }

func (h *host) write() error {
	h.status.Updated = time.Now().UnixMilli()
	h.status.Excluded = h.status.Phase == "shown" && Excluded(h.hwnd)
	for i := 1; ; i++ {
		err := rulefs.WriteJSON(filepath.Join(h.dir, "status.json"), h.status)
		if i == 8 || !errors.Is(err, syscall.Errno(32)) {
			return err
		}
		time.Sleep(time.Duration(i) * 5 * time.Millisecond)
	}
}

func (h *host) hide(phase, reason string) {
	win.ShowWindow(h.hwnd, win.SW_HIDE)
	h.layer = nil
	h.targets = nil
	h.status.Phase = phase
	h.status.Reason = reason
	h.status.Marks = 0
	h.idle = time.Now().Add(5 * time.Second)
	if err := h.write(); err != nil {
		win.PostMessage(h.hwnd, win.WM_CLOSE, 0, 0)
	}
}

func (h *host) verify() ([]bool, string) {
	if h.targets == nil {
		// A later display change must not rewrite the reason for a previous
		// suppression after we have already released the reference patches.
		return nil, h.status.Reason
	}
	if h.targets.size != h.size {
		return nil, "viewport_changed"
	}
	if h.wgc == nil {
		ctx, cancel := context.WithTimeout(context.Background(), wgcworker.MaxInitializationDuration)
		defer cancel()
		worker, err := wgcworker.New(ctx, h.worker, 3*time.Second, false, localActivity{}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
		if err != nil {
			return nil, "wgc_start_failed"
		}
		h.wgc = worker
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	live, err := h.wgc.CaptureRegion(ctx, h.targets.Request())
	if err != nil {
		return nil, "wgc_read_failed"
	}
	marks := h.targets.Match(live)
	if len(marks) != len(h.layer.Layout.Tags) {
		return nil, "region_mismatch"
	}
	if slices.Contains(marks, false) {
		return marks, "target_unverified"
	}
	return marks, ""
}

func (h *host) redraw(force bool) {
	old := h.layer.Marks
	marks, reason := h.verify()
	if len(old) == len(marks) {
		for i := range marks {
			marks[i] = marks[i] && old[i]
		}
	}
	h.nextCheck = time.Now().Add(1200 * time.Millisecond)
	if !force && slices.Equal(marks, old) {
		return
	}
	h.layer.Marks = marks
	h.status.Marks = 0
	for _, on := range marks {
		if on {
			h.status.Marks++
		}
	}
	if h.status.Marks == 0 {
		h.targets = nil
		if h.layer.Layout.Summary == "" {
			h.hide("suppressed", reason)
			return
		}
	}
	h.layer.Note = ""
	if h.status.Requested > h.status.Marks {
		h.layer.Note = "標記已隱藏"
	}
	if failure := DrawSurface(h.hwnd, h.size, &h.drawn); failure != "" {
		h.hide("failed", failure)
		return
	}
	h.status.Phase = "shown"
	h.status.Reason = reason
	if err := h.write(); err != nil {
		h.hide("failed", "status_write_failed")
	}
}

func (h *host) receive() {
	name := filepath.Join(h.dir, "request.json")
	var r Request
	err := rulefs.ReadJSON(name, 4096, &r)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
		return
	}
	if err := os.Remove(name); err != nil {
		return
	}
	if ValidID(r.ID) {
		defer os.Remove(filepath.Join(h.dir, r.ID+".xml"))
		defer os.Remove(filepath.Join(h.dir, r.ID+".jpg"))
	}
	h.status = Status{Capability: Capability, Version: Version, ID: r.ID, PID: os.Getpid()}
	if err != nil || !r.valid(time.Now()) {
		h.hide("failed", "invalid_request")
		return
	}
	if r.Action == "clear" {
		h.hide("hidden", "cleared")
		return
	}
	layout, im, err := r.scene(h.dir)
	if err != nil {
		h.hide("failed", err.Error())
		return
	}
	h.layer = &Layer{Layout: layout}
	h.targets = PlanTargets(layout.Tags, im)
	h.status.Requested = len(layout.Tags)
	if h.status.Requested > 0 && h.targets == nil {
		h.status.Reason = "unsupported_viewport"
	}
	h.size = ScreenSize()
	if h.size.X < 640 || h.size.Y < 480 {
		h.hide("failed", "screen_unavailable")
		return
	}
	h.status.Until = time.Now().Add(time.Duration(r.Duration) * time.Second).UnixMilli()
	h.redraw(true)
}

func (h *host) window(hwnd win.HWND, msg uint32, w, v uintptr) uintptr {
	switch msg {
	case win.WM_ERASEBKGND:
		return 1
	case win.WM_MOUSEACTIVATE:
		return 3
	case win.WM_NCHITTEST:
		return ^uintptr(0)
	case win.WM_PAINT:
		_, h.drawn = Paint(hwnd, h.size, h.layer, "AI", "")
	case win.WM_DISPLAYCHANGE:
		if h.layer != nil {
			// Preserve the message for its remaining lifetime. Drop marks
			// whose target can no longer be localized in the new viewport.
			win.ShowWindow(hwnd, win.SW_HIDE)
			h.size = ScreenSize()
			if h.size.X < 640 || h.size.Y < 480 {
				h.hide("failed", "screen_unavailable")
				return 0
			}
			h.redraw(true)
		}
	case win.WM_TIMER:
		h.receive()
		now := time.Now()
		switch {
		case h.layer == nil:
			if now.After(h.idle) {
				win.DestroyWindow(hwnd)
			}
		case now.UnixMilli() >= h.status.Until:
			h.hide("hidden", "expired")
		case !Excluded(hwnd) || win.GetForegroundWindow() == hwnd:
			h.hide("failed", "display_protection")
		case h.targets != nil && !now.Before(h.nextCheck):
			h.redraw(false)
		}
	case win.WM_DESTROY:
		win.PostQuitMessage(0)
	default:
		return win.DefWindowProc(hwnd, msg, w, v)
	}
	return 0
}

func Run(channel string) error {
	if !ValidID(channel) {
		return errors.New("invalid channel")
	}
	root := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(root) {
		return errors.New("local application data unavailable")
	}
	dir, err := rulefs.EnsureDir(root, "WindowsScreenOSD", channel)
	if err != nil {
		return err
	}
	lock, err := rulefs.Lock(dir, "instance.lock", true, false)
	if errors.Is(err, rulefs.ErrBusy) {
		return nil
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	ok, _, _ := user.NewProc("SetThreadDpiAwarenessContext").Call(^uintptr(3))
	if ok == 0 {
		return errors.New("DPI context")
	}
	h := &host{dir: dir, worker: filepath.Join(root, "gameGuide", "windows-capture-agent", "bin", "windows-wgc-worker.exe"), idle: time.Now().Add(5 * time.Second)}
	defer func() {
		if h.wgc != nil {
			h.wgc.Close()
		}
	}()
	name := windows.StringToUTF16Ptr("WindowsAgent.ScreenOSD.v1." + channel)
	inst := win.GetModuleHandle(nil)
	wc := win.WNDCLASSEX{HInstance: inst, LpszClassName: name, LpfnWndProc: syscall.NewCallback(h.window)}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	if win.RegisterClassEx(&wc) == 0 {
		return errors.New("register display")
	}
	h.hwnd = win.CreateWindowEx(Styles, name, windows.StringToUTF16Ptr("Screen OSD"), win.WS_POPUP, 0, 0, 0, 0, 0, 0, inst, nil)
	if h.hwnd == 0 || win.SetTimer(h.hwnd, 1, 100, 0) == 0 {
		return errors.New("create display")
	}
	h.receive()
	return PumpMessages()
}
