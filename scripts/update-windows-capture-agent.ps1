# Transactionally updates an existing interactive Windows Capture Agent task.
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string]$ExecutablePath,

    [string]$DataDir = (Join-Path $env:LOCALAPPDATA "gameGuide\windows-capture-agent"),
    [string]$TaskName = "gameGuide Windows Capture Agent",
    [uri]$HealthURI = "http://127.0.0.1:8787/healthz",
    [timespan]$Timeout = ([timespan]::FromSeconds(20))
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

$taskDescription = "gameGuide Go WGC screenshot agent; interactive-user session required"

function Get-WindowsPESubsystem {
    param([Parameter(Mandatory = $true)][string]$Path)
    $bytes = [IO.File]::ReadAllBytes($Path)
    if ($bytes.Length -lt 64 -or $bytes[0] -ne 0x4D -or $bytes[1] -ne 0x5A) {
        throw "executable does not have a valid DOS header: $Path"
    }
    $peOffset = [BitConverter]::ToInt32($bytes, 0x3C)
    $optionalOffset = $peOffset + 24
    if ($peOffset -lt 0 -or $optionalOffset + 0x46 -gt $bytes.Length -or `
        $bytes[$peOffset] -ne 0x50 -or $bytes[$peOffset + 1] -ne 0x45 -or `
        $bytes[$peOffset + 2] -ne 0 -or $bytes[$peOffset + 3] -ne 0) {
        throw "executable does not have a valid PE header: $Path"
    }
    $magic = [BitConverter]::ToUInt16($bytes, $optionalOffset)
    if ($magic -ne 0x10B -and $magic -ne 0x20B) {
        throw ("executable has unsupported PE optional-header magic 0x{0:X}: {1}" -f $magic, $Path)
    }
    return [BitConverter]::ToUInt16($bytes, $optionalOffset + 0x44)
}

function Assert-GUIExecutable {
    param([Parameter(Mandatory = $true)][string]$Path)
    $subsystem = Get-WindowsPESubsystem -Path $Path
    if ($subsystem -ne 2) {
        throw ("persistent agent executable must use PE Windows GUI subsystem 2; " +
            "found subsystem $subsystem. Build it with -ldflags '-H=windowsgui': $Path")
    }
}

function Assert-ConsoleExecutable {
    param([Parameter(Mandatory = $true)][string]$Path)
    $subsystem = Get-WindowsPESubsystem -Path $Path
    if ($subsystem -ne 3) {
        throw "worker executable must use PE console subsystem 3; found subsystem ${subsystem}: $Path"
    }
}

# A listener can disappear between the TCP query and Get-Process. Treat a
# missing owner as startup in progress, but never accept a different executable.
function Get-AgentListener {
    $owners = @(Get-NetTCPConnection -State Listen -LocalPort $HealthURI.Port -ErrorAction SilentlyContinue |
        Select-Object -ExpandProperty OwningProcess -Unique)
    if (!$owners.Count) { return }
    if ($owners.Count -ne 1) { throw "ambiguous agent listener ownership" }
    $owner = Get-Process -Id $owners[0] -ErrorAction SilentlyContinue
    if (!$owner) { return }
    if ($owner.Path -ne $installedExecutable -or $owner.SessionId -eq 0) {
        throw "health listener is not the installed interactive-session agent"
    }
    return $owner
}

if ($Timeout -le [timespan]::Zero) {
    throw "Timeout must be positive"
}
if (-not $env:LOCALAPPDATA) {
    throw "LOCALAPPDATA is required"
}

$sourceExecutable = [IO.Path]::GetFullPath($ExecutablePath)
if (-not (Test-Path -LiteralPath $sourceExecutable -PathType Leaf)) {
    throw "agent executable does not exist: $sourceExecutable"
}
Assert-GUIExecutable -Path $sourceExecutable
$sourceHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $sourceExecutable).Hash.ToLowerInvariant()
$sourceWorker = Join-Path (Split-Path -Parent $sourceExecutable) "windows-wgc-worker.exe"
if (-not (Test-Path -LiteralPath $sourceWorker -PathType Leaf)) {
    throw "WGC worker executable does not exist beside the agent: $sourceWorker"
}
Assert-ConsoleExecutable -Path $sourceWorker
$sourceWorkerHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $sourceWorker).Hash.ToLowerInvariant()

$resolvedDataDir = [IO.Path]::GetFullPath($DataDir)
if (-not (Test-Path -LiteralPath (Join-Path $resolvedDataDir "Rules\active.json") -PathType Leaf) -or
    -not (Test-Path -LiteralPath (Join-Path $resolvedDataDir "bin\windows-rule-install.exe") -PathType Leaf)) {
    throw "Prepare a coordinated Rule store and binary upgrade before updating this host"
}
$installedExecutable = Join-Path $resolvedDataDir "bin\windows-capture-agent.exe"
$installedWorker = Join-Path $resolvedDataDir "bin\windows-wgc-worker.exe"
if (-not (Test-Path -LiteralPath $installedExecutable -PathType Leaf)) {
    throw "installed agent executable does not exist: $installedExecutable"
}
$installedWorkerExists = Test-Path -LiteralPath $installedWorker -PathType Leaf
if ($installedWorkerExists) {
    Assert-ConsoleExecutable -Path $installedWorker
}

$task = Get-ScheduledTask -TaskName $TaskName -ErrorAction Stop
if ($task.Description -ne $taskDescription) {
    throw "scheduled task '$TaskName' is not owned by windows-capture-agent"
}
$taskActions = @($task.Actions)
if ($taskActions.Count -ne 1 -or `
    [IO.Path]::GetFullPath([Environment]::ExpandEnvironmentVariables($taskActions[0].Execute)) -ne $installedExecutable) {
    throw "scheduled task '$TaskName' does not execute the expected installed agent"
}

$installedHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $installedExecutable).Hash.ToLowerInvariant()
$installedWorkerHash = if ($installedWorkerExists) {
    (Get-FileHash -Algorithm SHA256 -LiteralPath $installedWorker).Hash.ToLowerInvariant()
} else {
    $null
}
# The Rule installer and any installed observation binaries share the
# Capture Agent protocols and participate in the same transaction.
$binDir = Split-Path -Parent $installedExecutable
$transactionID = [Guid]::NewGuid().ToString("N")
$observationNames = @("windows-observation-job.exe", "windows-observation-script-runner.exe", "windows-observer.exe")
$observation = @()
$observationHashes = [ordered]@{}
$protocolBinaries = @("windows-rule-install.exe")
if (@($observationNames | Where-Object { Test-Path -LiteralPath (Join-Path $binDir $_) }).Count -gt 0) {
    $protocolBinaries += $observationNames
}
foreach ($name in $protocolBinaries) {
    $source = Join-Path (Split-Path -Parent $sourceExecutable) $name
    $installed = Join-Path $binDir $name
    foreach ($path in @($source, $installed)) {
        $file = Get-Item -LiteralPath $path -Force
        if ($file.PSIsContainer -or ($file.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw "expected a regular protocol binary: $path"
        }
        Assert-ConsoleExecutable -Path $path
    }
    $hash = (Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash.ToLowerInvariant()
    $previous = (Get-FileHash -LiteralPath $installed -Algorithm SHA256).Hash.ToLowerInvariant()
    $observationHashes[$name] = $hash
    if ($hash -ne $previous) {
        $observation += [pscustomobject]@{
            Source = $source
            Installed = $installed
            Expected = $hash
            Previous = $previous
            Incoming = Join-Path $binDir (".$name.$transactionID.incoming.exe")
            Backup = Join-Path $binDir ("$name.pre-update-$transactionID.exe")
            Replaced = $false
        }
    }
}
if ($installedHash -eq $sourceHash -and $installedWorkerExists -and $installedWorkerHash -eq $sourceWorkerHash -and $observation.Count -eq 0) {
    Assert-GUIExecutable -Path $installedExecutable
    $health = Invoke-RestMethod -Method Get -Uri $HealthURI -TimeoutSec 2
    if (-not $health -or $health.status -ne "ok") {
        throw "installed agent bytes match, but health is not ok at $HealthURI"
    }
    [ordered]@{
        changed = $false
        executable = $installedExecutable
        sha256 = $installedHash
        wgc_worker = $installedWorker
        wgc_worker_sha256 = $installedWorkerHash
        observation_sha256 = $observationHashes
        pe_subsystem = 2
        task_state = $task.State.ToString()
        health = $health.status
        backup = $null
    } | ConvertTo-Json
    return
}

$incomingExecutable = Join-Path $binDir (".windows-capture-agent." + $transactionID + ".incoming.exe")
$incomingWorker = Join-Path $binDir (".windows-wgc-worker." + $transactionID + ".incoming.exe")
$backupExecutable = Join-Path $binDir (
    "windows-capture-agent.pre-update-" + [DateTime]::UtcNow.ToString("yyyyMMddTHHmmssZ") + ".exe"
)
$backupWorker = Join-Path $binDir (
    "windows-wgc-worker.pre-update-" + [DateTime]::UtcNow.ToString("yyyyMMddTHHmmssZ") + ".exe"
)
$agentReplaced = $false
$workerReplaced = $false
$taskStopped = $false
$rollbackHealth = $null
$f9Plan = $null
$wgcUpdate = $null
$result = $null
$failure = $null
. (Join-Path $PSScriptRoot 'windows-intent-deployment.ps1')

try {
    $wgcUpdate = Enter-WgcUpdate
    $f9Plan = New-F9DeploymentPlan $installedExecutable $installedWorker
    Copy-Item -LiteralPath $sourceExecutable -Destination $incomingExecutable
    if ((Get-FileHash -Algorithm SHA256 -LiteralPath $incomingExecutable).Hash.ToLowerInvariant() -ne $sourceHash) {
        throw "staged executable hash differs from source"
    }
    Assert-GUIExecutable -Path $incomingExecutable
    Copy-Item -LiteralPath $sourceWorker -Destination $incomingWorker
    if ((Get-FileHash -Algorithm SHA256 -LiteralPath $incomingWorker).Hash.ToLowerInvariant() -ne $sourceWorkerHash) {
        throw "staged WGC worker hash differs from source"
    }
    Assert-ConsoleExecutable -Path $incomingWorker
    Copy-Item -LiteralPath $installedExecutable -Destination $backupExecutable
    if ($installedWorkerExists) {
        Copy-Item -LiteralPath $installedWorker -Destination $backupWorker
    }

    foreach ($item in $observation) {
        Copy-Item -LiteralPath $item.Source -Destination $item.Incoming
        Copy-Item -LiteralPath $item.Installed -Destination $item.Backup
        if ((Get-FileHash -LiteralPath $item.Incoming -Algorithm SHA256).Hash -ne $item.Expected -or
            (Get-FileHash -LiteralPath $item.Backup -Algorithm SHA256).Hash -ne $item.Previous) {
            throw "observation binary changed during staging: $($item.Installed)"
        }
    }

    Suspend-F9Listener $f9Plan ([Math]::Max(1, [Math]::Ceiling($Timeout.TotalSeconds)))
    Stop-ScheduledTask -TaskName $TaskName
    $taskStopped = $true
    $stopDeadline = [DateTime]::UtcNow.Add($Timeout)
    do {
        $listener = @(Get-NetTCPConnection -State Listen -LocalPort $HealthURI.Port -ErrorAction SilentlyContinue)
        if ($listener.Count -eq 0) { break }
        Start-Sleep -Milliseconds 200
    } while ([DateTime]::UtcNow -lt $stopDeadline)
    if ($listener.Count -ne 0) {
        throw "agent listener on port $($HealthURI.Port) did not stop"
    }

    Move-Item -LiteralPath $incomingExecutable -Destination $installedExecutable -Force
    $agentReplaced = $true
    Move-Item -LiteralPath $incomingWorker -Destination $installedWorker -Force
    $workerReplaced = $true
    foreach ($item in $observation) {
        Move-Item -LiteralPath $item.Incoming -Destination $item.Installed -Force
        $item.Replaced = $true
    }
    Start-ScheduledTask -TaskName $TaskName
    $taskStopped = $false

    $process = $null
    $healthDeadline = [DateTime]::UtcNow.Add($Timeout)
    do {
        $candidate = Get-AgentListener
        if ($candidate) {
            try {
                $health = Invoke-RestMethod -Method Get -Uri $HealthURI -TimeoutSec 2
            } catch {
                $health = $null
            }
            if ($health -and $health.status -eq "ok") {
                $confirmed = Get-AgentListener
                if ($confirmed -and $confirmed.Id -eq $candidate.Id -and $confirmed.SessionId -eq $candidate.SessionId) {
                    $process = $confirmed
                    break
                }
            }
        }
        Start-Sleep -Milliseconds 250
    } while ([DateTime]::UtcNow -lt $healthDeadline)
    if (!$process) {
        throw "updated agent did not establish a stable healthy listener at $HealthURI"
    }
    $deployedHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $installedExecutable).Hash.ToLowerInvariant()
    if ($deployedHash -ne $sourceHash) {
        throw "installed executable hash differs from source"
    }
    $deployedWorkerHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $installedWorker).Hash.ToLowerInvariant()
    if ($deployedWorkerHash -ne $sourceWorkerHash) {
        throw "installed WGC worker hash differs from source"
    }

    foreach ($name in $observationHashes.Keys) {
        if ((Get-FileHash -LiteralPath (Join-Path $binDir $name) -Algorithm SHA256).Hash -ne $observationHashes[$name]) {
            throw "installed observation binary hash differs from source: $name"
        }
    }

    $result = [ordered]@{
        changed = $true
        f9 = $f9Plan.Report
        observation_sha256 = $observationHashes
        observation_backups = @($observation | ForEach-Object { $_.Backup })
        executable = $installedExecutable
        sha256 = $deployedHash
        wgc_worker = $installedWorker
        wgc_worker_sha256 = $deployedWorkerHash
        pe_subsystem = 2
        process_id = $process.Id
        session_id = $process.SessionId
        task_state = (Get-ScheduledTask -TaskName $TaskName).State.ToString()
        health = $health.status
        backup = $backupExecutable
        worker_backup = if ($installedWorkerExists) { $backupWorker } else { $null }
    }
} catch {
    $updateError = $_
    if (($agentReplaced -or $workerReplaced) -and (Test-Path -LiteralPath $backupExecutable -PathType Leaf)) {
        Stop-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
        $taskStopped = $true
        $rollbackDeadline = [DateTime]::UtcNow.Add($Timeout)
        do {
            $listener = @(Get-NetTCPConnection -State Listen -LocalPort $HealthURI.Port -ErrorAction SilentlyContinue)
            if ($listener.Count -eq 0) { break }
            Start-Sleep -Milliseconds 200
        } while ([DateTime]::UtcNow -lt $rollbackDeadline)
        foreach ($item in $observation) {
            if ($item.Replaced) {
                Copy-Item -LiteralPath $item.Backup -Destination $item.Installed -Force
                if ((Get-FileHash -LiteralPath $item.Installed -Algorithm SHA256).Hash -ne $item.Previous) {
                    throw "observation rollback hash mismatch: $($item.Installed)"
                }
            }
        }
        if ($agentReplaced) {
            Copy-Item -LiteralPath $backupExecutable -Destination $installedExecutable -Force
        }
        if ($workerReplaced -and (Test-Path -LiteralPath $backupWorker -PathType Leaf)) {
            Copy-Item -LiteralPath $backupWorker -Destination $installedWorker -Force
        } elseif ($workerReplaced -and -not $installedWorkerExists) {
            Remove-Item -LiteralPath $installedWorker -Force -ErrorAction SilentlyContinue
        }
        Start-ScheduledTask -TaskName $TaskName
        $taskStopped = $false
        $rollbackDeadline = [DateTime]::UtcNow.Add($Timeout)
        do {
            try {
                $rollbackHealth = Invoke-RestMethod -Method Get -Uri $HealthURI -TimeoutSec 2
            } catch {
                $rollbackHealth = $null
            }
            if ($rollbackHealth -and $rollbackHealth.status -eq "ok") { break }
            Start-Sleep -Milliseconds 250
        } while ([DateTime]::UtcNow -lt $rollbackDeadline)
    } elseif ($taskStopped) {
        Start-ScheduledTask -TaskName $TaskName
        $taskStopped = $false
    }
    $rollbackState = if (!$agentReplaced -and !$workerReplaced) { "no binaries replaced" }
                     elseif ($rollbackHealth -and $rollbackHealth.status -eq "ok") { "rollback healthy" }
                     else { "rollback not verified" }
    $failure = "agent update failed: $($updateError.Exception.Message); $rollbackState"
} finally {
    try {
        if ($null -ne $f9Plan -and $f9Plan.Report.quit_requested) {
            $workerHash = if ($result) { $sourceWorkerHash } else { $installedWorkerHash }
            Resume-F9Listener $f9Plan $workerHash
        }
    } catch {
        $failure = if ($failure) { "$failure. F9 recovery failed: $($_.Exception.Message)" }
                   else { "F9 recovery failed after agent update: $($_.Exception.Message)" }
    } finally {
        if ($null -ne $wgcUpdate) { $wgcUpdate.Dispose() }
    }
    foreach ($item in $observation) {
        if (Test-Path -LiteralPath $item.Incoming -PathType Leaf) {
            Remove-Item -LiteralPath $item.Incoming -Force
        }
    }
    if (Test-Path -LiteralPath $incomingExecutable -PathType Leaf) {
        Remove-Item -LiteralPath $incomingExecutable -Force
    }
    if (Test-Path -LiteralPath $incomingWorker -PathType Leaf) {
        Remove-Item -LiteralPath $incomingWorker -Force
    }
}
if ($failure) { throw $failure }
$result | ConvertTo-Json -Depth 4
