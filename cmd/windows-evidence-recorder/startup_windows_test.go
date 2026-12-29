//go:build windows && amd64

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/evidence"
	"github.com/qoli/WindowsAgent/internal/rulefs"
	"github.com/qoli/WindowsAgent/internal/rules"
)

func TestPullProfileIsExplicitAndSeparateFromStartupReport(t *testing.T) {
	root := t.TempDir()
	args := []string{"--data-dir", root, "--config", filepath.Join(root, "active.json"), "--token-file", filepath.Join(root, "token")}
	if opt, err := parseFlags(args); err != nil || opt.pullConfig != "" {
		t.Fatal("default must be loopback only", err)
	}
	pull := filepath.Join(root, "private profile.json")
	if opt, err := parseFlags(append(args, "--pull-config", pull)); err != nil || opt.pullConfig != pull {
		t.Fatal("valid profile flag", err)
	}
	for _, extra := range [][]string{
		{"--pull-config="}, {"--pull-config", "relative"},
		{"--pull-config", pull, "--pull-config", pull},
		{"--pull-config", filepath.Join(root, "STARTUP.json")},
	} {
		if _, err := parseFlags(append(args, extra...)); err == nil {
			t.Fatalf("accepted %q", extra)
		}
	}
}

func TestStartupRejectsDamagedManifestOnWindows(t *testing.T) {
	exe := os.Getenv("WINDOWSAGENT_EVIDENCE_EXE")
	if exe == "" {
		t.Skip("set WINDOWSAGENT_EVIDENCE_EXE to the GUI build")
	}
	root := t.TempDir()
	cfg := evidence.Config{SchemaVersion: evidence.SchemaVersion, ModuleID: "test/evidence", Kind: "evidence-recorder", Runtime: evidence.RuntimeID, TargetExecutable: "Fixture.exe",
		Recording: evidence.RecordingConfig{Width: 1920, Height: 1080, FramesPerSecond: 1, SegmentSeconds: 10, Codec: "h264", Container: "mp4", Bitrate: 4_000_000},
		FrameTap:  evidence.FrameTapConfig{Name: fmt.Sprintf(`Local\WindowsAgent.Evidence.Fixture%d.v1`, os.Getpid())}, MaxRangeSeconds: 60}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	// Use an isolated active index so startup reaches manifest validation.
	generation := strings.Repeat("a", 64)
	index := rules.EmptyIndex()
	index.Rules[cfg.TargetExecutable] = rules.Activation{Generation: generation, DeploymentID: strings.Repeat("b", 32),
		InstalledAt: time.Now().UTC(), Source: rules.Source{GitRevision: strings.Repeat("c", 40)}}
	dir := filepath.Join(root, "Rules", cfg.TargetExecutable, "versions", generation, "Evidence")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	active := filepath.Join(root, "Rules", rules.ActiveFile)
	if err := rulefs.WriteJSON(active, index); err != nil {
		t.Fatal(err)
	}
	if err := rulefs.WriteJSON(filepath.Join(dir, "config.json"), cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "segments"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"token": []byte(strings.Repeat("x", 32)), "segments/bad.json": []byte("{"), "startup.json": []byte(`{"state":"ready","pid":1}`)} {
		if err := os.WriteFile(filepath.Join(root, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--data-dir", root, "--config", active, "--rule-id", cfg.TargetExecutable, "--token-file", filepath.Join(root, "token"), "--listen", "127.0.0.1:0")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(string(out), "scan committed evidence segments") {
		t.Fatalf("exit=%v, output=%q", err, out)
	}
	result, err := os.ReadFile(filepath.Join(root, "startup.json"))
	if err != nil {
		t.Fatal(err)
	}
	var report startupReport
	if err = json.Unmarshal(result, &report); err != nil || report.PID != cmd.Process.Pid || report.State != "failed" || report.Phase != "openStore" || report.Store.Segments != 1 || report.Runtime != evidence.RuntimeID {
		t.Fatalf("report=%s err=%v", result, err)
	}
	if strings.Contains(string(result), "bad.json") || strings.Contains(string(result), "Fixture.exe") {
		t.Fatal("private detail in startup report")
	}
}
