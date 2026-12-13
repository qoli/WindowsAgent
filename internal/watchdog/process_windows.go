//go:build windows

package watchdog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type WindowsProcessInspector struct{}

func (WindowsProcessInspector) SessionID() (uint32, error) {
	var session uint32
	err := windows.ProcessIdToSessionId(uint32(os.Getpid()), &session)
	return session, err
}

func (WindowsProcessInspector) newProcessCycle() ProcessInspector {
	return &windowsProcessCycle{snapshot: processCandidates}
}

func (p WindowsProcessInspector) FindByExecutablePath(ctx context.Context, path string) ([]ProcessInfo, error) {
	return p.newProcessCycle().FindByExecutablePath(ctx, path)
}

type processIndex map[string][]uint32

// Cache names and candidate PIDs only for a single, unmodified cycle. Open
// every candidate at probe time for the full path and session. A negative or
// ambiguous result from a reused index needs a fresh snapshot before recovery.
type windowsProcessCycle struct {
	WindowsProcessInspector
	snapshot func(context.Context) (processIndex, error)
	index    processIndex
}

func (c *windowsProcessCycle) FindByExecutablePath(ctx context.Context, expectedPath string) ([]ProcessInfo, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.index != nil {
		matches, err := c.index.resolve(ctx, expectedPath)
		if err != nil || len(matches) == 1 {
			return matches, err
		}
	}
	index, err := c.snapshot(ctx)
	if err != nil {
		return nil, err
	}
	c.index = index
	return index.resolve(ctx, expectedPath)
}

func processCandidates(ctx context.Context) (processIndex, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("create process snapshot: %w", err)
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return nil, fmt.Errorf("read first process snapshot entry: %w", err)
	}
	index := make(processIndex)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		key := strings.ToUpper(windows.UTF16ToString(entry.ExeFile[:]))
		index[key] = append(index[key], entry.ProcessID)
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				return index, nil
			}
			return nil, fmt.Errorf("read next process snapshot entry: %w", err)
		}
	}
}

func (index processIndex) resolve(ctx context.Context, expectedPath string) ([]ProcessInfo, error) {
	wanted := filepath.Clean(expectedPath)
	var matches []ProcessInfo
	for _, pid := range index[strings.ToUpper(filepath.Base(wanted))] {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		process, matched, err := inspectProcess(pid, wanted)
		if err != nil {
			return nil, fmt.Errorf("verify candidate process %d: %w", pid, err)
		}
		if matched {
			matches = append(matches, process)
		}
	}
	return matches, nil
}

// Hold the same process handle across the image, owner and session checks.
func inspectProcess(processID uint32, wanted string) (ProcessInfo, bool, error) {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, processID)
	if err != nil {
		return ProcessInfo{}, false, err
	}
	defer windows.CloseHandle(process)
	buffer := make([]uint16, 32768)
	size := uint32(len(buffer))
	if err := windows.QueryFullProcessImageName(process, 0, &buffer[0], &size); err != nil {
		return ProcessInfo{}, false, err
	}
	if size == 0 || size > uint32(len(buffer)) {
		return ProcessInfo{}, false, errors.New("QueryFullProcessImageNameW returned an invalid path length")
	}
	if !strings.EqualFold(filepath.Clean(windows.UTF16ToString(buffer[:size])), wanted) {
		return ProcessInfo{}, false, nil
	}
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return ProcessInfo{}, false, fmt.Errorf("open process owner: %w", err)
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return ProcessInfo{}, false, fmt.Errorf("read process owner: %w", err)
	}
	current, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return ProcessInfo{}, false, fmt.Errorf("read watchdog owner: %w", err)
	}
	if !user.User.Sid.Equals(current.User.Sid) {
		return ProcessInfo{}, false, errors.New("process belongs to another account")
	}
	var sessionID uint32
	if err := windows.ProcessIdToSessionId(processID, &sessionID); err != nil {
		return ProcessInfo{}, false, fmt.Errorf("resolve session: %w", err)
	}
	return ProcessInfo{PID: processID, SessionID: sessionID}, true, nil
}
