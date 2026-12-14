# Exercise the real updater with disposable PE headers and local task mocks.
param([string]$Updater = (Join-Path $PSScriptRoot '..\update-windows-capture-agent.ps1'))
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest
$root = Join-Path ([IO.Path]::GetTempPath()) ('agent-update-fixture-' + [guid]::NewGuid().ToString('N'))
$names = @('windows-capture-agent.exe','windows-wgc-worker.exe','windows-observer.exe','windows-observation-job.exe','windows-observation-script-runner.exe')
function Get-ScheduledTask {
    [pscustomobject]@{ Description = 'gameGuide Go WGC screenshot agent; interactive-user session required'
        Actions = @([pscustomobject]@{Execute=$fixture.Agent})
        State = 'Running' }
}
function Stop-ScheduledTask { $fixture.Stopped = $true }
function Start-ScheduledTask {
    $fixture.Stopped = $false
    $fixture.Starts++
}
function Get-NetTCPConnection {
    if (!$fixture.Stopped) { [pscustomobject]@{OwningProcess=$fixture.ListenerId} }
}
function Get-Process {
    if ($fixture.Starts -eq 1 -and $fixture.Scenario -eq 'missingOwner' -and $fixture.ListenerId -eq 123) {
        $fixture.ListenerId=124
        return
    }
    if ($fixture.Starts -eq 1 -and $fixture.Scenario -eq 'wrongOwner') {
        return [pscustomobject]@{Path='other.exe'; Id=123; SessionId=7}
    }
    return [pscustomobject]@{Path=$fixture.Agent; Id=$fixture.ListenerId; SessionId=7}
}
function Invoke-RestMethod {
    if ($fixture.Scenario -eq 'rollback' -and $fixture.Starts -eq 1) {
        return [pscustomobject]@{status='unavailable'}
    }
    if ($fixture.Scenario -eq 'ownerChanged') { $fixture.ListenerId=124 }
    return [pscustomobject]@{status='ok'}
}
function Write-TestPE([string]$Path, [int]$Type, [byte]$Version) {
    $data=New-Object byte[] 256
    $data[0]=0x4d
    $data[1]=0x5a
    $data[60]=64
    $data[64]=0x50
    $data[65]=0x45
    $data[88]=0x0b
    $data[89]=0x02
    $data[156]=$Type
    $data[255]=$Version
    [IO.File]::WriteAllBytes($Path,$data)
}
function Assert-Installed([int]$Version) {
    foreach ($file in $names) {
        if ([IO.File]::ReadAllBytes((Join-Path $bin $file))[255] -ne $Version) { throw "wrong version for $file" }
    }
    if ($fixture.Stopped) {throw 'left stopped'}
    if (Get-ChildItem -Force -LiteralPath $bin -Filter '*.incoming.exe') {throw 'staging file left behind'}
}
try {
    $scenarios=@('success','invalid','rollback','workerOnly','missingOwner','ownerChanged','wrongOwner')
    foreach ($scenario in $scenarios) {
        $dest=Join-Path $root $scenario
        $bin=Join-Path $dest 'bin'
        $src=Join-Path $dest 'src'
        $null=New-Item -ItemType Directory -Path $bin,$src -Force
        # The updater runs in a child script scope. Share one object with its mocks.
        $fixture=@{
            Scenario=$scenario
            Agent=(Join-Path $bin $names[0])
            Starts=0
            ListenerId=123
            Stopped=$false
        }
        foreach ($file in $names) {
            $pe=if ($file -eq $names[0]) {2} else {3}
            Write-TestPE (Join-Path $src $file) $pe 2
            $v=if ($scenario -eq 'workerOnly' -and $file -ne $names[2]) {2} else {1}
            Write-TestPE (Join-Path $bin $file) $pe $v
        }
        if ($scenario -eq 'invalid') {Write-TestPE (Join-Path $src $names[3]) 2 2}
        $options=@{ExecutablePath=(Join-Path $src $names[0]);DataDir=$dest;TaskName='fixture';Timeout=[timespan]::FromSeconds(2)}
        if ($scenario -eq 'rollback') { $options.Timeout=[timespan]::FromMilliseconds(120) }
        $failure=$null
        try { $reply=& $Updater @options | ConvertFrom-Json } catch { $failure=$_.Exception.Message }
        if ($scenario -eq 'invalid') {
            if ($failure -notmatch 'console subsystem') {throw "unexpected validation result $failure"}
            Assert-Installed 1
        } elseif ($scenario -in @('rollback','wrongOwner')) {
            if ($failure -notmatch 'rollback healthy') {throw "unexpected rollback result $failure"}
            if ($scenario -eq 'wrongOwner' -and $failure -notmatch 'interactive-session agent') {throw 'wrong owner accepted'}
            Assert-Installed 1
        } else {
            if ($failure) {throw $failure}
            if (!$reply.changed -or $reply.session_id -ne 7) {throw 'update result missing'}
            if ($scenario -in @('missingOwner','ownerChanged') -and $reply.process_id -ne 124) {throw 'accepted stale listener'}
            if ($fixture.Starts -ne 1) {throw 'unexpected restart'}
            Assert-Installed 2
            $again=& $Updater @options | ConvertFrom-Json
            if ($again.changed) {throw 'same version caused a restart'}
        }
    }
    @{passed=$scenarios.Count} | ConvertTo-Json -Compress
} finally {
    if (Test-Path -LiteralPath $root) {Remove-Item -LiteralPath $root -Recurse -Force}
}
