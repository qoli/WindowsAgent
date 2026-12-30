# Transactionally validates and replaces the installed WindowsAgent binaries.
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string]$PayloadRoot,
    [Parameter(Mandatory = $true)][ValidatePattern('^[0-9a-f]{32}$')][string]$DeploymentId,
    [Parameter(Mandatory = $true)][ValidatePattern('^[0-9a-f]{64}$')][string]$PayloadSha256,
    [string]$DataDir = (Join-Path $env:LOCALAPPDATA "gameGuide\windows-capture-agent"),
    [string]$RuleMigrationId,
    [string]$RulePlanSha256,
    [string]$RuleIndexSha256,
    [switch]$MigrateStartupGrace,
    [switch]$MigrateProjectionHealth,
    [bool]$ValidateOnly = $false,
    [switch]$PreflightOnly,
    [ValidatePattern('^[0-9a-f]{64}$')][string]$RuntimeCatalogSha256,
    [ValidatePattern('^[0-9a-f]{64}$')][string]$F9HelperSha256,
    [ValidateRange(5, 300)][int]$TimeoutSeconds = 45
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"
if ($PreflightOnly) { $ValidateOnly = $true }

$watchdogTaskName = "gameGuide Windows Watchdog"
$watchdogDescription = "gameGuide external process watchdog; no automatic self-recovery"
$expectedNames = @(
    "windows-capture-agent.exe", "windows-wgc-worker.exe", "windows-event-stream.exe",
    "windows-action-osd.exe", "windows-watchdog.exe", "windows-observer.exe",
    "windows-observation-script-runner.exe", "windows-observation-job.exe",
    "windows-evidence-recorder.exe", "windows-visual-log.exe", "windows-event-web.exe",
    "windows-sftp.exe", "windows-rule-install.exe"
)

function Complete-InstalledBinaryMapping {
    param([Parameter(Mandatory = $true)][hashtable]$Destinations)
    foreach ($name in @("windows-capture-agent.exe", "windows-event-stream.exe", "windows-watchdog.exe")) {
        if (-not $Destinations.ContainsKey($name) -or -not $Destinations[$name]) {
            throw "installed Watchdog tasks do not identify required binary: $name"
        }
    }
    $binDir = Split-Path -Parent $Destinations["windows-capture-agent.exe"]
    foreach ($name in @("windows-wgc-worker.exe", "windows-observer.exe", "windows-observation-script-runner.exe", "windows-observation-job.exe", "windows-rule-install.exe")) {
        if ($Destinations.ContainsKey($name)) { throw "Watchdog target unexpectedly owns internal binary: $name" }
        $Destinations[$name] = Join-Path $binDir $name
    }
    # A configured task selects the installed path for each optional target.
    foreach ($name in @("windows-action-osd.exe", "windows-evidence-recorder.exe", "windows-visual-log.exe", "windows-event-web.exe", "windows-sftp.exe")) {
        if (-not $Destinations.ContainsKey($name)) { $Destinations[$name] = Join-Path $binDir $name }
    }
    if ((($Destinations.Keys | Sort-Object) -join "`n") -cne (($expectedNames | Sort-Object) -join "`n")) {
        throw "installed Watchdog tasks do not map the complete binary set"
    }
}

function Get-Sha256 {
    param([Parameter(Mandatory = $true)][string]$Path)
    return (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant()
}

function Wait-PathStopped {
    param([Parameter(Mandatory = $true)][string]$ExecutablePath)
    $deadline = [DateTime]::UtcNow.AddSeconds($TimeoutSeconds)
    do {
        $running = @(Get-Process -ErrorAction SilentlyContinue |
            Where-Object { $_.Path -eq $ExecutablePath })
        if ($running.Count -eq 0) { return }
        Start-Sleep -Milliseconds 200
    } while ([DateTime]::UtcNow -lt $deadline)
    throw "process did not stop before binary update: $ExecutablePath"
}

function Copy-VerifiedBinary {
    param(
        [Parameter(Mandatory = $true)][string]$Source,
        [Parameter(Mandatory = $true)][string]$Destination,
        [Parameter(Mandatory = $true)][string]$ExpectedSha256,
        [Parameter(Mandatory = $true)][string]$Operation
    )
    $deadline = [DateTime]::UtcNow.AddSeconds($TimeoutSeconds)
    $lastError = $null
    do {
        try {
            Copy-Item -LiteralPath $Source -Destination $Destination -Force
            if ((Get-Sha256 -Path $Destination) -cne $ExpectedSha256) {
                throw "$Operation hash mismatch: $Destination"
            }
            return
        } catch {
            $lastError = $_.Exception.Message
        }
        Start-Sleep -Milliseconds 200
    } while ([DateTime]::UtcNow -lt $deadline)
    throw "$Operation did not complete before binary file-release deadline: $Destination`: $lastError"
}

function Get-TaskSnapshot {
    param(
        [Parameter(Mandatory = $true)][string]$TaskName,
        [Parameter(Mandatory = $true)][string]$ExpectedDescription,
        [string]$OwnershipLabel = "Scheduled Task"
    )
    if ($TaskName -match '[\\/*?\[\]]') { throw "Expected exact root Scheduled Task name: $TaskName" }
    $task = Get-ScheduledTask -TaskName $TaskName -TaskPath '\' -ErrorAction Stop
    if ([string]$task.Description -cne $ExpectedDescription -or @($task.Actions).Count -ne 1) {
        if ($OwnershipLabel -ceq "target Scheduled Task") {
            throw "target Scheduled Task ownership mismatch: $TaskName"
        }
        throw "$OwnershipLabel ownership mismatch: $TaskName"
    }
    if ([int]$task.Settings.RestartCount -ne 0 -or
        ($TaskName -ine $watchdogTaskName -and @($task.Triggers | Where-Object { $null -ne $_ }).Count -ne 0)) {
        throw "Competing startup owner for $TaskName. Review repair-windows-watchdog-startup.ps1 before deployment."
    }
    $info = Get-ScheduledTaskInfo -TaskName $TaskName -TaskPath '\' -ErrorAction Stop
    return [ordered]@{
        name = $TaskName
        description = [string]$task.Description
        execute = [string]$task.Actions[0].Execute
        arguments = [string]$task.Actions[0].Arguments
        state = $task.State.ToString()
        last_task_result = [long]$info.LastTaskResult
        last_run_time = $info.LastRunTime.ToUniversalTime().ToString("o")
        action_preserved = $true
    }
}

function Test-TaskActionPreserved {
    param([Parameter(Mandatory = $true)]$Before, [Parameter(Mandatory = $true)]$After)
    return (
        [string]$After.description -ceq [string]$Before.description -and
        [string]$After.execute -ceq [string]$Before.execute -and
        [string]$After.arguments -ceq [string]$Before.arguments
    )
}

function Get-TargetState {
    param([Parameter(Mandatory = $true)]$target)
    $observedAbsent = $false
    $processProbes = @()
    $httpProbes = @()
    $lastError = $null
    $healthy = $true
    foreach ($probe in @($target.probes)) {
        switch ([string]$probe.type) {
            "process" {
                $entry = [ordered]@{
                    executable_path = [string]$probe.executablePath
                    require_interactive_session = [bool]$probe.requireInteractiveSession
                    process_count = 0
                    process_id = $null
                    session_id = $null
                    healthy = $false
                    error = $null
                }
                try {
                    $matches = @(Get-Process -ErrorAction Stop |
                        Where-Object { $_.Path -eq [string]$probe.executablePath })
                    $entry.process_count = $matches.Count
                    $observedAbsent = $matches.Count -eq 0
                    if ($matches.Count -gt 0) {
                        $entry.process_id = [long]$matches[0].Id
                        $entry.session_id = [int]$matches[0].SessionId
                    }
                    $entry.healthy = ($matches.Count -eq 1 -and
                        (-not [bool]$probe.requireInteractiveSession -or $matches[0].SessionId -ne 0))
                    if (-not $entry.healthy) {
                        $entry.error = "expected exactly one matching process in the required session"
                    }
                } catch {
                    $entry.error = $_.Exception.Message
                }
                if (-not $entry.healthy) {
                    $healthy = $false
                    $lastError = [string]$entry.error
                }
                $processProbes += [pscustomobject]$entry
            }
            "http-json" {
                $entry = [ordered]@{
                    url = [string]$probe.url
                    expected_status_code = [int]$probe.expectedStatusCode
                    expected_json_status = [string]$probe.expectedJSONStatus
                    status_code = $null
                    json_status = $null
                    healthy = $false
                    error = $null
                }
                try {
                    $response = Invoke-WebRequest -Uri ([string]$probe.url) -UseBasicParsing `
                        -TimeoutSec ([Math]::Max(1, [Math]::Ceiling([uint64]$probe.timeoutMs / 1000)))
                    $entry.status_code = [int]$response.StatusCode
                    $body = $response.Content | ConvertFrom-Json -ErrorAction Stop
                    $entry.json_status = [string]$body.status
                    $entry.healthy = ($entry.status_code -eq $entry.expected_status_code -and
                        $entry.json_status -ceq $entry.expected_json_status)
                    if (-not $entry.healthy) {
                        $entry.error = "HTTP status or JSON status did not match the configured probe"
                    }
                } catch {
                    $responseProperty = $_.Exception.PSObject.Properties["Response"]
                    if ($null -ne $responseProperty -and $null -ne $responseProperty.Value) {
                        $entry.status_code = [int]$responseProperty.Value.StatusCode
                    }
                    $entry.error = $_.Exception.Message
                }
                if (-not $entry.healthy) {
                    $healthy = $false
                    $lastError = [string]$entry.error
                }
                $httpProbes += [pscustomobject]$entry
            }
            default { throw "unsupported installed Watchdog probe type: $($probe.type)" }
        }
    }
    $stopped = $false
    if ($observedAbsent -and $target.id -ceq 'windows-intent') {
        $beat = Read-F9Json (Join-Path $env:LOCALAPPDATA 'WindowsIntent\F9\status.json') 8192
        $stopped = $beat.registration -ceq 'stopped'
        if ($stopped) { $lastError = $null }
    }
    return [ordered]@{
        id = [string]$target.id
        state = $(if ($stopped) { "STOPPED" } elseif ($healthy) { "HEALTHY" } else { "UNHEALTHY" })
        process_probes = @($processProbes)
        http_probes = @($httpProbes)
        last_error = $lastError
    }
}

function Get-RuntimeState {
    param(
        [Parameter(Mandatory = $true)][object[]]$Targets,
        [Parameter(Mandatory = $true)][string]$WatchdogPath,
        [Parameter(Mandatory = $true)][hashtable]$TargetTaskNames
    )
    $watchdogProcesses = @(Get-Process -ErrorAction SilentlyContinue |
        Where-Object { $_.Path -eq $WatchdogPath })
    $watchdogHealthy = ($watchdogProcesses.Count -eq 1 -and $watchdogProcesses[0].SessionId -ne 0)
    $watchdogTask = Get-TaskSnapshot -TaskName $watchdogTaskName -ExpectedDescription $watchdogDescription
    $targetResults = @()
    $allHealthy = $watchdogHealthy
    foreach ($target in $Targets) {
        $targetResult = Get-TargetState -Target $target
        $taskSnapshot = Get-TaskSnapshot -TaskName $TargetTaskNames[[string]$target.id] `
            -ExpectedDescription ([string]$target.recovery.expectedTaskDescription)
        $targetResult["task"] = [pscustomobject]$taskSnapshot
        $targetResults += [pscustomobject]$targetResult
        if ([string]$targetResult.state -cnotin @("HEALTHY","STOPPED")) { $allHealthy = $false }
    }
    return [ordered]@{
        healthy = $allHealthy
        watchdog = [ordered]@{
            state = $(if ($watchdogHealthy) { "HEALTHY" } else { "UNHEALTHY" })
            executable_path = $WatchdogPath
            process_count = $watchdogProcesses.Count
            process_id = $(if ($watchdogProcesses.Count -gt 0) { [long]$watchdogProcesses[0].Id } else { $null })
            session_id = $(if ($watchdogProcesses.Count -gt 0) { [int]$watchdogProcesses[0].SessionId } else { $null })
            task = [pscustomobject]$watchdogTask
            last_error = $(if ($watchdogHealthy) { $null } else { "expected one interactive watchdog process" })
        }
        targets = @($targetResults)
    }
}

function Add-ProjectionHealthProbes {
    param($Config, [hashtable]$Tasks)
    $ports = @{"windows-action-osd.exe" = 8794; "windows-event-web.exe" = 8795}
    foreach ($target in $Config.targets) {
        $task = $Tasks[$target.recovery.scheduledTaskName]
        $name = [IO.Path]::GetFileName($task.execute)
        if (-not $ports.ContainsKey($name)) { continue }
        $address = "127.0.0.1:" + $ports[$name]
        if ($task.arguments -match '(?:^|\s)--health-listen') {
            if ($task.arguments -notmatch '(?:^|\s)--health-listen(?:\s+|=)"?(127\.0\.0\.1:[0-9]{1,5})"?(?:\s|$)') {
                throw "unrecognized projection health argument: $name"
            }
            $address = $Matches[1]
        }
        $url = "http://$address/healthz"
        $probes = @($target.probes | Where-Object { $_.type -ceq "http-json" })
        if (@($probes | Where-Object { $_.url -ceq $url }).Count) { continue }
        $target.probes = @($target.probes) + @([pscustomobject]@{
            type="http-json"; url=$url; timeoutMs=1500; expectedStatusCode=200; expectedJsonStatus="ok"
        })
        [pscustomobject]@{id=$target.id; url=$url}
    }
}

function Get-StartupPlan {
    param($Config, [hashtable]$Tasks, [int]$MinimumSeconds)
    # Budget conservatively for both serial and independent task recovery.
    # Include a full cold start. Include a complete probe pass at each level.
    $recommended = @{
        "windows-capture-agent.exe" = 125000
        "windows-event-stream.exe" = 30000
        "windows-evidence-recorder.exe" = 120000
    }
    $changes = @()
    $passMs = [long]$Config.checkIntervalMs
    $serialMs = 0L
    $pending = @{}
    foreach ($target in $Config.targets) {
        $pending[$target.id] = $target
        $name = [IO.Path]::GetFileName($Tasks[$target.recovery.scheduledTaskName].execute)
        $grace = [long]$target.recovery.startupGraceMs
        if ($recommended.ContainsKey($name) -and $grace -lt $recommended[$name]) {
            $changes += [pscustomobject]@{ id = $target.id; current_ms = $grace; recommended_ms = $recommended[$name] }
        }
        $serialMs += [long]$target.recovery.actionTimeoutMs
        foreach ($probe in $target.probes) {
            if ($probe.type -ceq "http-json") { $passMs += [long]$probe.timeoutMs }
        }
    }
    $ready = @{}
    $longestMs = 0L
    while ($pending.Count) {
        $before = $pending.Count
        foreach ($id in @($pending.Keys)) {
            $target = $pending[$id]
            $upstreamMs = 0L
            foreach ($dep in $target.startAfterHealthy) {
                if (-not $ready.ContainsKey($dep)) { $upstreamMs = -1L; break }
                $upstreamMs = [Math]::Max($upstreamMs, $ready[$dep])
            }
            if ($upstreamMs -lt 0) { continue }
            $ready[$id] = $upstreamMs + [long]$target.recovery.startupGraceMs + $passMs
            $longestMs = [Math]::Max($longestMs, $ready[$id])
            $pending.Remove($id)
        }
        if ($pending.Count -eq $before) { throw "invalid Watchdog startup dependencies" }
    }
    return [ordered]@{
        recommended_changes = $changes
        critical_path_ms = $longestMs
        serial_actions_ms = $serialMs
        probe_pass_ms = $passMs
        wait_seconds = [Math]::Max([double]$MinimumSeconds, [Math]::Ceiling(($longestMs + $serialMs + $passMs) / 1000))
    }
}

function Assert-WatchdogConfig {
    param([string]$Executable, [string]$ConfigFile)
    $check = Start-Process -FilePath $Executable -ArgumentList @("--validate-only", "--config", ('"' + $ConfigFile + '"')) -PassThru -Wait
    if ($check.ExitCode -ne 0) { throw "candidate Watchdog rejected configuration (exit $($check.ExitCode))" }
}

function Read-WatchdogStatus {
    param([string]$Path)
    # Do not prevent the watchdog from atomically replacing its status file.
    $file = [IO.File]::Open($Path, 'Open', 'Read', [IO.FileShare]::ReadWrite -bor [IO.FileShare]::Delete)
    try {
        $reader = [IO.StreamReader]::new($file, [Text.Encoding]::UTF8)
        try { return ($reader.ReadToEnd() | ConvertFrom-Json -ErrorAction Stop) }
        finally { $reader.Dispose() }
    } finally { $file.Dispose() }
}

function Test-WatchdogReady {
    param($Snapshot, [string[]]$TargetIds, [int]$ProcessId, [datetime]$StartedAfter, [long]$ProbePassMs)
    if ($Snapshot.schemaVersion -ne 1) { throw "unsupported Watchdog status schema" }
    $owner = $Snapshot.watchdog
    if ($owner.pid -ne $ProcessId -or [DateTimeOffset]$owner.startedAt -lt $StartedAfter) { return $false }
    if ($owner.state -ceq "OBSERVING") { return $false }
    if ($owner.state -cne "IDLE" -or [DateTimeOffset]$owner.lastCycleStartedAt -lt [DateTimeOffset]$owner.startedAt -or
        [DateTimeOffset]$owner.lastCycleCompletedAt -lt [DateTimeOffset]$owner.lastCycleStartedAt) {
        throw "invalid Watchdog cycle"
    }
    $age = ([DateTimeOffset]::UtcNow - [DateTimeOffset]$owner.lastCycleCompletedAt).TotalMilliseconds
    if ($age -lt 0 -or $age -gt 3 * $ProbePassMs + 2000) { return $false }
    if ((@($Snapshot.targets.id | Sort-Object) -join ",") -cne (@($TargetIds | Sort-Object) -join ",")) {
        throw "Watchdog status does not match installed targets"
    }
    $ready = $true
    foreach ($target in $Snapshot.targets) {
        if ($target.state -ceq "HEALTHY" -or ($target.id -ceq "windows-intent" -and $target.state -ceq "STOPPED")) {
            if ([DateTimeOffset]$target.lastObservedAt -lt [DateTimeOffset]$owner.lastCycleStartedAt -or
                [DateTimeOffset]$target.lastObservedAt -gt [DateTimeOffset]$owner.lastCycleCompletedAt) { throw "target observation outside completed cycle" }
            continue
        }
        if ($target.state -cnotin @("PENDING","BLOCKED","STARTUP_GRACE","BACKOFF","RECOVERING","UNHEALTHY","CIRCUIT_OPEN")) {
            throw "Watchdog target $($target.id) entered $($target.state): $($target.detail)"
        }
        # An open circuit inhibits further restarts. An already running
        # process can still finish initialization before the deadline.
        $ready = $false
    }
    return $ready
}

function Start-VerifiedRuntime {
    param($Plan, $Evidence)
    $startedAfter = [DateTime]::UtcNow
    $timer = [Diagnostics.Stopwatch]::StartNew()
    Start-ScheduledTask -TaskName $watchdogTaskName -ErrorAction Stop
    $owner = $null
    do {
        if ($null -eq $owner) {
            $found = @(Get-Process -Name ([IO.Path]::GetFileNameWithoutExtension($watchdogPath)) -ErrorAction SilentlyContinue |
                Where-Object { $_.Path -eq $watchdogPath })
            if ($found.Count -gt 1) { throw "ambiguous Watchdog process identity" }
            if ($found.Count -eq 1) {
                $owner = $found[0]
                if ($owner.SessionId -eq 0 -or $owner.StartTime.ToUniversalTime() -lt $startedAfter) {
                    throw "expected a new interactive Watchdog process"
                }
                $Evidence.process_id = $owner.Id
            }
        }
        if ($null -ne $owner) {
            if ($owner.HasExited) { throw "Watchdog exited during startup" }
            if (Test-Path -LiteralPath $statusPath -PathType Leaf) {
                $snapshot = Read-WatchdogStatus $statusPath
                $Evidence.last_status = $snapshot
                $ready = Test-WatchdogReady $snapshot $targetTaskNames.Keys $owner.Id $owner.StartTime.ToUniversalTime() $Plan.probe_pass_ms
                if ($snapshot.watchdog.pid -eq $owner.Id -and $snapshot.watchdog.state -ceq "IDLE" -and
                    [DateTimeOffset]$snapshot.watchdog.startedAt -ge $startedAfter) {
                    $Evidence.completed_cycle = $snapshot
                    foreach ($target in $snapshot.targets) {
                        if ($target.state -ceq "CIRCUIT_OPEN") { $Evidence.circuit_open[$target.id] = $target }
                    }
                }
                if ($ready) {
                    $state = Get-RuntimeState -Targets $targets -WatchdogPath $watchdogPath -TargetTaskNames $targetTaskNames
                    $Evidence.verification = $state
                    if ($owner.HasExited -or $state.watchdog.process_id -ne $owner.Id) { throw "Watchdog changed during verification" }
                    [void](Assert-TaskActionsPreserved -Before $targetTaskSnapshots -State $state)
                    return $state
                }
            }
        }
        Start-Sleep -Milliseconds 250
    } while ($timer.Elapsed.TotalSeconds -lt $Plan.wait_seconds)
    throw "Watchdog readiness timed out after $($Plan.wait_seconds)s; inspect startup evidence"
}

function New-StartupEvidence {
    return [ordered]@{process_id=$null; last_status=$null; completed_cycle=$null; circuit_open=@{}; verification=$null}
}

function Assert-TaskActionsPreserved {
    param([Parameter(Mandatory = $true)][hashtable]$Before, [Parameter(Mandatory = $true)]$State)
    $preserved = $true
    $allTasks = @($State.watchdog.task) + @($State.targets | ForEach-Object { $_.task })
    foreach ($task in $allTasks) {
        $task.action_preserved = Test-TaskActionPreserved -Before $Before[[string]$task.name] -After $task
        if (-not $task.action_preserved) { $preserved = $false }
    }
    if (-not $preserved) { throw "binary deployment changed Scheduled Task configuration" }
    return $true
}

function Write-Receipt {
    param(
        [Parameter(Mandatory = $true)]$Receipt,
        [Parameter(Mandatory = $true)][string]$StageRoot,
        [string]$PersistentPath
    )
    $json = $Receipt | ConvertTo-Json -Depth 30
    $stagePath = Join-Path $StageRoot "deployment-receipt.json"
    [IO.File]::WriteAllText($stagePath + ".tmp", $json + "`n", [Text.UTF8Encoding]::new($false))
    Move-Item -LiteralPath ($stagePath + ".tmp") -Destination $stagePath -Force
    if (-not [string]::IsNullOrWhiteSpace($PersistentPath)) {
        New-Item -ItemType Directory -Path (Split-Path -Parent $PersistentPath) -Force | Out-Null
        [IO.File]::WriteAllText($PersistentPath + ".tmp", $json + "`n", [Text.UTF8Encoding]::new($false))
        Move-Item -LiteralPath ($PersistentPath + ".tmp") -Destination $PersistentPath -Force
    }
    return ($Receipt | ConvertTo-Json -Depth 30 -Compress)
}

$payload = [IO.Path]::GetFullPath($PayloadRoot)
$root = [IO.Path]::GetFullPath($DataDir)
$persistentReceipt = if ($ValidateOnly) {
    $null
} else {
    Join-Path $root ("deployments\binaries\receipts\" + $DeploymentId + ".json")
}
$receipt = [ordered]@{
    schema_version = 1
    deployment_id = $DeploymentId
    payload_sha256 = $PayloadSha256
    runtime_catalog_sha256 = $RuntimeCatalogSha256
    started_at = [DateTime]::UtcNow.ToString("o")
    completed_at = $null
    status = "FAILED"
    phase = "initialize"
    rule_migration_id = $RuleMigrationId
    rules_verified = $false
    failed_phase = $null
    validated_only = $ValidateOnly
    published = $false
    rollback_performed = $false
    rollback_verified = $false
    task_actions_preserved = $false
    transaction_path = $null
    backup_path = $null
    staging_retained = $true
    staging_cleanup = "caller_on_success"
    transaction_retention = "retained"
    binaries = @()
    preflight = $null
    f9 = $null
    startup_plan = $null
    previous_plan = $null
    startup = New-StartupEvidence
    rollback_startup = New-StartupEvidence
    projection_probes = @()
    config_proposed = $false
    config_migrated = $false
    config_restored = $false
    final_state = $null
    error = $null
    rollback_error = $null
    failed_snapshot_errors = @()
    remote_receipt = $persistentReceipt
}

$targets = @()
$targetTaskNames = @{}
$targetTaskSnapshots = @{}
$destinations = @{}
$hashes = @{}
$previousHashes = @{}
$watchdogPath = $null
$transactionRoot = $null
$backupRoot = $null
$failedRoot = $null
$mutationStarted = $false
$runtimeStopped = $false
$legacyMoved = $false
$rulesSwitched = $false
$f9Plan = $null
$wgcUpdate = $null
$exitCode = 0

try {
    $receipt.phase = "payload_validation"
    $helper = Join-Path $PSScriptRoot 'windows-intent-deployment.ps1'
    if (($RuntimeCatalogSha256 -or $F9HelperSha256) -and (Get-Sha256 $helper) -cne $F9HelperSha256) {
        throw 'Unexpected F9 deployment helper'
    }
    . $helper
    if (-not (Test-Path -LiteralPath $payload -PathType Container)) { throw "payload root is missing" }
    if ($root -ceq [IO.Path]::GetPathRoot($root) -or -not (Test-Path -LiteralPath $root -PathType Container)) {
        throw "installed data directory must be an existing bounded directory"
    }
    if (((Get-Item -LiteralPath $root).Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0) {
        throw "installed data directory must not be a reparse point"
    }
    $sumPath = Join-Path $payload "SHA256SUMS"
    $configPath = Join-Path $root "watchdog\config.json"
    if (-not (Test-Path -LiteralPath $sumPath -PathType Leaf)) { throw "SHA256SUMS is missing" }
    if ((Get-Sha256 -Path $sumPath) -cne $PayloadSha256) { throw "SHA256SUMS payload identity mismatch" }
    if (-not (Test-Path -LiteralPath $configPath -PathType Leaf)) { throw "installed Watchdog config is missing" }

    foreach ($line in Get-Content -LiteralPath $sumPath) {
        if ($line -notmatch '^([0-9a-f]{64})  ([A-Za-z0-9.-]+\.exe)$') { throw "invalid SHA256SUMS line: $line" }
        if ($hashes.ContainsKey($Matches[2])) { throw "duplicate SHA256SUMS binary: $($Matches[2])" }
        $hashes[$Matches[2]] = $Matches[1]
    }
    # Existing coordinated migrations supply the thirteen managed programs.
    # The Harness also binds the independent adapter and installed metadata.
    $adapterName = "windows-tailscale-adapter.exe"
    $catalogName = "windowsagent-release.json"
    $extra = @()
    $payloadNames = $expectedNames
    if ($RuntimeCatalogSha256) {
        $payloadNames += $adapterName
        $catalogPath = Join-Path $payload $catalogName
        if ((Get-Sha256 $catalogPath) -cne $RuntimeCatalogSha256) { throw "runtime catalog digest mismatch" }
        $catalog = Get-Content -LiteralPath $catalogPath -Raw -Encoding UTF8 | ConvertFrom-Json
        if ($catalog.schemaVersion -ne 1 -or $catalog.target -cne "windows-amd64" -or
            $catalog.version -cnotmatch '^git-[0-9a-f]{40}(-dirty)?$' -or
            ((@($catalog.artifacts.name) | Sort-Object) -join "`n") -cne (($payloadNames | Sort-Object) -join "`n")) {
            throw "invalid runtime catalog"
        }
        foreach ($member in $catalog.artifacts) {
            if ($hashes[$member.name] -cne $member.sha256) { throw "catalog and SHA256SUMS disagree" }
        }
        $extra = @($adapterName, $catalogName, "SHA256SUMS")
    }
    if ((($hashes.Keys | Sort-Object) -join "`n") -cne (($payloadNames | Sort-Object) -join "`n")) {
        throw "payload must contain exactly the thirteen deployed binaries plus the adapter for a full Harness build"
    }
    foreach ($name in $payloadNames) {
        $source = Join-Path $payload $name
        if (-not (Test-Path -LiteralPath $source -PathType Leaf)) { throw "payload binary is missing: $name" }
        if ((Get-Sha256 -Path $source) -cne $hashes[$name]) { throw "payload hash mismatch: $name" }
    }

    $rulesDir = Join-Path $root "Rules"
    $activeRules = Join-Path $rulesDir "active.json"
    if ($RuleMigrationId -or $RulePlanSha256 -or $RuleIndexSha256) {
        if ($RuleMigrationId -cnotmatch '^[a-f0-9]{32}$' -or $RulePlanSha256 -cnotmatch '^[a-f0-9]{64}$' -or $RuleIndexSha256 -cnotmatch '^[a-f0-9]{64}$') {
            throw "Rule migration requires an ID and both reviewed digests"
        }
        $migrationDir = Join-Path $root ("RuleDeployments\migrations\" + $RuleMigrationId)
        $legacyRules = Join-Path $migrationDir "previous"
        $preparedRules = Join-Path $migrationDir "next"
        $migrationInstaller = Join-Path $root ("RuleDeployments\staging\" + $RuleMigrationId + "\windows-rule-install.exe")
        if ((Test-Path $activeRules) -or (Test-Path $legacyRules)) { throw "Rule migration already started" }
        if ((Get-Sha256 $migrationInstaller) -cne $hashes["windows-rule-install.exe"]) { throw "migration installer differs from binary payload" }
        $checkMigration = & $migrationInstaller --operation check-migration --transaction $RuleMigrationId --sha256 $RulePlanSha256
        if ($LASTEXITCODE -ne 0) { throw "Rule migration preflight failed: $checkMigration" }
        if (($checkMigration | ConvertFrom-Json).indexSha256 -cne $RuleIndexSha256) { throw "prepared Rule index changed" }
    } elseif ((Test-Path -LiteralPath $rulesDir -PathType Container) -and !(Test-Path -LiteralPath $activeRules -PathType Leaf) -and @(Get-ChildItem -LiteralPath $rulesDir -Force).Count) {
        throw "prepare the v7 Rule migration before updating this installation"
    }

    $receipt.phase = "installed_mapping"
    $watchdogSnapshot = Get-TaskSnapshot -TaskName $watchdogTaskName -ExpectedDescription $watchdogDescription
    $watchdogPath = [IO.Path]::GetFullPath($watchdogSnapshot.execute)
    $destinations["windows-watchdog.exe"] = $watchdogPath
    $targetTaskSnapshots[$watchdogTaskName] = $watchdogSnapshot
    $statusPath = Join-Path $root "watchdog\status.json"
    $expectedArgs = '--config "' + $configPath + '" --status-file "' + $statusPath + '" --log-file "'
    if ($watchdogSnapshot.arguments -notmatch ('^' + [regex]::Escape($expectedArgs) + '[^"]+"$')) {
        throw "Watchdog task must use the installed configuration and status file"
    }
    $candidateWatchdog = Join-Path $payload "windows-watchdog.exe"
    $configHash = Get-Sha256 $configPath
    Assert-WatchdogConfig $candidateWatchdog $configPath
    $config = Get-Content -LiteralPath $configPath -Raw -Encoding UTF8 | ConvertFrom-Json -ErrorAction Stop
    $targets = @($config.targets)
    if ($targets.Count -eq 0) { throw "installed Watchdog config has no targets" }

    foreach ($target in $targets) {
        $targetID = [string]$target.id
        $taskName = [string]$target.recovery.scheduledTaskName
        if ($targetTaskNames.ContainsKey($targetID)) { throw "duplicate Watchdog target id: $targetID" }
        if ($targetTaskSnapshots.ContainsKey($taskName)) { throw "duplicate Watchdog target Scheduled Task: $taskName" }
        $snapshot = Get-TaskSnapshot -TaskName $taskName `
            -ExpectedDescription ([string]$target.recovery.expectedTaskDescription) `
            -OwnershipLabel "target Scheduled Task"
        $execute = [IO.Path]::GetFullPath($snapshot.execute)
        $name = [IO.Path]::GetFileName($execute)
        if ($destinations.ContainsKey($name)) { throw "duplicate installed executable: $name" }
        if ($targetID -ceq 'windows-intent') {
            # Independent companion. Retain task identity and cycle accounting,
            # but never copy its executable or force-stop its worker.
            if ($taskName -cne 'gameGuide Windows Intent' -or $snapshot.arguments -or
                $snapshot.description -cne 'gameGuide interactive Windows Intent F9' -or
                $execute -ine (Join-Path $env:LOCALAPPDATA 'WindowsIntent\windows-intent.exe') -or
                $target.probes.Count -ne 1 -or $target.probes[0].executablePath -ine $execute -or
                !$target.probes[0].requireInteractiveSession -or $target.stopGuard.directory -cne 'F9' -or
                $target.stopGuard.field -cne 'registration' -or $target.stopGuard.value -cne 'stopped') {
                throw 'Invalid managed F9 task or stop guard'
            }
        } else {
            $destinations[$name] = $execute
        }
        $targetTaskNames[$targetID] = $taskName
        $targetTaskSnapshots[$taskName] = $snapshot
    }

    Complete-InstalledBinaryMapping -Destinations $destinations
    if ($RuntimeCatalogSha256) {
        $binDir = Split-Path -Parent $destinations["windows-capture-agent.exe"]
        foreach ($name in $extra) { $destinations[$name] = Join-Path $binDir $name }
        $hashes[$catalogName] = $RuntimeCatalogSha256
        $hashes["SHA256SUMS"] = $PayloadSha256
    }

    $receipt.previous_plan = Get-StartupPlan $config $targetTaskSnapshots $TimeoutSeconds
    $receipt.startup_plan = $receipt.previous_plan
    $changes = $receipt.previous_plan.recommended_changes
    $migrate = $MigrateStartupGrace -and $changes.Count -gt 0
    $previousTargets = $targets
    if ($MigrateProjectionHealth) {
        # Keep preflight and rollback bound to the original endpoints.
        $previousTargets = @((Get-Content -LiteralPath $configPath -Raw -Encoding UTF8 | ConvertFrom-Json).targets)
        $receipt.projection_probes = @(Add-ProjectionHealthProbes $config $targetTaskSnapshots)
        $migrate = $migrate -or $receipt.projection_probes.Count -gt 0
    }
    if ($migrate) {
        if (((Get-Item -LiteralPath $configPath).Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0) {
            throw "cannot migrate a linked Watchdog configuration"
        }
        foreach ($change in $changes) {
            if (-not $MigrateStartupGrace) { break }
            $target = $targets | Where-Object { $_.id -ceq $change.id }
            $target.recovery.startupGraceMs = $change.recommended_ms
        }
        $proposal = Join-Path $payload "proposed-watchdog-config.json"
        [IO.File]::WriteAllText($proposal, ($config | ConvertTo-Json -Depth 30), [Text.UTF8Encoding]::new($false))
        Assert-WatchdogConfig $candidateWatchdog $proposal
        $proposalHash = Get-Sha256 $proposal
        $receipt.config_proposed = $true
        $receipt.startup_plan = Get-StartupPlan $config $targetTaskSnapshots $TimeoutSeconds
    }

    $binaryReceipt = @()
    $rootPrefix = $root.TrimEnd([IO.Path]::DirectorySeparatorChar) + [IO.Path]::DirectorySeparatorChar
    foreach ($name in ($expectedNames + $extra)) {
        $destination = [IO.Path]::GetFullPath([string]$destinations[$name])
        if (-not $destination.StartsWith($rootPrefix, [StringComparison]::OrdinalIgnoreCase)) {
            throw "installed binary escaped the bounded data directory: $destination"
        }
        if (Test-Path -LiteralPath $destination -PathType Leaf) {
            if (((Get-Item -LiteralPath $destination).Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0) {
                throw "installed binary must not be a reparse point: $destination"
            }
            $previousHashes[$name] = Get-Sha256 -Path $destination
        } elseif (($name -ceq "windows-rule-install.exe" -or $name -cin $extra) -and !(Test-Path -LiteralPath $destination)) {
            $previousHashes[$name] = $null
        } else {
            throw "installed binary is missing: $destination"
        }
        $binaryReceipt += [pscustomobject][ordered]@{
            name = $name
            path = $destination
            previous_sha256 = $previousHashes[$name]
            payload_sha256 = $hashes[$name]
            final_sha256 = $previousHashes[$name]
            restored = $false
        }
    }
    if ($RuntimeCatalogSha256) {
        # Keep a live, unchanged Tailscale session. Disconnect is a separate
        # operator decision, never an implicit part of deployment or rollback.
        if ($previousHashes[$adapterName] -ceq $hashes[$adapterName]) {
            $extra = @($extra | Where-Object { $_ -cne $adapterName })
        } elseif (@(Get-Process -Name windows-tailscale-adapter -ErrorAction SilentlyContinue |
                Where-Object { $_.Path -ieq $destinations[$adapterName] }).Count) {
            throw "Disconnect Tailscale explicitly before changing its adapter"
        }
        $expectedNames += $extra
    }
    $receipt.binaries = @($binaryReceipt)
    $receipt.phase = "preflight"
    $preflight = Get-RuntimeState -Targets $previousTargets -WatchdogPath $watchdogPath -TargetTaskNames $targetTaskNames
    [void](Assert-TaskActionsPreserved -Before $targetTaskSnapshots -State $preflight)
    $receipt.preflight = $preflight
    $receipt.task_actions_preserved = $true
    if (-not $preflight.healthy) {
        $unhealthy = @($preflight.targets | Where-Object { $_.state -cne "HEALTHY" } | ForEach-Object { $_.id })
        if ($preflight.watchdog.state -cne "HEALTHY") { $unhealthy += "watchdog" }
        if (Test-Path -LiteralPath $statusPath -PathType Leaf) {
            $snapshot = Read-WatchdogStatus $statusPath
            if ($snapshot.watchdog.pid -eq $preflight.watchdog.process_id) {
                $receipt.preflight_status = $snapshot
            }
        }
        throw "installed runtime is unhealthy before deployment: $($unhealthy -join ', '); inspect receipt preflight details"
    }

    $receipt.phase = "f9_preflight"
    if (!$ValidateOnly) { $wgcUpdate = Enter-WgcUpdate }
    $f9Plan = New-F9DeploymentPlan $destinations["windows-capture-agent.exe"] $destinations["windows-wgc-worker.exe"]
    $receipt.f9 = $f9Plan.Report
    if ($targetTaskNames.ContainsKey('windows-intent') -and !$f9Plan.Owner -and
        @($preflight.targets | Where-Object { $_.id -ceq 'windows-intent' -and $_.state -cne 'STOPPED' }).Count) {
        throw 'Managed F9 is running without verified worker ownership'
    }
    if ($ValidateOnly) {
        $receipt.status = "VALIDATED"
        $receipt.phase = "complete"
        $receipt.final_state = $preflight
    } else {
        $receipt.phase = "backup"
        $transactionRoot = Join-Path $root ("deployments\binaries\transactions\" + $DeploymentId)
        $backupRoot = Join-Path $transactionRoot "backup"
        $failedRoot = Join-Path $transactionRoot "failed"
        if (Test-Path -LiteralPath $transactionRoot) { throw "binary deployment transaction already exists: $transactionRoot" }
        New-Item -ItemType Directory -Path $backupRoot -Force | Out-Null
        $receipt.transaction_path = $transactionRoot
        $receipt.backup_path = $backupRoot
        foreach ($name in $expectedNames) {
            if ($null -eq $previousHashes[$name]) { continue }
            $backup = Join-Path $backupRoot $name
            Copy-Item -LiteralPath $destinations[$name] -Destination $backup
            if ((Get-Sha256 -Path $backup) -cne $previousHashes[$name]) { throw "backup hash mismatch: $name" }
        }

        if ((Get-Sha256 $configPath) -cne $configHash) { throw "Watchdog configuration changed during preflight" }
        if ($RuntimeCatalogSha256) {
            $selection = Invoke-RestMethod -Uri "http://127.0.0.1:8787/v1/rules" -TimeoutSec 5
            foreach ($rule in $selection.rules) {
                if (@($rule.activeInvocations).Count -gt 0) { throw "Rule invocation active before runtime update" }
            }
        }
        $receipt.phase = "stop_f9"
        Suspend-F9Listener $f9Plan $TimeoutSeconds
        $receipt.phase = "stop_runtime"
        Stop-ScheduledTask -TaskName $watchdogTaskName -ErrorAction SilentlyContinue
        $runtimeStopped = $true
        Wait-PathStopped -ExecutablePath $watchdogPath
        foreach ($targetID in $targetTaskNames.Keys) {
            if ($targetID -ceq "windows-intent") { continue }
            Stop-ScheduledTask -TaskName $targetTaskNames[$targetID] -ErrorAction SilentlyContinue
        }
        foreach ($name in $expectedNames) { Wait-PathStopped -ExecutablePath $destinations[$name] }
        $mutationStarted = $true

        if ($migrate) {
            $receipt.phase = "migrate_startup_grace"
            $nextConfig = Join-Path $transactionRoot "next-config.json"
            $originalConfig = Join-Path $backupRoot "config.json"
            Copy-VerifiedBinary $proposal $nextConfig $proposalHash "prepare Watchdog configuration"
            if ((Get-Sha256 $configPath) -cne $configHash) { throw "Watchdog configuration changed during deployment" }
            [IO.File]::Replace($nextConfig, $configPath, $originalConfig)
            $receipt.config_migrated = $true
            if ((Get-Sha256 $configPath) -cne $proposalHash -or (Get-Sha256 $originalConfig) -cne $configHash) {
                throw "Watchdog configuration migration hash mismatch"
            }
        }
        $receipt.phase = "replace_binaries"
        foreach ($name in $expectedNames) {
            if ($null -eq $previousHashes[$name]) {
                [IO.File]::Copy((Join-Path $payload $name), $destinations[$name], $false)
                if ((Get-Sha256 $destinations[$name]) -cne $hashes[$name]) { throw "new artifact hash mismatch: $name" }
                continue
            }
            Copy-VerifiedBinary -Source (Join-Path $payload $name) -Destination $destinations[$name] `
                -ExpectedSha256 $hashes[$name] -Operation "install $name"
        }

        if ($RuleMigrationId) {
            $receipt.phase = "switch_rules"
            # All old readers are stopped. Retain the old tree for whole-host rollback.
            if ((Get-Sha256 (Join-Path $preparedRules "active.json")) -cne $RuleIndexSha256) { throw "Rule index changed before activation" }
            [IO.Directory]::Move($rulesDir, $legacyRules)
            $legacyMoved = $true
            [IO.Directory]::Move($preparedRules, $rulesDir)
            $rulesSwitched = $true
        } elseif ((Test-Path $rulesDir -PathType Container) -and !(Test-Path $activeRules)) {
            & $destinations["windows-rule-install.exe"] --operation init | Out-Null
            if ($LASTEXITCODE -ne 0) { throw "empty Rule bootstrap failed" }
        }
        $receipt.phase = "configure_crash_dumps"
        $dumpDir = Join-Path $root "dumps"
        New-Item -ItemType Directory -Path $dumpDir -Force | Out-Null
        foreach ($processName in @("windows-capture-agent.exe", "windows-wgc-worker.exe")) {
            $dumpRegistryPath = "HKCU:\Software\Microsoft\Windows\Windows Error Reporting\LocalDumps\$processName"
            New-Item -Path $dumpRegistryPath -Force | Out-Null
            New-ItemProperty -Path $dumpRegistryPath -Name "DumpFolder" -PropertyType ExpandString -Value $dumpDir -Force | Out-Null
            New-ItemProperty -Path $dumpRegistryPath -Name "DumpType" -PropertyType DWord -Value 2 -Force | Out-Null
            New-ItemProperty -Path $dumpRegistryPath -Name "DumpCount" -PropertyType DWord -Value 5 -Force | Out-Null
        }

        $receipt.phase = "start_and_verify"
        $runtimeStopped = $false
        $finalState = Start-VerifiedRuntime $receipt.startup_plan $receipt.startup
        $receipt.final_state = $finalState
        if (-not $finalState.healthy) { throw "independent runtime verification failed; inspect startup.verification" }
        if ($RuntimeCatalogSha256) {
            $activeBuild = Invoke-RestMethod -Uri "http://127.0.0.1:8787/healthz" -TimeoutSec 5
            if ($activeBuild.status -cne "ok" -or $activeBuild.version -cne $catalog.version) { throw "unexpected active runtime version" }
        }
        foreach ($binary in $receipt.binaries) {
            $binary.final_sha256 = Get-Sha256 -Path $binary.path
            if ($binary.final_sha256 -cne $binary.payload_sha256) { throw "final hash mismatch: $($binary.name)" }
        }
        if ($RuleMigrationId) {
            $receipt.phase = "verify_rules"
            $migrationResult = & $destinations["windows-rule-install.exe"] --operation verify-migration --transaction $RuleMigrationId --sha256 $RuleIndexSha256
            if ($LASTEXITCODE -ne 0) { throw "Rule migration verification failed: $migrationResult" }
            $receipt.rules_verified = $true
        }
        $receipt.status = "SUCCEEDED"
        $receipt.published = $true
        $receipt.phase = "complete"
    }
} catch {
    $failure = $_
    $receipt.failed_phase = $receipt.phase
    $receipt.error = $failure.Exception.Message
    $receipt.status = "FAILED"
    $exitCode = 1
    if ($mutationStarted) {
        $receipt.phase = "rollback"
        try {
            Stop-ScheduledTask -TaskName $watchdogTaskName -ErrorAction SilentlyContinue
            if ($watchdogPath) { Wait-PathStopped -ExecutablePath $watchdogPath }
            foreach ($targetID in $targetTaskNames.Keys) {
                if ($targetID -ceq "windows-intent") { continue }
                Stop-ScheduledTask -TaskName $targetTaskNames[$targetID] -ErrorAction SilentlyContinue
            }
            foreach ($name in $expectedNames) { Wait-PathStopped -ExecutablePath $destinations[$name] }
            if ($legacyMoved) {
                if ($rulesSwitched) {
                    if ((Get-Sha256 $activeRules) -cne $RuleIndexSha256) { throw "active index changed during rollback" }
                    [IO.Directory]::Move($rulesDir, $preparedRules)
                }
                [IO.Directory]::Move($legacyRules, $rulesDir)
            }
            $canSnapshotFailed = $true
            try {
                New-Item -ItemType Directory -Path $failedRoot -Force | Out-Null
            } catch {
                $canSnapshotFailed = $false
                $receipt.failed_snapshot_errors += "create failed snapshot directory: $($_.Exception.Message)"
            }
            foreach ($name in $expectedNames) {
                if ($canSnapshotFailed -and (Test-Path -LiteralPath $destinations[$name] -PathType Leaf)) {
                    try {
                        Copy-Item -LiteralPath $destinations[$name] -Destination (Join-Path $failedRoot $name) -Force
                    } catch {
                        $receipt.failed_snapshot_errors += "snapshot ${name}: $($_.Exception.Message)"
                    }
                }
                if ($null -eq $previousHashes[$name]) {
                    if (Test-Path -LiteralPath $destinations[$name]) {
                        if ((Get-Sha256 $destinations[$name]) -cne $hashes[$name]) { throw "new artifact changed during rollback: $name" }
                        Remove-Item -LiteralPath $destinations[$name] -Force
                    }
                    continue
                }
                Copy-VerifiedBinary -Source (Join-Path $backupRoot $name) -Destination $destinations[$name] `
                    -ExpectedSha256 $previousHashes[$name] -Operation "rollback $name"
            }
            if ($receipt.config_migrated) {
                if ((Get-Sha256 $originalConfig) -cne $configHash -or (Get-Sha256 $configPath) -cne $proposalHash) {
                    throw "cannot restore changed Watchdog configuration"
                }
                $restoreConfig = Join-Path $transactionRoot "restore-config.json"
                Copy-VerifiedBinary $originalConfig $restoreConfig $configHash "restore Watchdog configuration"
                [IO.File]::Replace($restoreConfig, $configPath, (Join-Path $transactionRoot "failed-config.json"))
                if ((Get-Sha256 $configPath) -cne $configHash) { throw "Watchdog configuration restore hash mismatch" }
                $receipt.config_restored = $true
            }
            $runtimeStopped = $false
            $targets = $previousTargets
            $rollbackState = Start-VerifiedRuntime $receipt.previous_plan $receipt.rollback_startup
            $receipt.final_state = $rollbackState
            if (-not $rollbackState.healthy) { throw "previous runtime did not recover before rollback deadline" }
            foreach ($binary in $receipt.binaries) {
                $binary.final_sha256 = if (Test-Path -LiteralPath $binary.path -PathType Leaf) { Get-Sha256 -Path $binary.path } else { $null }
                $binary.restored = ($binary.final_sha256 -ceq $binary.previous_sha256)
                if (-not $binary.restored) { throw "rollback hash mismatch: $($binary.name)" }
            }
            $receipt.rollback_performed = $true
            $receipt.rollback_verified = $true
            $receipt.task_actions_preserved = $true
            $receipt.status = "ROLLED_BACK"
            $receipt.phase = "rollback_complete"
        } catch {
            $receipt.rollback_performed = $true
            $receipt.rollback_error = $_.Exception.Message
            $receipt.status = "ROLLBACK_FAILED"
        }
    } elseif ($runtimeStopped -and $watchdogPath) {
        try {
            $runtimeStopped = $false
            $targets = $previousTargets
            $receipt.final_state = Start-VerifiedRuntime $receipt.previous_plan $receipt.rollback_startup
            if (-not $receipt.final_state.healthy) { throw "independent runtime verification failed" }
        } catch {
            $receipt.rollback_error = "restart after pre-mutation failure: $($_.Exception.Message)"
        }
    }
} finally {
    # Keep companion recovery on this PC, even if the Harness lost its
    # connection. Restore only after publication or the entire rollback.
    if ($null -ne $f9Plan -and $f9Plan.Report.quit_requested) {
        $workerHash = if ($receipt.published) { $hashes['windows-wgc-worker.exe'] } else { $previousHashes['windows-wgc-worker.exe'] }
        try {
            Resume-F9Listener $f9Plan $workerHash
        } catch {
            $receipt.f9.state = 'restore_failed'
            $receipt.f9.restore_error = $_.Exception.Message
            # A failed companion restart must not roll back a verified
            # publication or obscure an earlier runtime failure.
            if ($receipt.published) {
                $receipt.status = 'FAILED'
                $receipt.phase = 'restore_f9'
                $receipt.failed_phase = 'restore_f9'
                $receipt.error = 'Runtime published but F9 recovery was not verified'
            }
            $exitCode = 1
        }
    }
    if ($null -ne $wgcUpdate) { $wgcUpdate.Dispose() }
    $receipt.completed_at = [DateTime]::UtcNow.ToString("o")
}

try {
    Write-Output (Write-Receipt -Receipt $receipt -StageRoot $payload -PersistentPath $persistentReceipt)
} catch {
    $receipt.error = "$($receipt.error); receipt write failed: $($_.Exception.Message)"
    Write-Output ($receipt | ConvertTo-Json -Depth 30 -Compress)
    $exitCode = 1
}
exit $exitCode
