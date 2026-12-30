# Opt an installed listener in or out. Only the existing Watchdog owns logon.
[CmdletBinding()]
param([switch]$Apply, [switch]$Remove)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$root = Join-Path $env:LOCALAPPDATA 'gameGuide\windows-capture-agent'
$dir = Join-Path $env:LOCALAPPDATA 'WindowsIntent'
$binary = Join-Path $dir 'windows-intent.exe'
$beat = Join-Path $dir 'F9\status.json'
$monitor = Join-Path $root 'bin\windows-watchdog.exe'
$configFile = Join-Path $root 'watchdog\config.json'
$statusFile = Join-Path $root 'watchdog\status.json'
$watchdogTaskName = 'gameGuide Windows Watchdog'
$taskName = 'gameGuide Windows Intent'
$description = 'gameGuide interactive Windows Intent F9'
$session = (Get-Process -Id $PID).SessionId
$user = [Security.Principal.WindowsIdentity]::GetCurrent()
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
function Assert-ListenerTask($Task) {
    Assert-TaskOwner $Task $binary $description
    if ($Task.Actions[0].Arguments -or @($Task.Triggers | Where-Object { $_ }).Count -or
        $Task.Settings.MultipleInstances -ne 'IgnoreNew' -or !$Task.Settings.Enabled -or !$Task.Settings.AllowDemandStart) {
        throw 'Unexpected F9 task policy'
    }
}
function Test-Cycle($Expected) {
    $owners = @(Get-Exact $monitor)
    if ($owners.Count -ne 1 -or $owners[0].SessionId -ne $session) { return $false }
    $s = Read-MonitorStatus
    if ($s.watchdog.pid -ne $owners[0].Id -or $s.watchdog.state -cne 'IDLE' -or
        !$s.watchdog.lastCycleCompletedAt -or
        ([DateTimeOffset]::UtcNow - [DateTimeOffset]$s.watchdog.lastCycleCompletedAt).TotalSeconds -gt 30 -or
        ($s.targets.id | Sort-Object) -join ',' -cne (($Expected.targets.id | Sort-Object) -join ',')) { return $false }
    foreach ($item in $s.targets) {
        if ($item.state -ceq 'HEALTHY') { continue }
        if ($item.id -ceq 'windows-intent' -and $item.state -ceq 'STOPPED' -and
            (Get-Content -LiteralPath $beat -Raw -Encoding UTF8 | ConvertFrom-Json).registration -ceq 'stopped') { continue }
        return $false
    }
    return $true
}
function Start-Checked($Expected) {
    Start-ScheduledTask -TaskPath '\' -TaskName $watchdogTaskName
    $until = [DateTime]::UtcNow.AddSeconds(45)
    do {
        Start-Sleep -Milliseconds 500
        if (Test-Cycle $Expected) { return }
    } while ([DateTime]::UtcNow -lt $until)
    throw 'Watchdog cycle not verified'
}
if (!$session) { throw 'Interactive session required' }
foreach ($path in @($root,"$root\watchdog","$root\bin",$monitor,$configFile,$dir,$binary,"$dir\F9",$beat,"$dir\F9\profile.json")) {
    if ((Get-Item -LiteralPath $path).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Linked installation path' }
}
$wd = Get-ScheduledTask -TaskPath '\' -TaskName $watchdogTaskName
Assert-TaskOwner $wd $monitor 'gameGuide external process watchdog; no automatic self-recovery'
if (!$wd.Actions[0].Arguments.StartsWith(('--config "' + $configFile + '" --status-file "' + $statusFile + '" '),
    [StringComparison]::OrdinalIgnoreCase) -or $wd.State -ne 'Running') { throw 'Unexpected Watchdog task' }
$logon = @($wd.Triggers | Where-Object { $_ -and $_.CimClass.CimClassName -ceq 'MSFT_TaskLogonTrigger' -and $_.Enabled }).Count
$hash = (Get-FileHash -LiteralPath $configFile).Hash
$old = Get-Content -LiteralPath $configFile -Raw -Encoding UTF8 | ConvertFrom-Json
$next = Get-Content -LiteralPath $configFile -Raw -Encoding UTF8 | ConvertFrom-Json
$matched = @($old.targets | Where-Object { $_.id -ieq 'windows-intent' -or $_.recovery.scheduledTaskName -ieq $taskName -or $_.probes[0].executablePath -ieq $binary })
$tasks = @(Get-ScheduledTask | Where-Object { ($_.TaskPath -eq '\' -and $_.TaskName -ieq $taskName) -or @($_.Actions | Where-Object { $_.CimClass.CimClassName -eq "MSFT_TaskExecAction" -and $_.Execute -ieq $binary }).Count })
if ($matched.Count -gt 1 -or $tasks.Count -ne $matched.Count) { throw 'Conflicting F9 registration' }
if ($matched.Count) {
    Assert-ListenerTask $tasks[0]
    $m = $matched[0]
    if ($m.id -cne 'windows-intent' -or $m.recovery.scheduledTaskName -cne $taskName -or
        $m.recovery.expectedTaskDescription -cne $description -or $m.probes.Count -ne 1 -or
        $m.probes[0].executablePath -ine $binary -or !$m.probes[0].requireInteractiveSession -or
        $m.stopGuard.directory -cne 'F9' -or $m.stopGuard.field -cne 'registration' -or $m.stopGuard.value -cne 'stopped') {
        throw 'Unexpected F9 mapping'
    }
}
if (!(Test-Cycle $old)) { throw 'Current Watchdog cycle unavailable or unhealthy' }
if ([bool]$matched.Count -eq !$Remove) {
    return (@{changed=$false; managed=[bool]$matched.Count; logon=[bool]$logon} | ConvertTo-Json -Compress)
}
if ($Remove) {
    if (@(Get-Exact $binary).Count) { throw 'Quit F9 before removal' }
    $next.targets = @($old.targets | Where-Object { $_.id -cne 'windows-intent' })
} else {
    $next.targets += [pscustomobject]@{
        id='windows-intent'; desiredState='running'; startAfterHealthy=@('capture-agent','sftp'); failureThreshold=3
        probes=@(@{type='process'; executablePath=$binary; requireInteractiveSession=$true})
        stopGuard=@{directory='F9'; field='registration'; value='stopped'}
        recovery=@{scheduledTaskName=$taskName; expectedTaskDescription=$description
            maxAttempts=3; attemptWindowMs=300000; backoffMs=10000; actionTimeoutMs=20000; startupGraceMs=15000}
    }
}
$id = [guid]::NewGuid().ToString('N')
$tmp = "$configFile.$id.next"
$backup = "$configFile.$id.bak"
$created = $false
$replaced = $false
$paused = $false
try {
    [IO.File]::WriteAllText($tmp, ($next | ConvertTo-Json -Depth 30), [Text.UTF8Encoding]::new($false))
    $candidate = (Get-FileHash -LiteralPath $tmp).Hash
    $check = Start-Process -FilePath $monitor -ArgumentList ('--validate-only --config "' + $tmp + '"') -Wait -PassThru
    if ($check.ExitCode -ne 0) { throw 'Watchdog rejected proposed configuration' }
    if ($Apply) {
        if (!(Test-Cycle $old)) { throw 'Watchdog state changed' }
        if (!$Remove) {
            $action = New-ScheduledTaskAction -Execute $binary -WorkingDirectory $dir
            $principal = New-ScheduledTaskPrincipal -UserId $user.Name -LogonType Interactive -RunLevel Limited
            $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -Hidden -ExecutionTimeLimit ([TimeSpan]::Zero) -MultipleInstances IgnoreNew
            Register-ScheduledTask -TaskPath '\' -TaskName $taskName -Description $description -Action $action -Principal $principal -Settings $settings | Out-Null
            $created = $true
        }
        Assert-ListenerTask (Get-ScheduledTask -TaskPath '\' -TaskName $taskName)
        Stop-Owned $watchdogTaskName $monitor
        $paused = $true
        if ((Get-FileHash $configFile).Hash -cne $hash -or (Get-FileHash $tmp).Hash -cne $candidate) { throw 'Configuration changed' }
        [IO.File]::Replace($tmp,$configFile,$backup)
        $replaced = $true
        if ((Get-FileHash $configFile).Hash -cne $candidate -or (Get-FileHash $backup).Hash -cne $hash) { throw 'Configuration verification failed' }
        Start-Checked $next
        if ($Remove) {
            Assert-ListenerTask (Get-ScheduledTask -TaskPath '\' -TaskName $taskName)
            if (@(Get-Exact $binary).Count) { throw 'F9 restarted during removal' }
            Unregister-ScheduledTask -TaskPath '\' -TaskName $taskName -Confirm:$false
        }
    }
    @{changed=[bool]$Apply; requestedManaged=(!$Remove); logon=[bool]$logon; targets=$next.targets.Count; transaction=$id} | ConvertTo-Json -Compress
} catch {
    if ($replaced) {
        Stop-Owned $watchdogTaskName $monitor
        if ((Get-FileHash $configFile).Hash -cne $candidate -or (Get-FileHash $backup).Hash -cne $hash) { throw 'Configuration changed during rollback' }
        [IO.File]::Replace($backup,$configFile,"$tmp.failed")
    }
    if ($paused) { Start-Checked $old }
    if ($created) {
        Assert-ListenerTask (Get-ScheduledTask -TaskPath '\' -TaskName $taskName)
        Unregister-ScheduledTask -TaskPath '\' -TaskName $taskName -Confirm:$false
    }
    throw
} finally {
    if (Test-Path -LiteralPath $tmp) { Remove-Item -LiteralPath $tmp }
}
