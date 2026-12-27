//go:build windows

package ruleapp

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/qoli/WindowsAgent/internal/foreground"
	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/ruleinventory"
)

// The signed-in acceptance fixture uses GUI-subsystem copies of the test
// binary. It never activates a window, opens the clipboard or sends input.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "--fixture-owner", "--fixture-relay":
			time.Sleep(40 * time.Second)
			return
		case "--fixture-helper":
			self, err := os.Executable()
			if err != nil {
				os.Exit(70)
			}
			relay := exec.Command(strings.TrimSuffix(self, "-app.exe")+"-relay.exe", "--fixture-relay")
			if relay.Start() != nil {
				os.Exit(71)
			}
			if err := os.WriteFile("ready", []byte(strconv.Itoa(relay.Process.Pid)), 0600); err != nil {
				os.Exit(72)
			}
			for deadline := time.Now().Add(35 * time.Second); time.Now().Before(deadline); {
				if _, err := os.Stat("quit"); err == nil {
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
			return
		}
	}
	os.Exit(m.Run())
}

// Only the foreground source is synthetic. All session, token, Job, path,
// process-time, exclusivity and digest checks use the actual Windows host.
type fixtureNative struct {
	native
	f foreground.Info
}

func (h *fixtureNative) foreground() (foreground.Info, error) { return h.f, nil }

func TestInteractiveRuleApp(t *testing.T) {
	if os.Getenv("WINDOWSAGENT_TEST_RULE_APP") != "1" {
		t.Skip("requires isolated GUI test exe and signed-in Windows desktop")
	}
	local := os.Getenv("LOCALAPPDATA")
	dir, err := os.MkdirTemp(local, "RuleAppFixture-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if e := os.RemoveAll(dir); e != nil {
			t.Error(e)
		}
	}()
	before := windows.GetForegroundWindow()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Base(dir)
	img := func(suffix string) asset {
		name := base + suffix + ".exe"
		if err := os.WriteFile(filepath.Join(dir, name), data, 0700); err != nil {
			t.Fatal(err)
		}
		return asset{Name: name, SHA256: ruleinventory.Hash(data)}
	}
	ownerImage := img("-owner")
	ownerPath := filepath.Join(dir, ownerImage.Name)
	owner := exec.Command(ownerPath, "--fixture-owner")
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if owner.ProcessState == nil {
			_ = owner.Process.Kill()
			_ = owner.Wait()
		}
	}()
	f := foreground.Info{ProcessID: uint32(owner.Process.Pid), ExecutableName: ownerImage.Name, ExecutablePath: ownerPath, ObservedAt: time.Now()}
	host := &fixtureNative{f: f}
	b := binding{ID: "fixture", Directory: base, RuleID: f.ExecutableName, Owner: ownerPath, Image: img("-app"), Helpers: []asset{img("-relay")}, Args: []string{"--fixture-helper"}}
	if err := rulefs.WriteJSON(filepath.Join(dir, configName), config{1, []binding{b}}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	makeManager := func() *manager {
		return newManager(dir, func(context.Context, string, string) (string, error) { return "test", nil }, host, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}
	wait := func(cond func() bool) {
		t.Helper()
		end := time.Now().Add(5 * time.Second)
		for !cond() {
			if time.Now().After(end) {
				t.Fatal("condition timed out")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	ready := filepath.Join(dir, "ready")
	start := func(m *manager) windows.Handle {
		t.Helper()
		m.step(ctx, f)
		s := m.slots[b.ID]
		if s == nil || s.child == nil {
			t.Fatalf("no managed child, stage %v", m.warnings)
		}
		id := s.child.identity()
		t.Logf("child %d session %d same user, standard token verified", id.PID, id.Session)
		var pid int
		wait(func() bool { x, _ := os.ReadFile(ready); pid, _ = strconv.Atoi(string(x)); return pid > 0 })
		relay, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { windows.CloseHandle(relay) })
		if _, err := processIdentity(relay, uint32(pid), filepath.Join(dir, b.Helpers[0].Name), true); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 6; i++ {
			m.step(ctx, foreground.Info{})
			m.step(ctx, f)
		}
		if m.slots[b.ID].child.identity() != id {
			t.Fatal("restarted on refocus")
		}
		if _, e := host.launch(b, func() bool { return true }); !errors.Is(e, errExternal) {
			t.Fatal("duplicate launch accepted", e)
		}
		if file, e := os.OpenFile(filepath.Join(dir, b.Helpers[0].Name), os.O_WRONLY, 0); e == nil {
			file.Close()
			t.Fatal("pinned helper writable")
		}
		return relay
	}
	closed := func(h windows.Handle) {
		t.Helper()
		if status, e := windows.WaitForSingleObject(h, 2000); e != nil || status != windows.WAIT_OBJECT_0 {
			t.Fatal("grandchild survived", e, status)
		}
		if err := os.Remove(ready); err != nil {
			t.Fatal(err)
		}
	}
	bad := b
	bad.Image.SHA256 = strings.Repeat("0", 64)
	if _, err := host.launch(bad, func() bool { return true }); err != launchError("asset_digest") {
		t.Fatal("digest not enforced", err)
	}
	calls := 0
	if _, err := host.launch(b, func() bool { calls++; return calls < 2 }); !errors.Is(err, errStale) {
		t.Fatal("suspended admission", err)
	}
	if _, e := os.Stat(ready); !os.IsNotExist(e) {
		t.Fatal("stale launch executed")
	}
	m := makeManager()
	defer m.shutdown()
	relay := start(m)
	if err := os.WriteFile(filepath.Join(dir, "quit"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { m.step(ctx, f); return m.slots[b.ID].child == nil })
	closed(relay)
	m.shutdown()
	if err := os.Remove(filepath.Join(dir, "quit")); err != nil {
		t.Fatal(err)
	}
	restored := makeManager()
	restored.step(ctx, f)
	if s := restored.slots[b.ID]; s == nil || !s.paused || s.child != nil {
		t.Fatal("restart lost suppression")
	}
	restored.shutdown()
	if err := os.Remove(filepath.Join(dir, "rule-app-"+b.ID+".state.json")); err != nil {
		t.Fatal(err)
	}
	relay = start(m)
	m.shutdown()
	closed(relay)
	relay = start(m)
	if err := owner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = owner.Wait()
	m.step(ctx, foreground.Info{})
	if len(m.slots) != 0 {
		t.Fatal("exited owner still attached")
	}
	closed(relay)
	if windows.GetForegroundWindow() != before {
		t.Error("foreground changed during fixture")
	}
	t.Logf("verified job cleanup, manual exit, restart, foreground and owner exit for %d", f.ProcessID)
}
