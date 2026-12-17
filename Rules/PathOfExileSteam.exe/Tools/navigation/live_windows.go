//go:build windows && amd64

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"github.com/qoli/WindowsAgent/internal/frametap"
	"golang.org/x/sys/windows"
)

const (
	tapName = `Local\WindowsAgent.Evidence.PoE2.v1`
	styles  = win.WS_EX_TOPMOST | win.WS_EX_NOACTIVATE | win.WS_EX_LAYERED | win.WS_EX_TOOLWINDOW | win.WS_EX_TRANSPARENT
)

var (
	u           = windows.NewLazySystemDLL("user32.dll")
	layered     = u.NewProc("UpdateLayeredWindow")
	setAffinity = u.NewProc("SetWindowDisplayAffinity")
	getAffinity = u.NewProc("GetWindowDisplayAffinity")
	quit        bool
)

func handler(h win.HWND, m uint32, w, l uintptr) uintptr {
	switch m {
	case 0x0084:
		return ^uintptr(0) // HTTRANSPARENT
	case 0x21:
		return 3 // MA_NOACTIVATE
	case win.WM_CLOSE, win.WM_DESTROY:
		quit = true
		return 0
	}
	return win.DefWindowProc(h, m, w, l)
}

type canvas struct {
	hw     win.HWND
	dc     win.HDC
	bitmap win.HBITMAP
	old    win.HGDIOBJ
	pixels []byte
	size   int
	anchor win.POINT
}

func (c *canvas) close() {
	if c.old != 0 {
		win.SelectObject(c.dc, c.old)
	}
	if c.bitmap != 0 {
		win.DeleteObject(win.HGDIOBJ(c.bitmap))
	}
	if c.dc != 0 {
		win.DeleteDC(c.dc)
	}
	if c.hw != 0 {
		win.ShowWindow(c.hw, win.SW_HIDE)
		win.DestroyWindow(c.hw)
	}
}
func (c *canvas) open(w, h int32) error {
	ins := win.GetModuleHandle(nil)
	class, _ := windows.UTF16PtrFromString("PoE2NavTrial")
	wc := win.WNDCLASSEX{CbSize: uint32(unsafe.Sizeof(win.WNDCLASSEX{})), LpfnWndProc: windows.NewCallback(handler), HInstance: ins, LpszClassName: class}
	if win.RegisterClassEx(&wc) == 0 {
		return fmt.Errorf("register class")
	}
	c.size = 2 * round(float64(w)*patch/3840)
	c.anchor = win.POINT{X: int32(round(1730*float64(w)/1920)) - int32(c.size/2), Y: int32(round(141*float64(h)/1080)) - int32(c.size/2)}
	c.hw = win.CreateWindowEx(styles, class, class, win.WS_POPUP, c.anchor.X, c.anchor.Y, int32(c.size), int32(c.size), 0, 0, ins, nil)
	if c.hw == 0 {
		return fmt.Errorf("create window")
	}
	if ok, _, e := setAffinity.Call(uintptr(c.hw), 17); ok == 0 {
		return fmt.Errorf("affinity: %w", e)
	}
	if !c.valid() {
		return fmt.Errorf("window safety flags")
	}
	c.dc = win.CreateCompatibleDC(0)
	if c.dc == 0 {
		return fmt.Errorf("DC")
	}
	hdr := win.BITMAPINFOHEADER{BiSize: uint32(unsafe.Sizeof(win.BITMAPINFOHEADER{})), BiWidth: int32(c.size), BiHeight: -int32(c.size), BiPlanes: 1, BiBitCount: 32}
	var data unsafe.Pointer
	c.bitmap = win.CreateDIBSection(c.dc, &hdr, 0, &data, 0, 0)
	if c.bitmap == 0 || data == nil {
		return fmt.Errorf("DIB")
	}
	c.old = win.SelectObject(c.dc, win.HGDIOBJ(c.bitmap))
	if c.old == 0 {
		return fmt.Errorf("DIB selection")
	}
	c.pixels = unsafe.Slice((*byte)(data), c.size*c.size*4)
	return nil
}
func (c *canvas) valid() bool {
	var mode uint32
	ok, _, _ := getAffinity.Call(uintptr(c.hw), uintptr(unsafe.Pointer(&mode)))
	return ok != 0 && mode == 17 && uint32(win.GetWindowLong(c.hw, win.GWL_EXSTYLE))&styles == styles
}
func (c *canvas) draw(d Decision) error {
	m := glyph(d, c.size)
	for i := 0; i < len(m.Pix); i += 4 {
		copy(c.pixels[i:i+4], m.Pix[i:i+4])
		c.pixels[i], c.pixels[i+2] = c.pixels[i+2], c.pixels[i]
	}
	zero := win.POINT{}
	sz := win.SIZE{CX: int32(c.size), CY: int32(c.size)}
	bf := win.BLENDFUNCTION{SourceConstantAlpha: 255, AlphaFormat: 1}
	ok, _, e := layered.Call(uintptr(c.hw), 0, uintptr(unsafe.Pointer(&c.anchor)), uintptr(unsafe.Pointer(&sz)), uintptr(c.dc), uintptr(unsafe.Pointer(&zero)), 0, uintptr(unsafe.Pointer(&bf)), 2)
	if ok == 0 {
		return fmt.Errorf("update layered: %w", e)
	}
	win.ShowWindow(c.hw, win.SW_SHOWNOACTIVATE)
	if !win.IsWindowVisible(c.hw) || !c.valid() {
		return fmt.Errorf("window state")
	}
	return nil
}
func foreground(pid uint32, w, h int32) bool {
	hwnd := win.GetForegroundWindow()
	var cur uint32
	var r win.RECT
	var point win.POINT
	return hwnd != 0 && win.GetWindowThreadProcessId(hwnd, &cur) != 0 && cur == pid && win.GetClientRect(hwnd, &r) && r.Right == w && r.Bottom == h && win.ClientToScreen(hwnd, &point) && point.X == 0 && point.Y == 0
}
func run(pid uint32, ttl time.Duration, enc *json.Encoder) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	deadline := time.Now().Add(ttl)
	if ok, _, _ := u.NewProc("SetProcessDpiAwarenessContext").Call(^uintptr(3)); ok == 0 {
		return fmt.Errorf("DPI")
	}
	w, h := win.GetSystemMetrics(0), win.GetSystemMetrics(1)
	if w != 2560 || h != 1440 || !foreground(pid, w, h) {
		return fmt.Errorf("foreground or unsupported viewport %dx%d", w, h)
	}
	reader, err := frametap.OpenReader(tapName)
	if err != nil {
		return err
	}
	defer reader.Close()
	slots, err := frametap.OpenSlotReader(tapName)
	if err != nil {
		return err
	}
	defer slots.Close()
	c := canvas{}
	defer c.close()
	if err = c.open(w, h); err != nil {
		return err
	}
	if err = enc.Encode(map[string]any{"stage": "ready", "time": time.Now().UTC(), "ends": deadline.UTC(), "anchor": c.anchor, "size": c.size, "safe": c.valid()}); err != nil {
		return err
	}
	ctx := context.Background()
	var last, showUntil time.Time
	var nav Navigator
	validAt := time.Now()
	frames, shown := 0, 0
	ticker := time.NewTicker(65 * time.Millisecond)
	defer ticker.Stop()
	for !quit && time.Now().Before(deadline) {
		<-ticker.C
		var msg win.MSG
		for win.PeekMessage(&msg, 0, 0, 0, win.PM_REMOVE) {
			if msg.Message == win.WM_QUIT {
				quit = true
				break
			}
			win.TranslateMessage(&msg)
			win.DispatchMessage(&msg)
		}
		if quit {
			break
		}
		fg := foreground(pid, w, h)
		if !fg || time.Now().After(showUntil) {
			if win.IsWindowVisible(c.hw) {
				win.ShowWindow(c.hw, win.SW_HIDE)
			}
		}
		if time.Since(validAt) > 7*time.Second {
			return fmt.Errorf("no recent frame")
		}
		_, err = slots.LatestSlot(ctx, last)
		if errors.Is(err, frametap.ErrNoNewFrame) || errors.Is(err, frametap.ErrNoFrame) {
			continue
		}
		if err != nil {
			return err
		}
		f, err := reader.Latest(ctx, last)
		if err != nil {
			return err
		}
		if err = f.Validate(); err != nil {
			return err
		}
		if !last.IsZero() && f.ScheduledAt.Sub(last) != time.Second {
			nav.reset()
		}
		last = f.ScheduledAt
		age := time.Since(f.ObservedAt)
		if age < 0 || age > 1300*time.Millisecond || !fg || !strings.EqualFold(f.ForegroundExecutable, "PathOfExileSteam.exe") || f.ForegroundError != "" {
			win.ShowWindow(c.hw, win.SW_HIDE)
			nav.reset()
			continue
		}
		validAt = time.Now()
		p, err := minimapCrop(f.Pixels)
		if err != nil {
			return err
		}
		img := inspect(p)
		d := nav.step(int(last.Unix()), img)
		frames++
		showUntil = f.ObservedAt.Add(1280 * time.Millisecond)
		if d.Paintable() && foreground(pid, w, h) && time.Now().Before(showUntil) {
			if err = c.draw(d); err != nil {
				return err
			}
			if !foreground(pid, w, h) {
				win.ShowWindow(c.hw, win.SW_HIDE)
				return fmt.Errorf("focus changed")
			}
			shown++
		} else {
			win.ShowWindow(c.hw, win.SW_HIDE)
		}
		d.Path = nil
		if err = enc.Encode(map[string]any{"at": last, "seq": f.Sequence, "ageMs": time.Since(f.ObservedAt).Milliseconds(), "decision": d, "visible": win.IsWindowVisible(c.hw)}); err != nil {
			return err
		}
	}
	return enc.Encode(map[string]any{"stage": "closed", "time": time.Now().UTC(), "frames": frames, "shown": shown})
}
func main() {
	if len(os.Args) != 3 {
		return
	}
	id, err := strconv.ParseUint(os.Args[1], 10, 32)
	if err != nil || id == 0 {
		return
	}
	sec, err := strconv.Atoi(os.Args[2])
	if err != nil || sec < 10 || sec > 600 {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	file, err := os.OpenFile(filepath.Join(filepath.Dir(exe), filepath.Base(exe)+".jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer file.Close()
	enc := json.NewEncoder(file)
	if err = run(uint32(id), time.Duration(sec)*time.Second, enc); err != nil {
		enc.Encode(map[string]any{"stage": "error", "error": err.Error()})
	}
}
