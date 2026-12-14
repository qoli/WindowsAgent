package assistinstall

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyRejectsRelativePathsBeforeMutation(t *testing.T) {
	err := Apply(context.Background(), Request{Operation: OperationInstall, StageDir: "relative", CatalogPath: "catalog.json", DataDir: "data"})
	if err == nil || !strings.Contains(err.Error(), "stage directory must be absolute") {
		t.Fatalf("Apply() error = %v", err)
	}
}

func TestApplyRequiresCatalogInsideStage(t *testing.T) {
	root := t.TempDir()
	err := Apply(context.Background(), Request{
		Operation:   OperationInstall,
		StageDir:    filepath.Join(root, "stage"),
		CatalogPath: filepath.Join(root, "elsewhere.json"),
		DataDir:     filepath.Join(root, "data"),
	})
	if err == nil || !strings.Contains(err.Error(), "inside the staging directory") {
		t.Fatalf("Apply() error = %v", err)
	}
}

func TestApplyRejectsUnknownOperation(t *testing.T) {
	err := Apply(context.Background(), Request{Operation: "magic"})
	if err == nil || !strings.Contains(err.Error(), "unsupported setup operation") {
		t.Fatalf("Apply() error = %v", err)
	}
}

func TestSetupCannotRunGeneralUpdates(t *testing.T) {
	err := Apply(context.Background(), Request{Operation: "update"})
	if err == nil || !strings.Contains(err.Error(), "unsupported setup operation") || strings.Contains(installerScript, "deploy-windows-binaries") {
		t.Fatal("update must remain Harness-owned")
	}
}

func TestEmbeddedInstallerWrapsRepositoryInstallersAndRollback(t *testing.T) {
	for _, required := range []string{
		"scheduled task '$($entry.Key)' is not owned by WindowsAgent",
		"Export-ScheduledTask",
		"release artifact SHA-256 mismatch",
		"Register-ScheduledTask",
		"previousTaskXML",
		`install-windows-capture-agent.ps1`,
		`-AllowEmptyRules`,
		`-StartupMode WatchdogManaged`,
		`install-windows-watchdog.ps1`,
		`-StartAtLogon:$watchdogStartAtLogon`,
		"windowsagent-release.json",
		"SHA256SUMS",
	} {
		if !strings.Contains(installerScript, required) {
			t.Fatalf("embedded installer is missing %q", required)
		}
	}
}

func TestAssistSetupIsTransactional(t *testing.T) {
	backup := strings.Index(installerScript, "$previousTaskXML[$entry.Key] = Export-ScheduledTask")
	deploy := strings.Index(installerScript, `install-windows-capture-agent.ps1`)
	verify := strings.Index(installerScript, `[string]$installedTask.Principal.RunLevel -cne "Highest"`)
	commit := strings.Index(installerScript, `Remove-Item -LiteralPath $backupDir -Recurse -Force -ErrorAction SilentlyContinue`)
	readiness := strings.Index(installerScript, `$runtimeReadiness = Assert-AssistRuntimeReady`)
	if backup < 0 || deploy <= backup || verify <= deploy || readiness <= verify || commit <= readiness {
		t.Fatal("setup must retain rollback XML, precede restart, and verify before commit")
	}
	for _, required := range []string{
		`-StartupMode WatchdogManaged -AgentRunLevel Highest`,
		`[string]$installedTask.Principal.LogonType -cne "Interactive"`,
		`Register-ScheduledTask -TaskName $taskName -Xml $previousTaskXML[$taskName] -Force`,
	} {
		if !strings.Contains(installerScript, required) {
			t.Fatalf("Assist elevation contract missing %q", required)
		}
	}
	if strings.Contains(installerScript, "-AgentRunLevel Limited") {
		t.Fatal("Assist must not reinstall the Agent with a filtered token")
	}
}
