//go:build windows

package watchdog

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProcessSnapshotSharesOneWindowsEnumeration(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	c := &windowsProcessCycle{snapshot: func(ctx context.Context) (processIndex, error) { count++; return processCandidates(ctx) }}
	ctx := context.Background()
	for i := 0; i < 8; i++ {
		got, err := c.FindByExecutablePath(ctx, exe)
		if err != nil || len(got) != 1 || got[0].PID != uint32(os.Getpid()) {
			t.Fatal(got, err)
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
	delete(c.index, strings.ToUpper(filepath.Base(exe)))
	got, err := c.FindByExecutablePath(ctx, exe)
	if err != nil || count != 2 || len(got) != 1 || got[0].PID != uint32(os.Getpid()) {
		t.Fatal("used stale absence", count, got, err)
	}
	wrong := filepath.Join(t.TempDir(), filepath.Base(exe))
	if got, err = c.FindByExecutablePath(ctx, wrong); err != nil || len(got) != 0 || count != 3 {
		t.Fatal("accepted wrong full path", count, got, err)
	}
	t.Log("eight probes, one Toolhelp enumeration, stale absence refreshed and basename-only match rejected")
}
