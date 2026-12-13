# Opt in after installing the WindowsAgent payload. Preview by default.
# Disable removes just the managed target and its task. Preserve the TLS key
# across upgrades and disable/enable cycles.
[CmdletBinding()]
param(
    [ValidateSet("Enable","Disable")][string]$Action = "Enable",
    [switch]$Apply,
    [string]$DataDir = (Join-Path $env:LOCALAPPDATA "gameGuide\windows-capture-agent"),
    [string]$TaskName = "gameGuide Windows Companion",
    [string]$WatchdogTaskName = "gameGuide Windows Watchdog",
    [ValidateRange(1024,65535)][int]$HealthPort = 8796
)
Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"
$root = [IO.Path]::GetFullPath($DataDir)
$configFile = Join-Path $root "watchdog\config.json"
$statusFile = Join-Path $root "watchdog\status.json"
$monitor = Join-Path $root "bin\windows-watchdog.exe"
$binary = Join-Path $root "bin\windows-companion.exe"
$identity = Join-Path $root "companion\identity"
$description = "gameGuide Windows Companion; trusted LAN interactive session"
$session = [Diagnostics.Process]::GetCurrentProcess().SessionId
$user = [Security.Principal.WindowsIdentity]::GetCurrent()
$serviceArgs = '--data-dir "' + $root + '" --health-listen 127.0.0.1:' + $HealthPort
$health = "http://127.0.0.1:$HealthPort/healthz"
$enable = $Action -eq "Enable"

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
function Start-Checked([bool]$ExpectEnabled) {
    $after = [DateTime]::UtcNow
    Start-ScheduledTask -TaskName $WatchdogTaskName -TaskPath '\' -ErrorAction Stop
    do {
        Start-Sleep -Milliseconds 250
        $owners = @(Get-Exact $monitor)
        if ($owners.Count -ne 1 -or $owners[0].SessionId -ne $session -or $owners[0].StartTime.ToUniversalTime() -lt $after) { continue }
        if (!(Test-Path -LiteralPath $statusFile)) { continue }
        $file = [IO.File]::Open($statusFile,'Open','Read',[IO.FileShare]::ReadWrite -bor [IO.FileShare]::Delete)
        try {
            $reader = [IO.StreamReader]::new($file, [Text.Encoding]::UTF8)
            try { $status = $reader.ReadToEnd() | ConvertFrom-Json } finally { $reader.Dispose() }
        } finally { $file.Dispose() }
        $owner = $status.watchdog
        if ($owner.pid -ne $owners[0].Id -or $owner.state -cne 'IDLE' -or [DateTimeOffset]$owner.startedAt -lt $after -or
            [DateTimeOffset]$owner.lastCycleCompletedAt -lt [DateTimeOffset]$owner.startedAt) { continue }
        $expected = @(($configBefore.targets | Where-Object {$_.id -cne 'companion'}).id)
        if ($ExpectEnabled) { $expected += 'companion' }
        if ((@($status.targets.id | Sort-Object) -join ',') -cne (@($expected | Sort-Object) -join ',')) { throw 'Unexpected Watchdog target set' }
        $service = @(Get-Exact $binary)
        if (!$ExpectEnabled) {
            if ($service.Count) { throw 'Disabled Companion still running' }
            return
        }
        $entry = @($status.targets | Where-Object {$_.id -ceq 'companion'})[0]
        if ($entry.state -ceq 'HEALTHY' -and $service.Count -eq 1 -and $service[0].SessionId -eq $session -and
            $entry.observation.probe0.pid -eq $service[0].Id) {
            $listen = @(Get-NetTCPConnection -State Listen -LocalAddress '127.0.0.1' -LocalPort $HealthPort)
            if ($listen.Count -ne 1 -or $listen[0].OwningProcess -ne $service[0].Id) { throw 'Unexpected Companion health owner' }
            if ((Invoke-RestMethod -Method Get -Uri $health -TimeoutSec 3 -MaximumRedirection 0).status -cne 'ok') { throw 'Companion not ready' }
            return
        }
    } while ([DateTime]::UtcNow -lt $after.AddSeconds(45))
    throw "Watchdog did not confirm the requested Companion state"
}
if (!$session -or !(Get-Process -Name explorer | Where-Object { $_.SessionId -eq $session })) { throw "Use an interactive desktop session" }
if ($TaskName -ieq $WatchdogTaskName -or $TaskName -match '[\\/*?\[\]]' -or $WatchdogTaskName -match '[\\/*?\[\]]') { throw 'Invalid task names' }
foreach ($item in @($root,(Join-Path $root 'bin'),(Join-Path $root 'watchdog'),$configFile,$monitor,$binary)) {
    if ((Get-Item -LiteralPath $item).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "Refusing a linked installation path" }
}
foreach ($item in @((Split-Path -Parent $identity),$identity,(Join-Path $identity 'server.crt'),(Join-Path $identity 'server.key'))) {
    if ((Test-Path -LiteralPath $item) -and ((Get-Item -LiteralPath $item).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw "Refusing linked Companion state" }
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
$changed = $wasEnabled -ne $enable
$receipt = [ordered]@{previouslyEnabled=$wasEnabled; desiredEnabled=$enable; changed=$false; preview=!$Apply; backupId=$null}
if (!$changed -or !$Apply) { $receipt | ConvertTo-Json -Compress; return }
$owners = @(Get-Exact $monitor)
if ($owners.Count -ne 1 -or $owners[0].SessionId -ne $session -or $watchdog.State -ne 'Running') { throw 'Expected a running interactive Watchdog' }
$next = Get-Content -LiteralPath $configFile -Raw -Encoding UTF8 | ConvertFrom-Json
if ($enable) {
    if (@(Get-Exact $binary).Count -or @(Get-NetTCPConnection -State Listen -LocalPort $HealthPort -ErrorAction SilentlyContinue).Count) { throw "Companion or health port already in use" }
    $next.targets += [pscustomobject]@{
        id="companion";desiredState="running";startAfterHealthy=@();failureThreshold=3
        probes=@(
            [ordered]@{type="process";executablePath=$binary;requireInteractiveSession=$true},
            [ordered]@{type="http-json";url=$health;timeoutMs=2000;expectedStatusCode=200;expectedJsonStatus="ok"}
        )
        recovery=[ordered]@{scheduledTaskName=$TaskName;expectedTaskDescription=$description;maxAttempts=3;attemptWindowMs=300000;backoffMs=5000;actionTimeoutMs=20000;startupGraceMs=10000}
    }
} else {
    $previousXML = Export-ScheduledTask -TaskName $TaskName -TaskPath '\'
    $next.targets = @($targets | Where-Object {$_.id -cne 'companion'})
}
$id = [guid]::NewGuid().ToString('N')
$dir = Join-Path $root ("watchdog\companion-changes\"+$id)
New-Item -ItemType Directory -Path $dir -ErrorAction Stop | Out-Null
$proposal = Join-Path $dir 'next.json'
$original = Join-Path $dir 'original.json'
[IO.File]::WriteAllText($proposal,($next | ConvertTo-Json -Depth 30),[Text.UTF8Encoding]::new($false))
$hash = (Get-FileHash -LiteralPath $proposal).Hash
$check = Start-Process $monitor -ArgumentList ('--validate-only --config "'+$proposal+'"') -PassThru -Wait -WindowStyle Hidden
if ($check.ExitCode) { throw 'Watchdog rejected updated configuration' }
if ($enable -and !(Test-Path -LiteralPath $identity -PathType Container)) {
    $init = Start-Process $binary -ArgumentList ('--data-dir "'+$root+'" --initialize-identity') -PassThru -Wait -WindowStyle Hidden
    if ($init.ExitCode) { throw 'Companion identity creation failed' }
}
if (!$enable) { [IO.File]::WriteAllText((Join-Path $dir 'task.xml'),$previousXML,[Text.Encoding]::Unicode) }
$replaced = $false
$taskChanged = $false
try {
    Stop-Owned $WatchdogTaskName $monitor
    if ((Get-FileHash -LiteralPath $configFile).Hash -cne $beforeHash) { throw 'Configuration changed during migration' }
    if ($enable) {
        $command = New-ScheduledTaskAction -Execute $binary -Argument $serviceArgs
        $principal = New-ScheduledTaskPrincipal -UserId $user.Name -LogonType Interactive -RunLevel Limited
        $settings = New-ScheduledTaskSettingsSet -Hidden -ExecutionTimeLimit ([timespan]::Zero) -MultipleInstances IgnoreNew -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
        Register-ScheduledTask -TaskName $TaskName -TaskPath '\' -Action $command -Description $description -Principal $principal -Settings $settings | Out-Null
        $taskChanged = $true
        Assert-CompanionTask (Get-ScheduledTask -TaskName $TaskName -TaskPath '\')
    } else {
        Stop-Owned $TaskName $binary
        Unregister-ScheduledTask -TaskName $TaskName -TaskPath '\' -Confirm:$false
        $taskChanged = $true
    }
    [IO.File]::Replace($proposal,$configFile,$original)
    $replaced = $true
    if ((Get-FileHash $original).Hash -cne $beforeHash -or (Get-FileHash $configFile).Hash -cne $hash) { throw 'Configuration read-back mismatch' }
    Start-Checked $enable
    $receipt.changed = $true
    $receipt.backupId = $id
    $receipt | ConvertTo-Json -Compress
} catch {
    $cause = $_
    Stop-Owned $WatchdogTaskName $monitor
    if ($taskChanged) {
        if ($enable) {
            Stop-Owned $TaskName $binary
            Unregister-ScheduledTask -TaskName $TaskName -TaskPath '\' -Confirm:$false
        } else {
            Register-ScheduledTask -TaskName $TaskName -TaskPath '\' -Xml $previousXML | Out-Null
        }
    }
    if ($replaced) {
        if ((Get-FileHash $original).Hash -cne $beforeHash -or (Get-FileHash $configFile).Hash -cne $hash) { throw 'Refusing to overwrite a changed Watchdog configuration' }
        [IO.File]::Replace($original,$configFile,(Join-Path $dir 'failed.json'))
    }
    Start-Checked $wasEnabled
    throw $cause
}
