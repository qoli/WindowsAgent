# A same-description fixture deliberately runs the wrong executable.
# Exercise the installed Task Scheduler but never reference a real target.
param([Parameter(Mandatory=$true)][string]$BinaryDir)
$ErrorActionPreference = 'Stop'
$tag = [guid]::NewGuid().ToString('N')
$dir = Join-Path $env:TEMP "wa-identity-$tag"
$session = [Diagnostics.Process]::GetCurrentProcess().SessionId
if (!$session -or !(Get-Process -Name explorer | Where-Object SessionId -eq $session)) { throw 'Requires an interactive session' }
$taskName = "WindowsAgent identity fixture $tag"
$description = "WindowsAgent temporary ownership check $tag"
$registered = $false
New-Item -ItemType Directory -Path $dir | Out-Null
function Get-Fixture {
    $deadline = [DateTime]::UtcNow.AddSeconds(10)
    do {
        $list = @(Get-Process -Name actual -ErrorAction SilentlyContinue | Where-Object { $_.SessionId -eq $session -and $_.Path -ieq $actual })
        if ($list.Count -eq 1) {
            try {
                if ((Invoke-RestMethod -Uri "http://$listen/healthz" -TimeoutSec 1 -MaximumRedirection 0).status -eq 'ok') { return $list[0] }
            } catch {}
        }
        Start-Sleep -Milliseconds 80
    } while ([DateTime]::UtcNow -lt $deadline)
    throw 'Fixture is not healthy'
}
try {
    $actual = Join-Path $dir 'actual.exe'
    $expected = Join-Path $dir 'expected.exe'
    Copy-Item -LiteralPath (Join-Path $BinaryDir 'windows-event-stream.exe') -Destination $actual
    Copy-Item -LiteralPath $actual -Destination $expected
    $socket = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0)
    $socket.Start()
    $listen = '127.0.0.1:' + $socket.LocalEndpoint.Port
    $socket.Stop()
    [IO.File]::WriteAllText("$dir\test.token", [guid]::NewGuid().ToString('N'))
    $argsLine = '--listen '+$listen+' --token-file "'+$dir+'\test.token" --data-dir "'+$dir+'\events" --log-file "'+$dir+'\events.log"'
    $action = New-ScheduledTaskAction -Execute $actual -Argument $argsLine
    $identity = [Security.Principal.WindowsIdentity]::GetCurrent().Name
    $principal = New-ScheduledTaskPrincipal -UserId $identity -LogonType Interactive -RunLevel Limited
    $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -Hidden -ExecutionTimeLimit ([timespan]::FromMinutes(2)) -MultipleInstances IgnoreNew
    Register-ScheduledTask -TaskName $taskName -InputObject (New-ScheduledTask -Action $action -Principal $principal -Settings $settings -Description $description) | Out-Null
    $registered = $true
    Start-ScheduledTask -TaskPath '\' -TaskName $taskName
    $initial = Get-Fixture
    $config = @{schemaVersion=1;checkIntervalMs=300;targets=@(@{
        id='identity-fixture';desiredState='running';startAfterHealthy=@();failureThreshold=2
        probes=@(@{type='process';executablePath=$expected;requireInteractiveSession=$true})
        recovery=@{scheduledTaskName=$taskName;expectedTaskDescription=$description
            maxAttempts=1;attemptWindowMs=30000;backoffMs=1000;actionTimeoutMs=8000;startupGraceMs=1000}
    })}
    [IO.File]::WriteAllText("$dir\config.json",($config | ConvertTo-Json -Depth 10))
    $cmd = '--once --config "'+$dir+'\config.json" --status-file "'+$dir+'\status.json" --log-file "'+$dir+'\wd.jsonl"'
    $wd = Start-Process -FilePath (Join-Path $BinaryDir 'windows-watchdog.exe') -ArgumentList $cmd -WindowStyle Hidden -PassThru -Wait
    if ($wd.ExitCode -ne 0) { throw "Fixture Watchdog exited $($wd.ExitCode)" }
    $final = Get-Fixture
    $status = Get-Content -LiteralPath "$dir\status.json" -Raw | ConvertFrom-Json
    $result = [ordered]@{session=$session;initialHealthy=$true;processUnchanged=(!$initial.HasExited -and $initial.Id -eq $final.Id);state=$status.targets[0].state;reason=($status.targets[0].detail -match 'executable');attempts=$status.targets[0].restartAttempts}
} finally {
    if ($registered) {
        $task = Get-ScheduledTask -TaskPath '\' -TaskName $taskName
        if ($task.Description -cne $description -or $task.Actions[0].Execute -ine $actual) { throw 'Unexpected fixture owner' }
        Stop-ScheduledTask -TaskPath '\' -TaskName $taskName
        $deadline = [DateTime]::UtcNow.AddSeconds(15)
        while ((Get-ScheduledTask -TaskPath '\' -TaskName $taskName).State -eq 'Running') {
            if ([DateTime]::UtcNow -gt $deadline) { throw 'Fixture timeout' }
            Start-Sleep -Milliseconds 100
        }
        Unregister-ScheduledTask -TaskPath '\' -TaskName $taskName -Confirm:$false
    }
    Remove-Item -LiteralPath $dir -Recurse -Force
}
if (!$result.processUnchanged -or $result.state -cne 'REPAIR_REQUIRED' -or !$result.reason) {
    throw "Mismatched task was changed or not identified. State $($result.state)"
}
$result | ConvertTo-Json -Compress
