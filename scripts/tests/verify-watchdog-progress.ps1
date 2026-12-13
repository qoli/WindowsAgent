# Exercise an isolated GUI Watchdog and its real atomic status writer.
# No installed tasks or configuration are used.
param(
    [Parameter(Mandatory=$true)][string]$BinaryDir,
    [string]$Lifecycle = (Join-Path $PSScriptRoot '..\..\internal\assistlifecycle\lifecycle.ps1')
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$session = (Get-Process -Id $PID).SessionId
if (!$session -or !(Get-Process -Name explorer | Where-Object { $_.SessionId -eq $session })) { throw 'Interactive desktop required' }
# Load just the pure inspection function. Do not invoke start or stop.
$tokens = $null
$errors = $null
$tree = [Management.Automation.Language.Parser]::ParseFile($Lifecycle, [ref]$tokens, [ref]$errors)
if ($errors.Count) { throw 'Invalid lifecycle script' }
$fn = $tree.Find({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -ceq 'Get-WatchdogProgress'}, $true)
. ([scriptblock]::Create($fn.Extent.Text))

$dir = Join-Path $env:TEMP ("watchdog-progress-"+[guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $dir | Out-Null
$owner = $null
$service = $null
function Start-Fixture($Name, $Arguments) {
    $binary = Join-Path $dir $Name
    Copy-Item -LiteralPath (Join-Path $BinaryDir $Name) -Destination $binary
    Start-Process -FilePath $binary -ArgumentList $Arguments -WindowStyle Hidden -PassThru
}
function Assert-Progress($Expected) {
    [IO.File]::WriteAllText($copy, ($snapshot | ConvertTo-Json -Depth 10))
    $actual = Get-WatchdogProgress $owners $config $copy
    if ($actual -cne $Expected) { throw "Expected $Expected, observed $actual" }
}
try {
    $socket = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback,0)
    $socket.Start()
    $listen = '127.0.0.1:' + $socket.LocalEndpoint.Port
    $socket.Stop()
    [IO.File]::WriteAllText("$dir\test.token", [guid]::NewGuid().ToString('N'))
    $service = Start-Fixture 'windows-event-stream.exe' ('--listen '+$listen+' --token-file "'+$dir+'\test.token" --data-dir "'+$dir+'\events" --log-file "'+$dir+'\events.log"')
    $config = [pscustomobject]@{schemaVersion=1;checkIntervalMs=250;targets=@([pscustomobject]@{
        id='fixture';desiredState='running';startAfterHealthy=@();failureThreshold=2
        probes=@([pscustomobject]@{type='process';executablePath=$service.Path;requireInteractiveSession=$true})
        recovery=@{scheduledTaskName="Absent $([guid]::NewGuid())";expectedTaskDescription='absent'
            maxAttempts=1;attemptWindowMs=30000;backoffMs=1000;actionTimeoutMs=3000;startupGraceMs=1000}
    })}
    [IO.File]::WriteAllText("$dir\config.json",($config | ConvertTo-Json -Depth 10))
    $status = "$dir\status.json"
    $copy = "$dir\copy.json"
    $owner = Start-Fixture 'windows-watchdog.exe' ('--config "'+$dir+'\config.json" --status-file "'+$status+'" --log-file "'+$dir+'\log.jsonl"')
    $owners = @([pscustomobject]@{SessionId=$owner.SessionId;ProcessId=$owner.Id;Path=$owner.Path})
    $limit = [DateTime]::UtcNow.AddSeconds(10)
    do {
        Start-Sleep -Milliseconds 80
        if ($owner.HasExited -or $service.HasExited) { throw 'Unexpected fixture exit' }
        $state = Get-WatchdogProgress $owners $config $status
        if ([DateTime]::UtcNow -gt $limit) { throw "No ready snapshot, last state $state" }
    } until ($state -ceq 'HEALTHY')
    $snapshot = Get-Content -LiteralPath $status -Raw | ConvertFrom-Json
    Start-Sleep -Milliseconds 3100
    Assert-Progress 'STALE'
    $lock = [IO.File]::Open($status, 'Open', 'Read', 'Read')
    try {
        $snapshot = Get-Content -LiteralPath $status -Raw | ConvertFrom-Json
        if ($snapshot.watchdog.state -cne 'IDLE') { throw 'Expected a completed cycle' }
        Assert-Progress 'HEALTHY'
        if ((Get-WatchdogProgress $owners $config $copy ([DateTimeOffset]::UtcNow)) -cne 'WAITING') { throw 'Old cycle accepted' }
        $snapshot.watchdog.state = 'OBSERVING'
        Assert-Progress 'OBSERVING'
        $snapshot.watchdog.state = 'IDLE'
        $snapshot.targets += @($snapshot.targets[0])
        Assert-Progress 'INVALID'
        $snapshot.targets = @($snapshot.targets[0])
        $snapshot.watchdog.startedAt = [DateTime]::UtcNow.AddDays(-1).ToString('o')
        Assert-Progress 'INVALID'
        if (!$owner.WaitForExit(4500) -or $owner.ExitCode -eq 0) { throw 'Lock did not cause explicit failure' }
        if (!(Select-String -LiteralPath "$dir\log.jsonl" -SimpleMatch 'watchdog_stopped_on_error')) { throw 'Exit not recorded' }
        if ((Get-WatchdogProgress @() $config $status) -cne 'STOPPED') { throw 'Exit not detected' }
        if ($service.HasExited) { throw 'Status lock stopped the monitored service' }
    } finally { $lock.Dispose() }
    [ordered]@{healthy=$true;priorCycleRejected=$true;incompleteRejected=$true;wrongSetRejected=$true;oldProcessRejected=$true;lockedExit=$owner.ExitCode;stopped=$true;serviceUnaffected=$true} | ConvertTo-Json -Compress
} finally {
    foreach ($p in @($owner,$service)) {
        if ($null -ne $p -and !$p.HasExited) { $p.Kill(); $p.WaitForExit() }
    }
    Remove-Item -LiteralPath $dir -Recurse -Force
}
