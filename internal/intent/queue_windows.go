//go:build windows && amd64

package intent

import (
	"fmt"
	"log"
	"strings"
	"time"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"
)

var (
	keyState   = user.NewProc("GetAsyncKeyState")
	appendMenu = user.NewProc("AppendMenuW")
)

const holdTimer = 2

type keyDecision struct {
	start   time.Time
	release chan bool
}

func f9Down() bool {
	state, _, _ := keyState.Call(win.VK_F9)
	return state&0x8000 != 0
}

func (l *listener) decide(now time.Time, down bool) {
	if l.held == nil {
		return
	}
	long := now.Sub(l.held.start) >= HoldToCancel
	if down && !long {
		return
	}
	win.KillTimer(l.window, holdTimer)
	pending := l.held
	l.held = nil
	if long {
		l.waitForUp = down
		l.cancelWaiting("", now)
	} else {
		l.dismiss("new_press")
		l.serial++
	}
	pending.release <- !long
}

func (l *listener) cancelWaiting(id string, now time.Time) {
	if l.queue == nil {
		return
	}
	n, frames, err := l.queue.cancel(l.profiles, id)
	switch {
	case err != nil:
		log.Printf("queue_cancel_failed: %v", err)
		l.flash = "取消未完成，請檢查佇列"
	case n == 0:
		l.flash = "目前沒有等待中的批次"
	default:
		l.flash = fmt.Sprintf("已取消 %d 批 · %d 張", n, frames)
	}
	l.flashUntil = now.Add(4 * time.Second)
	l.pollQueue(now, true)
	log.Printf("queue_cancel batches=%d frames=%d", n, frames)
}

// A queue update is independent of the current answer. In particular,
// cancelling everything waiting does not terminate a turn already sent.
func (l *listener) pollQueue(now time.Time, force bool) {
	if l.queue == nil {
		return
	}
	q := l.queue
	changed := q.snapshot.Index != l.status.Last.Revision
	if !force && !changed && now.Before(l.nextQueue) {
		return
	}
	l.nextQueue = now.Add(270 * time.Millisecond)
	if err := q.refresh(changed || force); err != nil {
		if !l.queueFailed {
			log.Printf("queue_read_failed: %v", err)
		}
		l.queueFailed = true
		l.setBanner("佇列狀態無法確認")
		return
	}
	l.queueFailed = false
	if l.offered != q.snapshot.Revision {
		l.offered = q.snapshot.Revision
		l.remote.offer(q)
	}
	status := *l.remote.status.Load()
	status.Paused = l.remote.paused.Load()
	if status != l.status.Remote {
		l.status.Remote = status
		log.Printf("remote state=%s batch=%s stage=%s error=%s paused=%t", status.State, status.Batch, status.Stage, status.Error, status.Paused)
		l.dirty = true
	}
	next, _ := q.summary(l.profiles)
	if next != l.status.Queue {
		l.status.Queue = next
		l.dirty = true
	}
	if q.snapshot.States[l.status.Last.Batch] == cancelled {
		if o := l.overlay; o != nil && q.snapshot.States[o.answer.Batch] == cancelled {
			l.dismiss("cancelled")
		}
		if prev, ok := q.latest(l.profiles, l.serial); ok {
			l.status.Last = prev
		} else {
			l.status.Last.State = "cancelled"
		}
	}
	banner := ""
	if now.Before(l.flashUntil) {
		banner = l.flash + "    " + next.label()
	} else if next.Waiting > 0 {
		hint := "長按 F9 取消等待"
		if l.focus == 0 {
			hint = "系統匣可取消"
		}
		banner = next.label() + "    " + hint
	} else if next.Dispatching > 0 || (next.Answering > 0 && l.overlay == nil) {
		banner = next.label()
	}
	if banner != "" && !now.Before(l.flashUntil) {
		switch {
		case status.Paused:
			banner = "已暫停傳送    " + banner
		case status.State == "uncertain":
			banner = "投遞待核對，未重送    " + banner
		case status.Error != "":
			banner = "Remote · " + status.Error + "    " + banner
		}
	}
	l.setBanner(banner)
}

func (l *listener) setBanner(text string) {
	if text == l.banner {
		return
	}
	l.banner = text
	if l.overlay != nil && !l.overlay.until.IsZero() {
		l.render(l.status.OSD.Reason)
		return
	}
	if l.overlay == nil {
		l.refreshBanner()
	}
}

func (l *listener) refreshBanner() {
	if l.banner == "" {
		win.ShowWindow(l.window, win.SW_HIDE)
		return
	}
	if reason := l.drawSurface(screenSize()); reason != "" {
		win.ShowWindow(l.window, win.SW_HIDE)
		log.Print("queue_presentation_failed: ", reason)
	}
}

func item(menu win.HMENU, flags uintptr, id uintptr, label string) bool {
	ptr := windows.StringToUTF16Ptr(strings.ReplaceAll(label, "&", "&&"))
	r, _, _ := appendMenu.Call(uintptr(menu), flags, id, uintptr(unsafe.Pointer(ptr)))
	return r != 0
}

const (
	menuDismiss = 1
	menuClear   = 2
	menuQuit    = 3
	menuPause   = 4
	menuFirst   = 100
)

func queueMenu(count QueueStatus, pending []Batch, status remoteStatus) (win.HMENU, error) {
	menu := win.CreatePopupMenu()
	if menu == 0 {
		return 0, fmt.Errorf("create menu")
	}
	fail := func() (win.HMENU, error) { win.DestroyMenu(menu); return 0, fmt.Errorf("append menu") }
	if !item(menu, 1, 0, "F9   "+count.label()) {
		return fail()
	}
	label := "暫停傳送"
	if status.Paused {
		label = "繼續傳送"
	}
	if !item(menu, 1, 0, "Remote · "+status.State+"  "+status.Error) || !item(menu, 0, menuPause, label) {
		return fail()
	}
	if len(pending) > 0 {
		if !item(menu, 0, menuClear, "取消全部等待    長按 F9") {
			return fail()
		}
		var parent win.HMENU
		for i, b := range pending {
			if i%12 == 0 {
				parent = menu
				if len(pending) > 12 {
					parent = win.CreatePopupMenu()
					if parent == 0 {
						return fail()
					}
					if !item(menu, 0x10, uintptr(parent), fmt.Sprintf("等待 %d–%d", i+1, min(i+12, len(pending)))) {
						win.DestroyMenu(parent)
						return fail()
					}
				}
			}
			timestamp := time.UnixMilli(b.Frames[0].Pressed).Local().Format("15:04:05")
			if !item(parent, 0, uintptr(menuFirst+i), fmt.Sprintf("取消 #%d   %s   %d 張   %s", i+1, timestamp, len(b.Frames), b.Rule.ID)) {
				return fail()
			}
		}
	}
	if !item(menu, 0x800, 0, "") || !item(menu, 0, menuDismiss, "隱藏回答") || !item(menu, 0, menuQuit, "結束 F9") {
		return fail()
	}
	return menu, nil
}

func (l *listener) showTrayMenu() {
	if l.queue == nil || l.menuOpen {
		return
	}
	l.menuOpen = true
	defer func() { l.menuOpen = false }()
	l.pollQueue(time.Now(), true)
	totals, entries := l.queue.summary(l.profiles)
	menu, err := queueMenu(totals, entries, l.status.Remote)
	if err != nil {
		log.Print("tray_menu_failed: ", err)
		return
	}
	defer win.DestroyMenu(menu)
	var pt win.POINT
	if !win.GetCursorPos(&pt) {
		return
	}
	// Keep the non-activating overlay out of the foreground, even on tray input.
	id := win.TrackPopupMenu(menu, win.TPM_RIGHTBUTTON|win.TPM_NONOTIFY|win.TPM_RETURNCMD, pt.X, pt.Y, 0, l.window, nil)
	win.PostMessage(l.window, win.WM_NULL, 0, 0)
	switch {
	case id == menuPause:
		l.remote.paused.Store(!l.remote.paused.Load())
		l.remote.signal()
		l.pollQueue(time.Now(), true)
	case id == menuQuit:
		win.PostMessage(l.window, win.WM_CLOSE, 0, 0)
	case id == menuDismiss:
		l.dismiss("dismissed")
	case id == menuClear:
		l.cancelWaiting("", time.Now())
	case id >= menuFirst && int(id-menuFirst) < len(entries):
		l.cancelWaiting(entries[id-menuFirst].ID, time.Now())
	}
}
