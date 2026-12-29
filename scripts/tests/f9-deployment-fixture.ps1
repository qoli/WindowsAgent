# Shadow only the Windows process operations. The coordinator uses the real
# F9 status, queue, file hashes, heartbeat checks and recovery paths.
param([string]$TestHome, [string]$TestBin)
$env:LOCALAPPDATA = $TestHome
$intentHome = Join-Path $TestHome 'WindowsIntent'
$intentDir = Join-Path $intentHome 'F9'
$intentExe = Join-Path $intentHome 'windows-intent.exe'
$queueDir = Join-Path $intentDir 'queue'
$sessionId = 7
$born = [DateTime]::UtcNow.AddMinutes(-1)
function Write-FixtureHeartbeat {
    $stamp = [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()
    if ($case -eq 'harnessStale') { $stamp -= 40000 }
    $status = @{
        version=1; updatedMs=$stamp; registration='inactive'
        pid=10 + 10*$f9.starts
        remote=@{state='idle'; paused=($case -eq 'harnessPaused')}
        last=@{state='idle'}
        osd=@{phase='idle'}
        queue=@{waiting=0; frames=0; dispatching=0; answering=[int]($case -eq 'harnessQueue')}
    }
    if ($case -eq 'harnessUncertain') { $status.remote.state = 'uncertain' }
    if ($case -eq 'harnessCollecting') { $status.last.state = 'collecting' }
    if ($case -eq 'harnessShown') { $status.osd.phase = 'shown' }
    if ($case -eq 'harnessPreview') { $status.osd.phase = 'suppressed' }
    if ($case -eq 'harness') { $status.registration = 'armed' }
    [IO.File]::WriteAllText((Join-Path $intentDir 'status.json'), ($status | ConvertTo-Json))
}
if ($f9.running) {
    $null = New-Item -ItemType Directory -Path $queueDir -Force
    [IO.File]::WriteAllText($intentExe, 'fixture')
    [IO.File]::WriteAllText((Join-Path $intentDir 'profile.json'), '{}')
    $index = @{version=1; batches=@(@{id=('a'*32);state='ready'})}
    [IO.File]::WriteAllText((Join-Path $intentDir 'index.json'), ($index | ConvertTo-Json -Depth 4))
    $marker = Join-Path $queueDir (('a'*32)+'.done')
    if ($case -eq 'harnessMarker') { [IO.File]::Delete($marker) }
    else { [IO.File]::WriteAllText($marker, '') }
    [IO.File]::Delete((Join-Path $queueDir (('a'*32)+'.dispatching')))
    Write-FixtureHeartbeat
}
function Get-CimInstance {
    param($ClassName, $Filter, $OperationTimeoutSec)
    if (!$f9.running) { return }
    $f9.checks++
    $id = 10 + 10*$f9.starts
    if ($case -eq 'harnessRace' -and $f9.checks -gt 1) { $id++ }
    if ($case -eq 'harnessProfileChange' -and $f9.checks -eq 2) {
        [IO.File]::WriteAllText((Join-Path $intentDir 'profile.json'), 'changed')
    }
    if ($case -eq 'harnessClaimed' -and $f9.checks -eq 2) {
        [IO.File]::Move($marker, (Join-Path $queueDir (('a'*32)+'.dispatching')))
    }
    $exe = if ($case -eq 'harnessWrongOwner') { 'other.exe' } else { $intentExe }
    [pscustomobject]@{Name='windows-intent.exe';ProcessId=$id;ExecutablePath=$exe;SessionId=$sessionId;CreationDate=$born}
    [pscustomobject]@{Name='windows-wgc-worker.exe';ProcessId=($id+1);ParentProcessId=$id;SessionId=$sessionId
        ExecutablePath=(Join-Path $TestBin 'windows-wgc-worker.exe');CreationDate=$born.AddSeconds(1);CommandLine="worker --parent-pid $id"}
}
function Invoke-CimMethod {
    param($InputObject, $MethodName, $OperationTimeoutSec)
    if ($MethodName -ne 'GetOwnerSid') { throw 'unexpected method' }
    return @{ReturnValue=0;Sid=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value}
}
function Start-Process {
    param($FilePath, $ArgumentList, $WindowStyle, [switch]$PassThru, $WorkingDirectory)
    if ($FilePath -ne $intentExe -or $WindowStyle -ne 'Hidden' -or !$PassThru) { throw 'unexpected launch' }
    if ($ArgumentList -eq '--quit') {
        if (!$f9.running -or $f9.taskStops) { throw 'unexpected quit' }
        $f9.running = $false
        $f9.quits++
        if ($case -eq 'harnessAfterQuit') {
            [IO.File]::Move($marker, (Join-Path $queueDir (('a'*32)+'.dispatching')))
        }
        return (New-Object psobject | Add-Member -MemberType ScriptMethod -Name WaitForExit -Value { return $true } -PassThru)
    }
    if ($ArgumentList -or $f9.running) { throw 'unexpected start' }
    if ($case -like 'standalone*') {
        if ($fixture.Stopped -or !$fixture.Starts) { throw 'started F9 before Capture recovered' }
    } elseif ($case -ne 'harnessAfterQuit' -and !$receipt.final_state.healthy) {
        throw 'unexpected start'
    }
    $f9.starts++
    $f9.running = $true
    Write-FixtureHeartbeat
    return [pscustomobject]@{Id=20;HasExited=($case -eq 'harnessRestoreFail')}
}
function Start-Sleep {
    param($Milliseconds)
    Microsoft.PowerShell.Utility\Start-Sleep -Milliseconds $Milliseconds
    if ($f9.starts) { Write-FixtureHeartbeat }
}
