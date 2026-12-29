//go:build windows

package installerscripts

import (
	"context"
	_ "embed"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qoli/WindowsAgent/internal/assistpowershell"
)

//go:embed windows-intent-deployment.ps1
var f9Helper []byte

//go:embed tests/f9-deployment-fixture.ps1
var f9Fixture []byte

//go:embed update-windows-capture-agent.ps1
var captureUpdater []byte

//go:embed tests/test_capture_update.ps1
var captureUpdateFixture []byte

func TestStandaloneCaptureUpdate(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "tests"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string][]byte{
		"windows-intent-deployment.ps1":    f9Helper,
		"tests/f9-deployment-fixture.ps1":  f9Fixture,
		"update-windows-capture-agent.ps1": captureUpdater,
		"tests/test_capture_update.ps1":    captureUpdateFixture,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), src, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd, err := assistpowershell.File(ctx, filepath.Join(dir, "tests", "test_capture_update.ps1"))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), `"passed":7`) {
		t.Fatalf("standalone capture transaction: %v\n%s", err, out)
	}
}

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
	if err := os.WriteFile(filepath.Join(dir, "windows-intent-deployment.ps1"), f9Helper, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "f9-fixture.ps1"), f9Fixture, 0600); err != nil {
		t.Fatal(err)
	}
	testFile := filepath.Join(dir, "test.ps1")
	if err := os.WriteFile(testFile, []byte(deploymentCases), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	cmd, err := assistpowershell.File(ctx, testFile)
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "transactions verified") {
		t.Fatalf("fixture: %v\n%s", err, out)
	}
}

const deploymentFixtures = `
function Stop-ScheduledTask {
    param($TaskName)
    if ($f9.running) { throw 'stopped a task before F9 quit' }
    $f9.taskStops++
}
function Invoke-RestMethod {
    param($Uri,$TimeoutSec)
    if ($Uri -eq "http://127.0.0.1:8787/v1/rules") {
        $active = @()
        if ($case -eq "harnessBusy") { $active += "running" }
        return @{rules=@(@{activeInvocations=$active})}
    }
    if ($Uri -eq "http://127.0.0.1:8787/healthz") {
        $version = if ($case -eq "harnessRollback") { "wrong" } else { $catalog.version }
        return @{status="ok";version=$version}
    }
    throw "unexpected fixture endpoint"
}
function Wait-PathStopped {
    param($ExecutablePath)
    if ($case -eq "harnessAbort") { throw 'fixture stop failure' }
}
function Start-ScheduledTask {
    param($TaskName)
    $script:generation++
    $script:tick = 0
    $script:start = [DateTime]::UtcNow
    [IO.File]::WriteAllText($statusPath, "fixture")
}
function Assert-WatchdogConfig { param($Executable,$ConfigFile) }
function Get-Process {
    param($Name,$Id)
    if ($Id -eq $PID) { return [pscustomobject]@{SessionId=7} }
    if ($Name -in @("windows-tailscale-adapter","windows-intent") -or $Id) { return }
    [pscustomobject]@{Path=$watchdogPath; SessionId=1; Id=$script:generation; StartTime=$script:start; HasExited=$false}
}
function Get-TaskSnapshot {
    param($TaskName,$ExpectedDescription,$OwnershipLabel)
    $exe = switch ($TaskName) {
        "stream" {"windows-event-stream.exe"}
        "web" {"windows-event-web.exe"}
        "recorder" {"windows-evidence-recorder.exe"}
        "agent" {"windows-capture-agent.exe"}
        default {"windows-watchdog.exe"}
    }
    return @{execute=(Join-Path $root $exe); arguments=('--config "' + $configPath + '" --status-file "' + $root + '\watchdog\status.json" --log-file "log"')}
}
function Get-RuntimeState {
    param($Targets,$WatchdogPath,$TargetTaskNames)
    if ($script:generation -gt 0 -and $script:tick -lt 6) { throw "premature verification" }
    if ($case -like "projection*") {
        $has = @($Targets | Where-Object { $_.id -eq "web" } | ForEach-Object { $_.probes } | Where-Object { $_.type -eq "http-json" }).Count
        if ($has -ne [int]($script:generation -eq 1)) { throw "wrong health contract during generation $script:generation" }
    }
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
                    "projectionRollback" { $agent.state = "REPAIR_REQUIRED" }
                    "evidenceRollback" { $agent.state = "OBSERVATION_FAILED" }
                    "late" { $agent.state = "CIRCUIT_OPEN" }
                }
            }
        }
    }
    $all = @([pscustomobject]$agent,[pscustomobject]@{id="stream"; state="HEALTHY"})
    if ($case -like "projection*") { $all += [pscustomobject]@{id="web"; state="HEALTHY"} }
    if ($case -like "evidence*") { $all += [pscustomobject]@{id="recorder"; state="HEALTHY"} }
    foreach ($entry in $all) { $entry | Add-Member -NotePropertyName lastObservedAt -NotePropertyValue $owner.lastCycleStartedAt }
    return [pscustomobject]@{schemaVersion=1; watchdog=$owner; targets=$all}
}
$script:generation=0
. (Join-Path $PSScriptRoot "f9-fixture.ps1") -TestHome $PSScriptRoot -TestBin $root
`

const deploymentCases = `
$ErrorActionPreference="Stop"
$payload = Join-Path $PSScriptRoot "payload"
$root = Join-Path $PSScriptRoot "installed"
New-Item -ItemType Directory $payload,(Join-Path $root "watchdog") -Force | Out-Null
$configPath = Join-Path $root "watchdog\config.json"
$names = @("capture-agent","wgc-worker","event-stream","action-osd","watchdog","observer","observation-script-runner","observation-job","evidence-recorder","visual-log","event-web","sftp","rule-install")
$sum = Join-Path $payload "SHA256SUMS"
foreach ($name in $names) {
    $file = "windows-"+$name+".exe"
    $path = Join-Path $payload $file
    [IO.File]::WriteAllText($path, "candidate")
    Add-Content $sum ((Get-FileHash $path).Hash.ToLowerInvariant()+"  "+$file) -Encoding ASCII
}
foreach ($case in @("preview","rollback","missing","late","preserve","projection","projectionRollback","evidence","evidenceLonger","evidenceRollback",
                    "harnessPreview","harnessBusy","harnessQueue","harnessPaused","harnessStale","harnessMarker","harnessWrongOwner","harnessRace",
                    "harnessUncertain","harnessCollecting","harnessShown","harnessProfileChange","harnessClaimed",
                    "harnessAfterQuit","harnessAbort","harnessRollback","harnessRestoreFail","harness")) {
    $f9 = @{running=($case -like "harness*"); taskStops=0; starts=0; quits=0; checks=0}
    $catalogArgs = @{}
    if ($case -like "harness*") {
        $adapter = "windows-tailscale-adapter.exe"
        if ($case -eq "harnessPreview") {
            $path = Join-Path $payload $adapter
            [IO.File]::WriteAllText($path, "candidate")
            Add-Content $sum ((Get-FileHash $path).Hash.ToLowerInvariant()+"  "+$adapter) -Encoding ASCII
        }
        $entries = @(Get-Content $sum | ForEach-Object {
            $parts = $_.Split(" ", [StringSplitOptions]::RemoveEmptyEntries)
            @{name=$parts[1];sha256=$parts[0]}
        })
        $manifest = Join-Path $payload "windowsagent-release.json"
        $data = @{schemaVersion=1;target="windows-amd64";version=("git-"+("a"*40));artifacts=$entries}
        [IO.File]::WriteAllText($manifest, ($data | ConvertTo-Json -Depth 4))
        $catalogArgs.RuntimeCatalogSha256 = (Get-FileHash $manifest).Hash.ToLowerInvariant()
        $catalogArgs.F9HelperSha256 = (Get-FileHash (Join-Path $PSScriptRoot "windows-intent-deployment.ps1")).Hash.ToLowerInvariant()
        $catalogArgs.PreflightOnly = $case -eq "harnessPreview"
        foreach ($name in @($adapter,"windowsagent-release.json","SHA256SUMS")) {
            [IO.File]::WriteAllText((Join-Path $root $name), "original")
        }
    }
    foreach ($name in $names) { [IO.File]::WriteAllText((Join-Path $root ("windows-"+$name+".exe")), "original") }
    $targets = foreach ($id in @("agent","stream")) {
        $deps = @()
        if ($id -eq "agent") { $deps = @("stream") }
        @{id=$id; startAfterHealthy=$deps; probes=@(@{type="http-json"; timeoutMs=1000})
          recovery=@{scheduledTaskName=$id;expectedTaskDescription="fixture";startupGraceMs=5000;actionTimeoutMs=20000}}
    }
    if ($case -like "projection*") {
        $targets += @{id="web"; startAfterHealthy=@("stream"); probes=@(@{type="process"})
           recovery=@{scheduledTaskName="web"; expectedTaskDescription="fixture"; startupGraceMs=5000;actionTimeoutMs=20000}}
    }
    if ($case -like "evidence*") {
        $grace = if ($case -eq "evidenceLonger") { 150000 } else { 90000 }
        $targets += @{id="recorder"; startAfterHealthy=@(); probes=@(@{type="process"})
           recovery=@{scheduledTaskName="recorder"; expectedTaskDescription="fixture"; startupGraceMs=$grace;actionTimeoutMs=20000}}
    }
    [IO.File]::WriteAllText($configPath, (@{targets=$targets; checkIntervalMs=1000} | ConvertTo-Json -Depth 10))
    $original = (Get-FileHash $configPath).Hash
    $json = & (Join-Path $PSScriptRoot "deploy.ps1") -PayloadRoot $payload -DataDir $root -PayloadSha256 (Get-FileHash $sum).Hash.ToLowerInvariant() -DeploymentId ([guid]::NewGuid().ToString("N")) -MigrateProjectionHealth:($case -like "projection*") -MigrateStartupGrace:($case -ne "preserve" -and $case -notlike "projection*") -ValidateOnly:($case -eq "preview") @catalogArgs
    $r = $json | ConvertFrom-Json
    if ($case -like "harness*") {
        if ($r.binaries.Count -ne 16 -or $r.runtime_catalog_sha256 -cne $catalogArgs.RuntimeCatalogSha256) { throw $json }
        if ($case -eq 'harnessAfterQuit') {
            if ($f9.starts -ne 1 -or $f9.quits -ne 1 -or $f9.taskStops -or !$r.f9.stopped -or !$r.f9.restored) { throw $json }
        } elseif ($case -in @('harness','harnessAbort','harnessRollback','harnessRestoreFail')) {
            if ($f9.starts -ne 1 -or $f9.quits -ne 1 -or !$f9.taskStops -or !$r.f9.stopped) { throw $json }
            if ($case -ne 'harnessRestoreFail' -and (!$r.f9.restored -or $r.f9.pid -ne 20 -or $r.f9.worker_pid -ne 21)) { throw $json }
            if ($r.f9.restored -and ($r.f9.last_heartbeat_ms - $r.f9.first_heartbeat_ms -lt 10000)) { throw $json }
        } elseif ($f9.starts -or $f9.quits -or $f9.taskStops) { throw "unexpected mutation: $case" }
        switch ($case) {
            "harnessPreview" { if ($r.status -ne "VALIDATED" -or $r.published -or !$r.config_proposed -or $r.f9.state -ne 'planned') { throw $json } }
            "harnessBusy" { if ($r.status -ne "FAILED" -or $r.error -notlike "*invocation active*") { throw $json } }
            "harnessRace" { if ($r.failed_phase -ne 'stop_f9' -or $r.error -notlike '*ownership changed*') { throw $json } }
            "harnessProfileChange" { if ($r.failed_phase -ne 'stop_f9' -or $r.error -notlike '*profile changed*') { throw $json } }
            "harnessClaimed" { if ($r.failed_phase -ne 'stop_f9' -or $r.error -notlike '*unfinished batch*') { throw $json } }
            "harnessAfterQuit" { if ($r.status -ne 'FAILED' -or $r.failed_phase -ne 'stop_f9' -or $r.error -notlike '*unfinished batch*') { throw $json } }
            "harnessAbort" { if ($r.status -ne 'FAILED' -or $r.failed_phase -ne 'stop_runtime' -or !$r.final_state.healthy) { throw $json } }
            "harnessRestoreFail" { if ($r.status -ne 'FAILED' -or !$r.published -or $r.rollback_performed -or !$r.f9.restore_error -or $r.failed_phase -ne 'restore_f9') { throw $json } }
            "harnessRollback" { if ($r.status -ne "ROLLED_BACK" -or !$r.rollback_verified -or $r.error -notlike "*version*") { throw $json } }
            "harness" { if ($r.status -ne "SUCCEEDED" -or !$r.published) { throw $json } }
            default { if ($r.status -ne 'FAILED' -or $r.failed_phase -ne 'f9_preflight' -or $r.error -notmatch 'F9|WGC') { throw $json } }
        }
        foreach ($name in @($adapter,"windowsagent-release.json","SHA256SUMS")) {
            $installed = Join-Path $root $name
            if ($case -in @("harness","harnessRestoreFail")) {
                if ((Get-FileHash $installed).Hash -cne (Get-FileHash (Join-Path $payload $name)).Hash) { throw $json }
            } elseif ([IO.File]::ReadAllText($installed) -cne "original") { throw $json }
        }
        continue
    }
    if ($f9.starts -or $f9.quits -or $r.f9.state -ne 'not_attached') { throw $json }
    if ($case -like "evidence*") {
        $recommend = @($r.previous_plan.recommended_changes | Where-Object { $_.id -eq "recorder" })
        $installed = (Get-Content -LiteralPath $configPath -Raw | ConvertFrom-Json).targets | Where-Object { $_.id -eq "recorder" }
        if ($case -eq "evidenceLonger") {
            if ($recommend.Count -or $installed.recovery.startupGraceMs -ne 150000 -or $r.status -ne "SUCCEEDED") { throw $json }
        } else {
            if ($recommend.Count -ne 1 -or $recommend[0].recommended_ms -ne 120000 -or $recommend[0].current_ms -ne 90000) { throw $json }
            if ($case -eq "evidenceRollback") {
                if ($r.status -ne "ROLLED_BACK" -or !$r.rollback_verified -or (Get-FileHash $configPath).Hash -ne $original) { throw $json }
            } elseif ($r.status -ne "SUCCEEDED" -or !$r.config_migrated -or $installed.recovery.startupGraceMs -ne 120000) { throw $json }
        }
        continue
    }
    if ($case -like "projection*") {
        if ($r.projection_probes.Count -ne 1 -or $r.projection_probes[0].url -ne "http://127.0.0.1:8795/healthz") { throw $json }
        if ($case -eq "projection") {
            if ($r.status -ne "SUCCEEDED" -or !$r.config_migrated -or $r.startup_plan.recommended_changes.Count -ne 2) { throw $json }
        } elseif ($r.status -ne "ROLLED_BACK" -or !$r.config_restored -or !$r.rollback_verified -or (Get-FileHash $configPath).Hash -ne $original) { throw $json }
        continue
    }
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
