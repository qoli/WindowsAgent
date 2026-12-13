//go:build windows

// Package runtimeacceptance exercises real Windows executables, without
// installing a task, starting a watchdog or using the installed journal.
package runtimeacceptance

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/eventclient"
)

var (
	binDir        = flag.String("windowsagent-bin", "", "absolute path to the Windows binaries under test")
	foregroundEXE = flag.String("interactive-foreground", "", "opt in to desktop tests for this foreground executable")
)

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func write(t *testing.T, name, content string) {
	t.Helper()
	requireOK(t, os.MkdirAll(filepath.Dir(name), 0700))
	requireOK(t, os.WriteFile(name, []byte(content), 0600))
}

type fixture struct {
	root, token, events string
	http                *http.Client
	client              *eventclient.Client
}

func newFixture(t *testing.T, extra ...string) *fixture {
	t.Helper()
	if *binDir == "" {
		if *foregroundEXE != "" {
			t.Fatal("-interactive-foreground requires -windowsagent-bin")
		}
		t.Skip("specify -windowsagent-bin for native process acceptance")
	}
	if !filepath.IsAbs(*binDir) {
		t.Fatal("absolute -windowsagent-bin required")
	}
	dir := t.TempDir()
	for _, binary := range append([]string{"windows-event-stream.exe"}, extra...) {
		data, err := os.ReadFile(filepath.Join(*binDir, binary))
		requireOK(t, err)
		local := filepath.Join(dir, binary)
		requireOK(t, os.WriteFile(local, data, 0700))
		copy, err := os.ReadFile(local)
		requireOK(t, err)
		if len(data) == 0 || sha256.Sum256(copy) != sha256.Sum256(data) {
			t.Fatalf("candidate copy mismatch: %s", binary)
		}
	}
	key := make([]byte, 32)
	_, err := rand.Read(key)
	requireOK(t, err)
	f := &fixture{root: dir, token: filepath.Join(dir, "event-api.token"), events: loopback(t),
		http: &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{}}}
	t.Cleanup(f.http.CloseIdleConnections)
	write(t, f.token, hex.EncodeToString(key))
	f.client, err = eventclient.New("http://"+f.events, f.token, f.http)
	requireOK(t, err)
	return f
}

func loopback(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	requireOK(t, err)
	addr := l.Addr().String()
	requireOK(t, l.Close())
	return addr
}

type process struct {
	cmd  *exec.Cmd
	done chan struct{}
	err  error
}

func (f *fixture) launch(t *testing.T, binary string, args ...string) *process {
	t.Helper()
	cmd := exec.Command(filepath.Join(f.root, binary), args...)
	cmd.Dir = f.root
	cmd.Env = append(os.Environ(), "TMP="+f.root, "TEMP="+f.root)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	requireOK(t, cmd.Start())
	p := &process{cmd: cmd, done: make(chan struct{})}
	go func() { p.err = cmd.Wait(); close(p.done) }()
	t.Cleanup(func() { p.stop(t) })
	return p
}

func (p *process) stop(t *testing.T) {
	t.Helper()
	select {
	case <-p.done:
		return
	default:
	}
	if err := p.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Error(err)
	}
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		t.Error("candidate failed to exit")
	}
}

func (f *fixture) ready(t *testing.T, p *process, addr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/healthz", nil)
		requireOK(t, err)
		if resp, err := f.http.Do(req); err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		select {
		case <-p.done:
			t.Fatalf("%s exited before ready: %v", filepath.Base(p.cmd.Path), p.err)
		case <-ctx.Done():
			t.Fatalf("%s did not become healthy", filepath.Base(p.cmd.Path))
		case <-time.After(50 * time.Millisecond):
		}
	}
}
func (f *fixture) startEvents(t *testing.T, segmentSize, window string) *process {
	t.Helper()
	p := f.launch(t, "windows-event-stream.exe", "--listen", f.events, "--token-file", f.token,
		"--data-dir", filepath.Join(f.root, "events"), "--log-file", filepath.Join(f.root, "events.log"),
		"--segment-events", segmentSize, "--replay-window-events", window)
	f.ready(t, p, f.events)
	_, err := f.client.LastSequence(context.Background())
	requireOK(t, err)
	return p
}
