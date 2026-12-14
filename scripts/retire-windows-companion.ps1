# One-time migration for installations from the Skill HTTP era.
# Preview by default. Keep the previous task, binary and configuration for recovery.
[CmdletBinding()]
param(
    [switch]$Apply,
    [string]$DataDir = (Join-Path $env:LOCALAPPDATA "gameGuide\windows-capture-agent"),
    [string]$TaskName = "gameGuide Windows Companion",
    [string]$WatchdogTaskName = "gameGuide Windows Watchdog",
    [ValidateRange(1024,65535)][int]$HealthPort = 8796,
    [ValidatePattern('^[a-fA-F0-9]{64}$')][string]$ExpectedSha256
)
Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"
$root = [IO.Path]::GetFullPath($DataDir)
$configFile = Join-Path $root "watchdog\config.json"
$statusFile = Join-Path $root "watchdog\status.json"
$monitor = Join-Path $root "bin\windows-watchdog.exe"
$binary = Join-Path $root "bin\windows-companion.exe"
$description = "gameGuide Windows Companion; trusted LAN interactive session"
$session = [Diagnostics.Process]::GetCurrentProcess().SessionId
$user = [Security.Principal.WindowsIdentity]::GetCurrent()
$serviceArgs = '--data-dir "' + $root + '" --health-listen 127.0.0.1:' + $HealthPort
$skillPort = 8797
$health = "http://127.0.0.1:$HealthPort/healthz"
function Assert-TaskOwner($Task, $Exe, $Desc) {
    if ($Task.TaskPath -ne '\' -or $Task.Description -cne $Desc -or @($Task.Actions).Count -ne 1 -or
        $Task.Actions[0].Execute -ine $Exe -or $Task.Principal.LogonType -ne 'Interactive' -or
        $Task.Principal.RunLevel -ne 'Limited' -or [int]$Task.Settings.RestartCount -ne 0) {
        throw "Scheduled Task ownership mismatch: $($Task.TaskName)"
    }
    $id = $Task.Principal.UserId
    if ($id -notmatch '^S-1-') { $id = ([Security.Principal.NTAccount]::new($id)).Translate([Security.Principal.SecurityIdentifier]).Value }
    if ($id -ne $user.User.Value) { throw "Scheduled Task owner differs from the current account" }
}
function Assert-CompanionTask($Task) {
    Assert-TaskOwner $Task $binary $description
    if ($Task.Actions[0].Arguments -cne $serviceArgs -or @($Task.Triggers | Where-Object {$_}).Count -or
        $Task.Settings.MultipleInstances -ne 'IgnoreNew' -or !$Task.Settings.Enabled) { throw "Companion task policy differs from installed contract" }
}
function Get-Exact($Path) {
    Get-Process -Name ([IO.Path]::GetFileNameWithoutExtension($Path)) -ErrorAction SilentlyContinue |
        Where-Object { $_.Path -ieq $Path }
}
function Stop-Owned($Name, $Path) {
    Stop-ScheduledTask -TaskPath '\' -TaskName $Name -ErrorAction Stop
    $until = [DateTime]::UtcNow.AddSeconds(20)
    while (@(Get-Exact $Path).Count) {
        if ([DateTime]::UtcNow -gt $until) { throw "Task still running: $Name" }
        Start-Sleep -Milliseconds 150
    }
}
function Read-MonitorStatus {
    $file = [IO.File]::Open($statusFile,'Open','Read',[IO.FileShare]::ReadWrite -bor [IO.FileShare]::Delete)
    try {
        $reader = [IO.StreamReader]::new($file, [Text.Encoding]::UTF8)
        try { return ($reader.ReadToEnd() | ConvertFrom-Json) } finally { $reader.Dispose() }
    } finally { $file.Dispose() }
}
function Start-Checked([bool]$ExpectEnabled) {
    $after = [DateTime]::UtcNow
    Start-ScheduledTask -TaskName $WatchdogTaskName -TaskPath '\' -ErrorAction Stop
    do {
        Start-Sleep -Milliseconds 250
        $owners = @(Get-Exact $monitor)
        if ($owners.Count -ne 1 -or $owners[0].SessionId -ne $session -or $owners[0].StartTime.ToUniversalTime() -lt $after) { continue }
        if (!(Test-Path -LiteralPath $statusFile)) { continue }
        $status = Read-MonitorStatus
        $owner = $status.watchdog
        if ($owner.pid -ne $owners[0].Id -or $owner.state -cne 'IDLE' -or [DateTimeOffset]$owner.startedAt -lt $after -or
            [DateTimeOffset]$owner.lastCycleCompletedAt -lt [DateTimeOffset]$owner.startedAt) { continue }
        $expected = @(($configBefore.targets | Where-Object {$_.id -cne 'companion'}).id)
        if ($ExpectEnabled) { $expected += 'companion' }
        if ((@($status.targets.id | Sort-Object) -join ',') -cne (@($expected | Sort-Object) -join ',')) { throw 'Unexpected Watchdog target set' }
        if (@($status.targets | Where-Object {$_.state -cne 'HEALTHY'}).Count) { continue }
        if (!$ExpectEnabled -and @(Get-Exact $binary).Count) { throw 'Retired Companion still running' }
        return
    } while ([DateTime]::UtcNow -lt $after.AddSeconds(45))
    throw "Watchdog did not confirm the requested Companion state"
}
if ($TaskName -ieq $WatchdogTaskName -or $TaskName -match '[\\/*?\[\]]' -or $WatchdogTaskName -match '[\\/*?\[\]]') { throw 'Invalid task names' }
foreach ($item in @($root,(Join-Path $root 'bin'),(Join-Path $root 'watchdog'),$configFile,$monitor)) {
    if ((Get-Item -LiteralPath $item).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "Refusing a linked installation path" }
}
$watchdog = Get-ScheduledTask -TaskPath '\' -TaskName $WatchdogTaskName
Assert-TaskOwner $watchdog $monitor "gameGuide external process watchdog; no automatic self-recovery"
$expectedArgs = '--config "' + $configFile + '" --status-file "' + $statusFile + '" --log-file "'
if (!$watchdog.Actions[0].Arguments.StartsWith($expectedArgs,[StringComparison]::OrdinalIgnoreCase)) { throw "Unexpected Watchdog configuration" }
$beforeHash = (Get-FileHash -LiteralPath $configFile).Hash
$configBefore = Get-Content -LiteralPath $configFile -Raw -Encoding UTF8 | ConvertFrom-Json
$targets = @($configBefore.targets)
$matched = @($targets | Where-Object { $_.id -ieq 'companion' -or $_.recovery.scheduledTaskName -ieq $TaskName })
$registered = Get-ScheduledTask -TaskName $TaskName -TaskPath '\' -ErrorAction SilentlyContinue
$wasEnabled = $matched.Count -eq 1
if ($matched.Count -gt 1 -or $wasEnabled -ne ($null -ne $registered)) { throw 'Conflicting Companion configuration or task' }
if ($wasEnabled) {
    Assert-CompanionTask $registered
    $old = $matched[0]
    if ($old.id -cne 'companion' -or $old.recovery.scheduledTaskName -cne $TaskName -or
        $old.recovery.expectedTaskDescription -cne $description -or $old.probes.Count -ne 2 -or
        $old.probes[0].executablePath -ine $binary -or !$old.probes[0].requireInteractiveSession -or $old.probes[1].url -cne $health) {
        throw 'Companion target ownership mismatch'
    }
}

$exists = Test-Path -LiteralPath $binary -PathType Leaf
if ($wasEnabled -and !$exists) { throw 'Configured Companion binary missing' }
$receipt = [ordered]@{previouslyEnabled=$wasEnabled; changed=$false; preview=!$Apply; backupId=$null; sha256=$null}
if (!$exists) { $receipt | ConvertTo-Json -Compress; return }
if ((Get-Item -LiteralPath $binary).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Refusing linked binary' }
$receipt.sha256 = (Get-FileHash -LiteralPath $binary).Hash
if ($ExpectedSha256 -and $receipt.sha256 -ine $ExpectedSha256) { throw 'Unexpected Companion hash' }
if (!$Apply) { $receipt | ConvertTo-Json -Compress; return }
if (!$ExpectedSha256) { throw 'Confirm the installed binary identity with -ExpectedSha256' }
$id = [guid]::NewGuid().ToString('N')
$history = Join-Path $root 'watchdog\companion-changes'
if ((Test-Path -LiteralPath $history) -and ((Get-Item -LiteralPath $history).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Refusing linked history' }
$dir = Join-Path $history $id
New-Item -ItemType Directory -Path $dir -ErrorAction Stop | Out-Null
$backup = Join-Path $dir 'previous.bin'
if (!$wasEnabled) {
    if (@(Get-Exact $binary).Count) { throw 'Unmanaged Companion still running' }
    [IO.File]::Move($binary,$backup)
    $receipt.changed = $true
    $receipt.backupId = $id
    $receipt | ConvertTo-Json -Compress
    return
}
$owners = @(Get-Exact $monitor)
if ($owners.Count -ne 1 -or $owners[0].SessionId -ne $session -or $watchdog.State -ne 'Running') { throw 'Expected a running interactive Watchdog' }
$next = Get-Content -LiteralPath $configFile -Raw -Encoding UTF8 | ConvertFrom-Json
$previousXML = Export-ScheduledTask -TaskName $TaskName -TaskPath '\'
$next.targets = @($targets | Where-Object {$_.id -cne 'companion'})
$proposal = Join-Path $dir 'next.json'
$original = Join-Path $dir 'original.json'
[IO.File]::WriteAllText($proposal,($next | ConvertTo-Json -Depth 30),[Text.UTF8Encoding]::new($false))
$hash = (Get-FileHash -LiteralPath $proposal).Hash
$check = Start-Process $monitor -ArgumentList ('--validate-only --config "'+$proposal+'"') -PassThru -Wait -WindowStyle Hidden
if ($check.ExitCode) { throw 'Watchdog rejected updated configuration' }
[IO.File]::WriteAllText((Join-Path $dir 'task.xml'),$previousXML,[Text.Encoding]::Unicode)
$replaced = $false
$taskChanged = $false
try {
    Stop-Owned $WatchdogTaskName $monitor
    if ((Get-FileHash -LiteralPath $configFile).Hash -cne $beforeHash) { throw 'Configuration changed during migration' }
    Assert-CompanionTask (Get-ScheduledTask -TaskName $TaskName -TaskPath '\')
    Stop-Owned $TaskName $binary
    Unregister-ScheduledTask -TaskName $TaskName -TaskPath '\' -Confirm:$false
    $taskChanged = $true
    if ((Get-FileHash $binary).Hash -ine $ExpectedSha256) { throw 'Changed Companion hash' }
    [IO.File]::Move($binary,$backup)
    [IO.File]::Replace($proposal,$configFile,$original)
    $replaced = $true
    if ((Get-FileHash $original).Hash -cne $beforeHash -or (Get-FileHash $configFile).Hash -cne $hash) { throw 'Configuration read-back mismatch' }
    Start-Checked $false
    $listeners = @(Get-NetTCPConnection -State Listen -LocalPort $HealthPort,$skillPort -ErrorAction SilentlyContinue)
    if ($listeners.Count) { throw 'Legacy listeners remain' }
    $receipt.changed = $true
    $receipt.backupId = $id
    $receipt | ConvertTo-Json -Compress
} catch {
    $cause = $_
    Stop-Owned $WatchdogTaskName $monitor
    if (Test-Path -LiteralPath $backup) { [IO.File]::Move($backup,$binary) }
    if ($taskChanged) {
        Register-ScheduledTask -TaskName $TaskName -TaskPath '\' -Xml $previousXML | Out-Null
    }
    if ($replaced) {
        if ((Get-FileHash $original).Hash -cne $beforeHash -or (Get-FileHash $configFile).Hash -cne $hash) { throw 'Refusing to overwrite a changed Watchdog configuration' }
        [IO.File]::Replace($original,$configFile,(Join-Path $dir 'failed.json'))
    }
    Start-Checked $wasEnabled
    throw $cause
}
