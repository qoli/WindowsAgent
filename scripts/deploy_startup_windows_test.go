//go:build windows

package installerscripts

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Exercise the real coordinator and real file transactions in a temporary
// directory. No installed task, process, registry key or network endpoint is used.
func TestDeploymentStartupTransaction(t *testing.T) {
	dir := t.TempDir()
	script := DeployWindowsBinaries
	start := strings.Index(script, `        $receipt.phase = "configure_crash_dumps"`)
	end := strings.Index(script, `        $receipt.phase = "start_and_verify"`)
	if start < 0 || end <= start {
		t.Fatal("missing registry setup boundaries")
	}
	script = script[:start] + script[end:]
	script = strings.Replace(script, "$payload = [IO.Path]::GetFullPath($PayloadRoot)", deploymentFixtures+"\n$payload = [IO.Path]::GetFullPath($PayloadRoot)", 1)
	if !strings.Contains(script, deploymentFixtures) {
		t.Fatal("missing deployment fixture boundary")
	}
	if err := os.WriteFile(filepath.Join(dir, "deploy.ps1"), []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	testFile := filepath.Join(dir, "test.ps1")
	if err := os.WriteFile(testFile, []byte(deploymentCases), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", testFile)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "transactions verified") {
		t.Fatalf("fixture: %v\n%s", err, out)
	}
}

const deploymentFixtures = `
function Stop-ScheduledTask { param($TaskName) }
function Wait-PathStopped { param($ExecutablePath) }
function Start-ScheduledTask {
    param($TaskName)
    $script:generation++
    $script:tick = 0
    $script:start = [DateTime]::UtcNow
    [IO.File]::WriteAllText($statusPath, "fixture")
}
function Assert-WatchdogConfig { param($Executable,$ConfigFile) }
function Get-Process {
    param($Name)
    [pscustomobject]@{Path=$watchdogPath; SessionId=1; Id=$script:generation; StartTime=$script:start; HasExited=$false}
}
function Get-TaskSnapshot {
    param($TaskName,$ExpectedDescription,$OwnershipLabel)
    $exe = switch ($TaskName) {
        "stream" {"windows-event-stream.exe"}
        "agent" {"windows-capture-agent.exe"}
        default {"windows-watchdog.exe"}
    }
    return @{execute=(Join-Path $root $exe); arguments=('--config "' + $configPath + '" --status-file "' + $root + '\watchdog\status.json" --log-file "log"')}
}
function Get-RuntimeState {
    param($Targets,$WatchdogPath,$TargetTaskNames)
    if ($script:generation -gt 0 -and $script:tick -lt 6) { throw "premature verification" }
    return @{healthy=$true; watchdog=@{process_id=$script:generation}}
}
function Assert-TaskActionsPreserved { param($Before,$State) }
function Read-WatchdogStatus {
    param($Path)
    $script:tick++
    $owner = @{pid=$script:generation; startedAt=$script:start.ToString("o"); state="IDLE"; lastCycleStartedAt=$script:start.ToString("o"); lastCycleCompletedAt=[DateTime]::UtcNow.ToString("o")}
    $agent = @{id="agent"; state="HEALTHY"; detail="fixture"}
    switch ($script:tick) {
        1 { $owner.pid = 999 }
        2 { $owner.startedAt = $script:start.AddDays(-1).ToString("o") }
        3 { $agent.state = "BLOCKED" }
        4 { $agent.state = "STARTUP_GRACE" }
        5 { $owner.state = "OBSERVING" }
        6 {
            if ($script:generation -eq 1) {
                switch ($case) {
                    "rollback" { $agent.state = "OBSERVATION_FAILED" }
                    "missing" { $agent.id = "unexpected" }
                    "late" { $agent.state = "CIRCUIT_OPEN" }
                }
            }
        }
    }
    return [pscustomobject]@{schemaVersion=1; watchdog=$owner; targets=@([pscustomobject]$agent,[pscustomobject]@{id="stream"; state="HEALTHY"})}
}
$script:generation=0
`

const deploymentCases = `
$ErrorActionPreference="Stop"
$payload = Join-Path $PSScriptRoot "payload"
$root = Join-Path $PSScriptRoot "installed"
New-Item -ItemType Directory $payload,(Join-Path $root "watchdog") -Force | Out-Null
$configPath = Join-Path $root "watchdog\config.json"
$names = @("capture-agent","wgc-worker","event-stream","action-osd","watchdog","observer","observation-script-runner","observation-job","evidence-recorder","visual-log","event-web","sftp")
$sum = Join-Path $payload "SHA256SUMS"
foreach ($name in $names) {
    $file = "windows-"+$name+".exe"
    $path = Join-Path $payload $file
    [IO.File]::WriteAllText($path, "candidate")
    Add-Content $sum ((Get-FileHash $path).Hash.ToLowerInvariant()+"  "+$file) -Encoding ASCII
}
foreach ($case in @("preview","rollback","missing","late","preserve")) {
    foreach ($name in $names) { [IO.File]::WriteAllText((Join-Path $root ("windows-"+$name+".exe")), "original") }
    $targets = foreach ($id in @("agent","stream")) {
        $deps = @()
        if ($id -eq "agent") { $deps = @("stream") }
        @{id=$id; startAfterHealthy=$deps; probes=@(@{type="http-json"; timeoutMs=1000})
          recovery=@{scheduledTaskName=$id;expectedTaskDescription="fixture";startupGraceMs=5000;actionTimeoutMs=20000}}
    }
    [IO.File]::WriteAllText($configPath, (@{targets=$targets; checkIntervalMs=1000} | ConvertTo-Json -Depth 10))
    $original = (Get-FileHash $configPath).Hash
    $json = & (Join-Path $PSScriptRoot "deploy.ps1") -PayloadRoot $payload -DataDir $root -PayloadSha256 (Get-FileHash $sum).Hash.ToLowerInvariant() -DeploymentId ([guid]::NewGuid().ToString("N")) -MigrateStartupGrace:($case -ne "preserve") -ValidateOnly:($case -eq "preview")
    $r = $json | ConvertFrom-Json
    if ($r.previous_plan.wait_seconds -ne 59 -or $r.previous_plan.recommended_changes.Count -ne 2) { throw "plan: $json" }
    if ($case -ne "preserve" -and $r.startup_plan.wait_seconds -ne 204) { throw "critical path: $json" }
    if ($case -ne "late" -and (Get-FileHash $configPath).Hash -ne $original) { throw "configuration changed: $case" }
    switch ($case) {
        "preview" { if ($r.status -ne "VALIDATED" -or $r.config_migrated) { throw $json } }
        "preserve" { if ($r.status -ne "SUCCEEDED" -or $r.config_migrated) { throw $json } }
        "late" { if ($r.status -ne "SUCCEEDED" -or !$r.config_migrated -or !$r.startup.circuit_open.agent) { throw $json } }
        default {
            if ($r.status -ne "ROLLED_BACK" -or !$r.config_restored -or !$r.rollback_verified -or $r.startup.last_status.watchdog.pid -ne 1 -or $r.rollback_startup.verification.watchdog.process_id -ne 2) { throw $json }
            if ($case -eq "rollback" -and $r.error -notmatch "OBSERVATION_FAILED") { throw $json }
            if ($case -eq "missing" -and $r.error -notmatch "match installed targets") { throw $json }
        }
    }
}
"transactions verified"
`
