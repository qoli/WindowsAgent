//go:build windows

package ruleapp

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"unsafe"

	"github.com/lxn/win"
	"golang.org/x/sys/windows"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/rules"
)

// Run is independent of OCR initialization and receives the most recent
// foreground observation, including an empty one on observation failure.
func Run(ctx context.Context, root string, store *rules.Store, logger *slog.Logger, samples <-chan foreground.Info) {
	newManager(root, installed(store), native{}, logger).run(ctx, samples)
}

type native struct{}

func (native) foreground() (foreground.Info, error) { return foreground.Snapshot() }

type handle struct {
	id    identity
	proc  windows.Handle
	job   windows.Handle // Never set for an observed owner.
	files []*os.File
}

func (h *handle) identity() identity { return h.id }
func (h *handle) exited() (bool, error) {
	status, err := windows.WaitForSingleObject(h.proc, 0)
	if err != nil {
		return false, err
	}
	switch status {
	case windows.WAIT_OBJECT_0:
		return true, nil
	case uint32(windows.WAIT_TIMEOUT):
		return false, nil
	default:
		return false, errors.New("process wait failed")
	}
}

// The handle stays open through enumeration. Only windows belonging to this
// live child may receive WM_CLOSE. No executable-wide quit command is sent.
var closeWindow = windows.NewCallback(func(hwnd windows.HWND, p *handle) uintptr {
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err == nil && pid == p.id.PID {
		if gone, e := p.exited(); e == nil && !gone {
			win.PostMessage(win.HWND(hwnd), win.WM_CLOSE, 0, 0)
		}
	}
	return 1
})

func (h *handle) close() error {
	var cleanup error
	if h.job != 0 {
		if gone, e := h.exited(); e == nil && !gone {
			_ = windows.EnumWindows(closeWindow, unsafe.Pointer(h))
			_, _ = windows.WaitForSingleObject(h.proc, 1200)
		}
		cleanup = windows.CloseHandle(h.job)
		// Wait for the main image to be released before a replacement can start.
		if status, e := windows.WaitForSingleObject(h.proc, 1000); e != nil || status != windows.WAIT_OBJECT_0 {
			cleanup = errors.Join(cleanup, errors.New("child shutdown unconfirmed"))
		}
		for _, f := range h.files {
			cleanup = errors.Join(cleanup, f.Close())
		}
	}
	return errors.Join(cleanup, windows.CloseHandle(h.proc))
}

func sameUser(t windows.Token) bool {
	a, err := t.GetTokenUser()
	if err != nil {
		return false
	}
	b, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && a.User.Sid.Equals(b.User.Sid)
}

func tokenFlag(t windows.Token, attribute uint32) (bool, error) {
	var n, size uint32
	if err := windows.GetTokenInformation(t, attribute, (*byte)(unsafe.Pointer(&n)), 4, &size); err != nil {
		return false, err
	}
	if size != 4 && !(attribute == windows.TokenHasRestrictions && size == 1) {
		return false, errors.New("invalid token flag response")
	}
	return n != 0, nil
}

func processIdentity(h windows.Handle, pid uint32, path string, child bool) (identity, error) {
	var me, session uint32
	if windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &me) != nil || me == 0 || windows.ProcessIdToSessionId(pid, &session) != nil || session != me {
		return identity{}, launchError("session")
	}
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &size) != nil || size == 0 || size >= uint32(len(buf)) || !strings.EqualFold(windows.UTF16ToString(buf[:size]), path) {
		return identity{}, launchError("image_identity")
	}
	var token windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token) != nil {
		return identity{}, launchError("process_user")
	}
	defer token.Close()
	if !sameUser(token) {
		return identity{}, launchError("user_mismatch")
	}
	if child {
		if !standardUser(token) {
			return identity{}, launchError("child_elevation")
		}
	}
	var start, exit, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &start, &exit, &kernel, &user) != nil || start.Nanoseconds() <= 0 {
		return identity{}, launchError("creation_time")
	}
	return identity{PID: pid, Created: start.Nanoseconds(), Session: session}, nil
}

func (native) owner(f foreground.Info) (process, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, f.ProcessID)
	if err != nil {
		return nil, err
	}
	id, err := processIdentity(h, f.ProcessID, f.ExecutablePath, false)
	if err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	return &handle{id: id, proc: h}, nil
}

// A collision with an independently started app or one of its helpers blocks
// automatic ownership. An ambiguous same-name process is never terminated.
func noCollision(b binding, exclude uint32) error {
	var session uint32
	if windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session) != nil || session == 0 {
		return launchError("session")
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return launchError("process_inventory")
	}
	defer windows.CloseHandle(snapshot)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	images := b.images()
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if entry.ProcessID == exclude {
			continue
		}
		name := windows.UTF16ToString(entry.ExeFile[:])
		for _, a := range images {
			if !strings.EqualFold(name, a.Name) {
				continue
			}
			var other uint32
			if windows.ProcessIdToSessionId(entry.ProcessID, &other) != nil {
				return launchError("collision_check")
			}
			if other == session {
				return errExternal
			}
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return launchError("process_inventory")
	}
	return nil
}

// A restricted primary token can retain the source UAC elevation flag.
// Verify the effective groups and integrity level on both sides of creation.
func standardUser(t windows.Token) bool {
	high, err := tokenFlag(t, windows.TokenElevation)
	if err != nil {
		return false
	}
	if high {
		if reduced, e := tokenFlag(t, windows.TokenHasRestrictions); e != nil || !reduced {
			return false
		}
	}
	if ui, e := tokenFlag(t, windows.TokenUIAccess); e != nil || ui {
		return false
	}
	groups, err := t.GetTokenGroups()
	if err != nil {
		return false
	}
	admin, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return false
	}
	medium, err := windows.CreateWellKnownSid(windows.WinMediumLabelSid)
	if err != nil {
		return false
	}
	labelOK := false
	for _, g := range groups.AllGroups() {
		if g.Sid.Equals(admin) && (g.Attributes&windows.SE_GROUP_ENABLED != 0 || g.Attributes&windows.SE_GROUP_USE_FOR_DENY_ONLY == 0) {
			return false
		}
		if g.Attributes&windows.SE_GROUP_INTEGRITY != 0 {
			labelOK = g.Sid.Equals(medium)
		}
	}
	return labelOK
}
