# Preview or remove only redundant current-user logon triggers. No task is
# started, stopped, deleted, or recreated from an untrusted backup definition.
[CmdletBinding(DefaultParameterSetName='Preview')]
param(
    [string]$DataDir = (Join-Path $env:LOCALAPPDATA 'gameGuide\windows-capture-agent'),
    [string]$TaskName = 'gameGuide Windows Watchdog',
    [Parameter(Mandatory=$true, ParameterSetName='Apply')][switch]$Apply,
    [Parameter(Mandatory=$true, ParameterSetName='Restore')][ValidatePattern('^[a-f0-9]{32}$')][string]$Restore
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function Resolve-AccountSID([string]$Account) {
    if (!$Account) { throw 'Task must specify the interactive user' }
    if ($Account -match '^S-\d-') { return $Account }
    return [Security.Principal.NTAccount]::new($Account).Translate([Security.Principal.SecurityIdentifier]).Value
}
function Get-OwnedTask([string]$Name, [string]$Description, [string]$Executable) {
    if (!$Name -or $Name -match '[\\/*?\[\]]') { throw 'Expected an exact root task name' }
    $task = Get-ScheduledTask -TaskPath '\' -TaskName $Name -ErrorAction Stop
    $intent = $Name -ceq 'gameGuide Windows Intent' -and $Description -ceq 'gameGuide interactive Windows Intent F9' -and
        !$task.Actions[0].Arguments -and $Executable -ieq (Join-Path $env:LOCALAPPDATA 'WindowsIntent\windows-intent.exe')
    if ($task.Description -cne $Description -or @($task.Actions).Count -ne 1 -or
        $task.Actions[0].Execute -ine $Executable -or (!$intent -and !$Executable.StartsWith($prefix,[StringComparison]::OrdinalIgnoreCase)) -or
        $task.Principal.LogonType -ne 'Interactive' -or (Resolve-AccountSID $task.Principal.UserId) -ne $sid -or
        [int]$task.Settings.RestartCount -ne 0 -or !$task.Settings.Enabled -or !$task.Settings.AllowDemandStart) {
        throw "Unexpected task owner, action or recovery policy for $Name"
    }
    return $task
}
function Get-Definition([string]$Name) {
    return [xml](Export-ScheduledTask -TaskPath '\' -TaskName $Name -ErrorAction Stop)
}
function Test-SingleLogon([xml]$Xml) {
    $nodes = @($Xml.SelectNodes("/*[local-name()='Task']/*[local-name()='Triggers']/*"))
    if (!$nodes.Count) { return $false }
    if ($nodes.Count -ne 1 -or $nodes[0].LocalName -cne 'LogonTrigger' -or
        (Resolve-AccountSID $nodes[0].UserId) -ne $sid) {
        throw 'Refusing to change nonstandard triggers'
    }
    return $true
}
function Get-FixedDefinition([xml]$Xml) {
    $copy = $Xml.Clone()
    $node = $copy.SelectSingleNode("/*[local-name()='Task']/*[local-name()='Triggers']")
    if ($node) { [void]$node.ParentNode.RemoveChild($node) }
    return $copy.OuterXml
}
function Write-VerifiedDefinition([string]$Name, [xml]$Xml) {
    Register-ScheduledTask -TaskPath '\' -TaskName $Name -Xml $Xml.OuterXml -Force -ErrorAction Stop | Out-Null
    $read = Get-Definition $Name
    if ((Get-FixedDefinition $read) -cne (Get-FixedDefinition $Xml) -or
        (Test-SingleLogon $read) -ne (Test-SingleLogon $Xml)) { throw "Trigger read-back mismatch for $Name" }
}

$root = [IO.Path]::GetFullPath($DataDir)
$prefix = $root.TrimEnd('\') + '\'
$sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$watchdog = Get-OwnedTask $TaskName 'gameGuide external process watchdog; no automatic self-recovery' (Join-Path $root 'bin\windows-watchdog.exe')
$configPath = Join-Path $root 'watchdog\config.json'
if (!$watchdog.Actions[0].Arguments.StartsWith(('--config "' + $configPath + '" '),[StringComparison]::OrdinalIgnoreCase)) {
    throw 'Watchdog configuration path mismatch'
}
$logon = Test-SingleLogon (Get-Definition $TaskName)
$configHash = (Get-FileHash -LiteralPath $configPath).Hash
$config = Get-Content -LiteralPath $configPath -Raw -Encoding UTF8 | ConvertFrom-Json
if ($config.schemaVersion -ne 1 -or @($config.targets).Count -eq 0) { throw 'Missing installed targets' }
$changes = @()
$seen = @{}
$backupRoot = Join-Path $root 'watchdog\startup-backups'
$backupId = $null
if ($Restore) {
    $backup = Get-Content -LiteralPath (Join-Path $backupRoot ($Restore+'.json')) -Raw -Encoding UTF8 | ConvertFrom-Json
    if ($backup.configHash -cne $configHash) { throw 'Target configuration changed since backup' }
}
foreach ($target in $config.targets) {
    $name = [string]$target.recovery.scheduledTaskName
    if ($seen.ContainsKey($name) -or $name -ieq $TaskName) { throw "Duplicate or self-owned task $name" }
    $seen[$name] = $true
    $probe = @($target.probes | Where-Object { $_.type -ceq 'process' })
    if ($probe.Count -ne 1) { throw "Expected a single exact process probe for $name" }
    $exe = [IO.Path]::GetFullPath([string]$probe[0].executablePath)
    $null = Get-OwnedTask $name $target.recovery.expectedTaskDescription $exe
    $before = Get-Definition $name
    $hasTrigger = Test-SingleLogon $before
    $next = $before.Clone()
    $triggers = $next.SelectSingleNode("/*[local-name()='Task']/*[local-name()='Triggers']")
    if ($Restore) {
        $saved = @($backup.tasks | Where-Object { $_.name -ceq $name })
        if (!$saved.Count) { continue }
        $original = [xml]$saved[0].definition
        if ($saved.Count -ne 1 -or $hasTrigger -or !(Test-SingleLogon $original) -or
            (Get-FixedDefinition $before) -cne (Get-FixedDefinition $original)) { throw "Cannot restore changed task $name" }
        if (!$triggers) {
            $triggers = $next.CreateElement('Triggers',$next.DocumentElement.NamespaceURI)
            [void]$next.DocumentElement.AppendChild($triggers)
        }
        $node = $original.SelectSingleNode("//*[local-name()='LogonTrigger']")
        [void]$triggers.AppendChild($next.ImportNode($node,$true))
    } else {
        if (!$hasTrigger) { continue }
        $triggers.RemoveAll()
    }
    $changes += [pscustomobject]@{name=$name; id=$target.id; before=$before; next=$next}
}
if ($Restore -and $changes.Count -ne @($backup.tasks).Count) { throw 'Restore target set mismatch' }
if (($Apply -or $Restore) -and $changes.Count) {
    $backupId = [guid]::NewGuid().ToString('N')
    New-Item -ItemType Directory -Path $backupRoot -Force | Out-Null
    $saved = @{configHash=$configHash;tasks=@($changes|ForEach-Object { @{name=$_.name; definition=$_.before.OuterXml} })}
    [IO.File]::WriteAllText((Join-Path $backupRoot ($backupId+'.json')),($saved|ConvertTo-Json -Depth 6),[Text.UTF8Encoding]::new($false))
    $attempted = @()
    try {
        foreach ($edit in $changes) {
            if ((Get-FileHash -LiteralPath $configPath).Hash -cne $configHash -or
                (Get-Definition $edit.name).OuterXml -cne $edit.before.OuterXml) { throw 'Configuration or task changed during migration' }
            $attempted = @($edit) + $attempted
            Write-VerifiedDefinition $edit.name $edit.next
        }
    } catch {
        $failure = $_.Exception.Message
        foreach ($edit in $attempted) {
            try { Write-VerifiedDefinition $edit.name $edit.before }
            catch { $failure += " rollback failed for $($edit.name): $($_.Exception.Message)" }
        }
        throw $failure
    }
}
[ordered]@{mode=$PSCmdlet.ParameterSetName;watchdogLogon=$logon;targets=@($changes|ForEach-Object {$_.id});backupId=$backupId}|ConvertTo-Json -Compress
