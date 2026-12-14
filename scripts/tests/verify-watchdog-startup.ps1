# Interactive opt-in test. Uses only unique Task names and isolated loopback
# event services. It never changes sign-in state or the installed runtime.
param(
    [Parameter(Mandatory=$true)][string]$BinaryDir,
    [string]$ScriptDir = (Split-Path -Parent $PSScriptRoot),
    [switch]$Companion
)
$ErrorActionPreference='Stop'
Set-StrictMode -Version Latest
$session = (Get-Process -Id $PID).SessionId
if (!$session -or !(Get-Process -Name explorer | Where-Object { $_.SessionId -eq $session })) { throw 'Interactive desktop required' }
$tag = 'WindowsAgent-test-' + [guid]::NewGuid().ToString('N')
$data = Join-Path $env:TEMP $tag
$monitor = $tag+'-owner'
$names = @($monitor,($tag+'-source'),($tag+'-dependent'))
$repair = Join-Path $ScriptDir 'repair-windows-watchdog-startup.ps1'
$install = Join-Path $ScriptDir 'install-windows-watchdog.ps1'
$common = @{DataDir=$data; TaskName=$monitor}
$exe = Join-Path $BinaryDir 'windows-watchdog.exe'
$cfg = Join-Path $data 'watchdog\config.json'
$status = Join-Path $data 'watchdog\status.json'
$account = [Security.Principal.WindowsIdentity]::GetCurrent().Name
$principal = New-ScheduledTaskPrincipal -UserId $account -LogonType Interactive -RunLevel Limited
$settings = New-ScheduledTaskSettingsSet -Hidden -ExecutionTimeLimit ([timespan]::FromMinutes(5)) -MultipleInstances IgnoreNew -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $account
function Assert-Logons([int]$Expected) {
    $count=0
    foreach ($name in $names) {
        $task=Get-ScheduledTask -TaskPath '\' -TaskName $name
        $count+=@($task.Triggers | Where-Object {$_}).Count
        if ([int]$task.Settings.RestartCount) {throw 'Unexpected retry policy'}
    }
    if ($count -ne $Expected) { throw "Expected $Expected logon triggers, observed $count" }
}
function Wait-Healthy {
    $deadline=[DateTime]::UtcNow.AddSeconds(20)
    do {
        $value=$null
        try { $value=Get-Content -LiteralPath $status -Raw | ConvertFrom-Json } catch {}
        if ($value -and $value.watchdog.state -eq 'IDLE' -and @($value.targets|Where-Object {$_.state -eq 'HEALTHY'}).Count -eq 2) {
            foreach ($t in $value.targets) { if ($t.observation.probe0.sessionId -ne $session) {throw 'Unexpected target session'} }
            return $value
        }
        Start-Sleep -Milliseconds 150
    } while ([DateTime]::UtcNow -lt $deadline)
    throw 'Test runtime did not become healthy'
}
try {
    New-Item -ItemType Directory -Path (Join-Path $data 'watchdog'),(Join-Path $data 'bin') | Out-Null
    $targets=@()
    foreach ($id in @('source','dependent')) {
        $dir=Join-Path $data $id
        New-Item -ItemType Directory -Path $dir | Out-Null
        $binary=Join-Path $dir 'windows-event-stream.exe'
        Copy-Item -LiteralPath (Join-Path $BinaryDir 'windows-event-stream.exe') -Destination $binary
        $socket=[Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0)
        $socket.Start()
        $listen='127.0.0.1:'+$socket.LocalEndpoint.Port
        $socket.Stop()
        $token=Join-Path $dir 'test.token'
        [IO.File]::WriteAllText($token,[guid]::NewGuid().ToString('N'))
        $arguments='--listen '+$listen+' --token-file "'+$token+'" --data-dir "'+$dir+'\events" --log-file "'+$dir+'\events.log"'
        $action=New-ScheduledTaskAction -Execute $binary -Argument $arguments
        $name=$tag+'-'+$id
        Register-ScheduledTask -TaskName $name -Description $tag -Action $action -Trigger $trigger -Settings $settings -Principal $principal | Out-Null
        $dependencies=@()
        if ($id -eq 'dependent') {$dependencies=@('source')}
        $targets+=@{id=$id; desiredState='running'; startAfterHealthy=$dependencies; failureThreshold=2; probes=@(
            @{type='process';executablePath=$binary;requireInteractiveSession=$true},
            @{type='http-json';url="http://$listen/healthz";timeoutMs=1000;expectedStatusCode=200;expectedJsonStatus='ok'}
        );recovery=@{scheduledTaskName=$name;expectedTaskDescription=$tag;maxAttempts=2;attemptWindowMs=60000;backoffMs=1000;actionTimeoutMs=10000;startupGraceMs=10000}}
    }
    [IO.File]::WriteAllText($cfg,(@{schemaVersion=1;checkIntervalMs=500;targets=$targets}|ConvertTo-Json -Depth 10))
    $ownerExe=Join-Path $data 'bin\windows-watchdog.exe'
    Copy-Item -LiteralPath $exe -Destination $ownerExe
    $ownerAction=New-ScheduledTaskAction -Execute $ownerExe -Argument ('--config "'+$cfg+'" --status-file "'+$status+'" --log-file "'+$data+'\watchdog\test.log"')
    Register-ScheduledTask -TaskName $monitor -Action $ownerAction -Trigger $trigger -Principal $principal -Settings $settings -Description 'gameGuide external process watchdog; no automatic self-recovery'|Out-Null
    $rejected=$false
    try { & $install @common -ExecutablePath $exe -ConfigPath $cfg | Out-Null }
    catch { if ($_.Exception.Message -notlike '*Competing startup owner*') {throw};$rejected=$true }
    if (!$rejected) { throw 'Installer accepted duplicate owners' }
    $plan=& $repair @common | ConvertFrom-Json
    if ($plan.targets.Count -ne 2 -or $plan.backupId) {throw 'Invalid preview'}
    Assert-Logons 3
    $applied=& $repair @common -Apply | ConvertFrom-Json
    Assert-Logons 1
    $again=& $repair @common -Apply | ConvertFrom-Json
    if ($again.targets.Count) {throw 'Not idempotent'}
    & $repair @common -Restore $applied.backupId | Out-Null
    Assert-Logons 3
    $liveBackup=& $repair @common -Apply | ConvertFrom-Json
    & $install @common -ExecutablePath $exe -ConfigPath $cfg -StartAtLogon $true |Out-Null
    Assert-Logons 1
    $first=Wait-Healthy
    $source=$first.targets|Where-Object {$_.id -eq 'source'}
    $down=$first.targets|Where-Object {$_.id -eq 'dependent'}
    if ($source.bootstrapAttempts -ne 1 -or $down.bootstrapAttempts -ne 1 -or [DateTimeOffset]$source.lastRecoveryAt -ge [DateTimeOffset]$down.lastRecoveryAt) {throw 'Wrong startup order'}
    & $repair @common -Restore $liveBackup.backupId | Out-Null
    Assert-Logons 3
    & $repair @common -Apply | Out-Null
    Assert-Logons 1
    foreach ($target in $first.targets) {
        $live=Get-Process -Id $target.observation.probe0.pid -ErrorAction Stop
        if ($live.Path -ne $target.observation.probe0.executablePath) {throw 'Live trigger migration changed process identity'}
    }
    & $install @common -ExecutablePath $exe -ConfigPath $cfg -StartAtLogon $false |Out-Null
    Assert-Logons 0
    $second=Wait-Healthy
    if ($second.watchdog.pid -eq $first.watchdog.pid -or @($second.targets|Where-Object {$_.restartAttempts -ne 0}).Count) {throw 'Unexpected target restarts'}
    $result = [ordered]@{duplicateRejected=$true;triggers=@(3,1,3,1,3,1,0);dependencies=$true;stable=$true;session=$session}
    if ($Companion) {
        $taskName = $tag+'-companion'
        $names += $taskName
        $service = Join-Path $data 'bin\windows-companion.exe'
        Copy-Item -LiteralPath (Join-Path $BinaryDir 'windows-companion.exe') -Destination $service
        $setup = Join-Path $ScriptDir 'install-windows-companion.ps1'
        $port = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0)
        $port.Start()
        $skillPort = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0)
        $skillPort.Start()
        New-Item -ItemType Directory -Path (Join-Path $data 'Rules') -Force | Out-Null
        $params = @{DataDir=$data;TaskName=$taskName;WatchdogTaskName=$monitor;HealthPort=$port.LocalEndpoint.Port;LoopbackSkillPort=$skillPort.LocalEndpoint.Port}
        $preview = & $setup @params | ConvertFrom-Json
        if (!$preview.preview -or $preview.changed -or (Test-Path "$data\companion")) { throw 'Companion preview mutated data' }
        $port.Stop()
        $skillPort.Stop()
        $enabled = & $setup @params -Apply | ConvertFrom-Json
        if (!$enabled.changed -or !$enabled.backupId) { throw 'Enable failed' }
        Assert-Logons 0
        $download = "http://127.0.0.1:$($params.LoopbackSkillPort)/v1/skills"
        $catalog = Invoke-RestMethod -Method Get -Uri $download -TimeoutSec 3 -MaximumRedirection 0
        if ($catalog.rules.Count -ne 0) { throw 'Unexpected Skill catalog on empty fixture' }
        $pidBefore = @(Get-Process -Name windows-companion | Where-Object {$_.Path -eq $service})[0].Id
        $candidate = Join-Path $BinaryDir 'windows-companion.exe'
        $hash = (Get-FileHash -LiteralPath $candidate).Hash
        $rejected = $false
        try {
            & $setup @params -Action Update -CandidatePath $candidate -ExpectedSha256 ('0' * 64) | Out-Null
        } catch {
            if ($_.Exception.Message -notlike 'Unexpected Companion candidate*') { throw }
            $rejected = $true
        }
        if (!$rejected) { throw 'Companion update accepted the wrong hash' }
        $check = & $setup @params -Action Update -CandidatePath $candidate -ExpectedSha256 $hash | ConvertFrom-Json
        $same = & $setup @params -Action Update -CandidatePath $candidate -ExpectedSha256 $hash -Apply | ConvertFrom-Json
        if (!$check.preview -or $check.changed -or $same.preview -or $same.changed -or $check.currentPid -ne $pidBefore -or
            $same.currentPid -ne $pidBefore -or $check.watchdogPid -ne $same.watchdogPid) {
            throw 'Companion update preview or identical build disturbed the running installation'
        }
        Stop-ScheduledTask -TaskName $taskName -TaskPath '\'
        $deadline = [DateTime]::UtcNow.AddSeconds(20)
        do {
            Start-Sleep -Milliseconds 250
            $state = Get-Content -LiteralPath $status -Raw | ConvertFrom-Json
            $entry = $state.targets | Where-Object {$_.id -eq 'companion'}
            if ([DateTime]::UtcNow -gt $deadline) { throw 'Companion recovery timeout' }
        } until ($entry.state -eq 'HEALTHY' -and $entry.observation.probe0.pid -ne $pidBefore)
        if ($entry.restartAttempts -ne 2) { throw 'Unexpected restart count' }
        $catalog = Invoke-RestMethod -Method Get -Uri $download -TimeoutSec 3 -MaximumRedirection 0
        if ($catalog.rules.Count -ne 0) { throw 'Unexpected Skill catalog after restart' }
        $same = & $setup @params -Apply | ConvertFrom-Json
        if ($same.changed) { throw 'Companion enable not idempotent' }
        $disabled = & $setup @params -Apply -Action Disable | ConvertFrom-Json
        if (!$disabled.changed -or (Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue)) { throw 'Disable did not remove task' }
        Start-Sleep -Seconds 2
        $final = Wait-Healthy
        if ($final.targets.Count -ne 2) { throw 'Disabled target restored' }
        $result.companion = @{preview=$true; restart=$true; directHTTP=$true; disabled=$true; idempotent=$true; updatePreflight=$true}
    }
    $result | ConvertTo-Json -Compress
} finally {
    foreach ($name in $names) {
        $task=Get-ScheduledTask -TaskName $name -TaskPath '\' -ErrorAction SilentlyContinue
        if ($task -and $task.Actions[0].Execute.StartsWith($data+'\',[StringComparison]::OrdinalIgnoreCase)) {
            Stop-ScheduledTask -InputObject $task -ErrorAction SilentlyContinue
            Unregister-ScheduledTask -InputObject $task -Confirm:$false
        }
    }
    for ($i=0;$i -lt 40;$i++) {
        if (!(Get-Process -Name windows-watchdog,windows-event-stream,windows-companion -ErrorAction SilentlyContinue | Where-Object {$_.Path -and $_.Path.StartsWith($data+'\',[StringComparison]::OrdinalIgnoreCase)})) {break}
        Start-Sleep -Milliseconds 200
    }
    if (Test-Path -LiteralPath $data) { Remove-Item -LiteralPath $data -Recurse -Force }
}
