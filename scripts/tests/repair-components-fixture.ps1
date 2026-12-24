Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$session = (Get-Process -Id $PID).SessionId
$root = $PSScriptRoot
$TimeoutSeconds = 5
$receipt = @{rollback_verified=$false; rollback_performed=$false; restored_tasks=@()}
$state = @{}
$owner = [pscustomobject]@{id='watchdog'; started=$false; previousPID=1; stopped=$false; missingTask=$false}
# REPAIR_FUNCTIONS

function Assert-Unchanged { }
function Get-OwnedProcess($Item) {
    if ($state[$Item.id].State -eq 'Running') { return @{Id=42; SessionId=$session} }
}
function Get-ScheduledTask($TaskPath, $TaskName, $ErrorAction) {
    if ($TaskName) { return $state[$TaskName] }
    return $state.Values
}
function Start-ScheduledTask($TaskName, $TaskPath) { $state[$TaskName].State = 'Running' }
function Stop-ScheduledTask($TaskName, $TaskPath) { $state[$TaskName].State = 'Ready' }
function Unregister-ScheduledTask($TaskName, $TaskPath, $Confirm) { $state.Remove($TaskName) }
function New-ScheduledTaskPrincipal($UserId, $LogonType, $RunLevel) {
    return @{UserId=$UserId; LogonType=$LogonType; RunLevel=$RunLevel}
}
function New-ScheduledTaskSettingsSet([switch]$AllowStartIfOnBatteries, [switch]$DontStopIfGoingOnBatteries,
    [switch]$StartWhenAvailable, [switch]$Hidden, $ExecutionTimeLimit, $MultipleInstances) {
    return @{RestartCount=0}
}
function New-ScheduledTaskAction($Execute, $Argument) { return @{Execute=$Execute; Arguments=$Argument} }
function New-ScheduledTask($Action, $Principal, $Settings, $Description) {
    return @{Actions=@($Action); Principal=$Principal; Settings=$Settings; Triggers=@(); Description=$Description; State='Ready'}
}
function Register-ScheduledTask($TaskPath, $TaskName, $InputObject) {
    if ($state.ContainsKey($TaskName)) { throw 'Would overwrite an existing task' }
    $InputObject.TaskName = $TaskName
    $state[$TaskName] = $InputObject
}

function New-FixtureItem($Id, $Missing) {
    $path = Join-Path $root "$Id.exe"
    $next = "$path.next"
    [IO.File]::WriteAllText($next, 'new')
    $item = [pscustomobject]@{
        id=$Id; path=$path; candidate=$next; backup="$path.bak"; record=@{previous_sha256=$null; payload_sha256=(Get-Digest $next)}
        task=@{name=$Id; description='fixture'; arguments='approved'}
        missingTask=$Missing; previousPID=$null; stopped=$false; started=$false; replaced=$false; created=$false
    }
    if (!$Missing) {
        [IO.File]::WriteAllText($path,'original')
        $item.record.previous_sha256 = Get-Digest $path
        $item.previousPID = 42
        $task = New-ScheduledTask -Action (New-ScheduledTaskAction $path 'approved') -Description 'fixture' -Settings @{RestartCount=0} -Principal (New-ScheduledTaskPrincipal $identity.Name 'Interactive' 'Limited')
        $task.State = 'Running'
        Register-ScheduledTask '\' $Id $task
    }
    return $item
}

function Assert-Rejected([scriptblock]$Operation, [string]$Pattern) {
    try { & $Operation } catch {
        if ($_.Exception.Message -notlike "*$Pattern*") { throw }
        return
    }
    throw "Expected failure: $Pattern"
}

$web = New-FixtureItem 'event-web' $false
$visual = New-FixtureItem 'visual-log' $true
$plan = @($web,$visual)
$companions = $plan
$state['event-web'].Actions[0].Arguments = 'changed'
Assert-Rejected { Stop-OwnedComponent $web } 'Registration differs'
if ($state['event-web'].State -ne 'Running') { throw 'Stopped unexpected task' }
$state['event-web'].Actions[0].Arguments = 'approved'
Assert-Rejected { Register-VisualTask $web } 'restricted'
[IO.File]::WriteAllText($web.candidate,'drift')
Assert-Rejected { Publish-Component $web } 'Candidate changed'
[IO.File]::WriteAllText($web.candidate,'new')
Stop-OwnedComponent $web
foreach ($item in $plan) {
    Publish-Component $item
    Start-OwnedComponent $item
    if ((Get-Digest $item.path) -ne $item.record.payload_sha256 -or $state[$item.id].State -ne 'Running') { throw 'Publish failed' }
}
if (!$visual.created -or !$web.replaced -or $state['visual-log'].Principal.RunLevel -ne 'Limited') { throw 'Wrong registration' }
# Simulate a failed readiness check. The pre-existing task must run its
# original bytes; the new task and previously absent executable must be gone.
Restore-Components
if (!$receipt.rollback_verified -or (Test-Path $visual.path) -or $state.ContainsKey('visual-log') -or
    (Get-Digest $web.path) -ne $web.record.previous_sha256 -or $state['event-web'].State -ne 'Running') {
    throw 'Rollback did not restore exact prior state'
}
'repair transactions verified'
