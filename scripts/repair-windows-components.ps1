# Recover only explicitly selected companions from a verified private runtime.
# A retained full-deployment receipt pins the old file and task identities.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{32}$')][string]$DeploymentId,
    [Parameter(Mandatory)][string]$Targets,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{32}$')][string]$BaselineId,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string]$BaselineSha256,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string]$RuntimeCatalogSha256,
    [ValidatePattern('^[a-f0-9]{32}$')][string]$PreviousId,
    [ValidatePattern('^[a-f0-9]{64}$')][string]$PreviousSha256,
    [ValidateRange(5,300)][int]$TimeoutSeconds = 45,
    [switch]$PreflightOnly
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$root = Join-Path $env:LOCALAPPDATA 'gameGuide\windows-capture-agent'
$configPath = Join-Path $root 'watchdog\config.json'
$statusPath = Join-Path $root 'watchdog\status.json'
$ruleIndex = Join-Path $root 'Rules\active.json'
$transaction = Join-Path $root "deployments\repairs\$DeploymentId"
$session = (Get-Process -Id $PID).SessionId
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$selection = @($Targets.Split(','))
$names = @{
    'action-osd' = 'gameGuide Windows Action OSD'
    'event-web'  = 'gameGuide Windows Event Web'
    'visual-log' = 'gameGuide Windows Visual Log'
    'watchdog'   = 'gameGuide Windows Watchdog'
}
$receipt = [ordered]@{
    schema_version = 1; deployment_id = $DeploymentId; baseline_id = $BaselineId
    baseline_sha256 = $BaselineSha256; runtime_catalog_sha256 = $RuntimeCatalogSha256
    previous_id = $PreviousId; previous_sha256 = $PreviousSha256; repaired_hashes = @{}
    started_at = [DateTime]::UtcNow.ToString('o'); completed_at = $null
    status = 'FAILED'; phase = 'preflight'; validated_only = [bool]$PreflightOnly
    targets = $selection; binaries = @(); restored_tasks = @(); published = $false
    defender_scan_clean = $false; defender_signature = $null; tasks_verified = $false
    config_proposed = $false; config_preserved = $false; healthy = $false
    rollback_performed = $false; rollback_verified = $false; error = $null; rollback_error = $null
}

function Get-Digest([string]$Path) {
    $file = Get-Item -LiteralPath $Path -Force
    if ($file.PSIsContainer -or ($file.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Expected a regular file' }
    return (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant()
}

function Get-Json([string]$Path) {
    return Get-Content -LiteralPath $Path -Raw -Encoding UTF8 | ConvertFrom-Json
}

function Assert-CandidateScan {
    $mp = Get-MpComputerStatus
    if (!$mp.AMServiceEnabled -or !$mp.AntivirusEnabled -or !$mp.RealTimeProtectionEnabled -or $mp.DefenderSignaturesOutOfDate) {
        throw 'A current, active Microsoft Defender is required for this recovery'
    }
    $platform = Join-Path $env:ProgramData 'Microsoft\Windows Defender\Platform'
    $cmd = Get-ChildItem "$platform\$($mp.AMProductVersion)*\MpCmdRun.exe" -File |
        Sort-Object LastWriteTimeUtc -Descending | Select-Object -First 1
    if (!$cmd -or (Get-AuthenticodeSignature $cmd.FullName).Status -ne 'Valid') { throw 'Cannot verify Defender scanner' }
    $receipt.defender_signature = $mp.AntivirusSignatureVersion
    $null = & $cmd.FullName -Scan -ScanType 3 -File $PSScriptRoot 2>&1
    if ($LASTEXITCODE -ne 0) { throw 'Defender scan failed or found a threat' }
    $hits = @(Get-MpThreatDetection | Where-Object { ($_.Resources -join ' ') -match [regex]::Escape($PSScriptRoot) })
    if ($hits.Count) { throw 'Defender detected a staged file. Review protection history.' }
    foreach ($item in $plan) {
        if ((Get-Digest $item.source) -cne $item.record.payload_sha256) { throw 'Candidate changed during scan' }
    }
    $receipt.defender_scan_clean = $true
}

function Get-LocalStatus([string]$Url, [string]$TokenName = '') {
    $headers = @{}
    if ($TokenName) {
        $headers.Authorization = 'Bearer ' + [IO.File]::ReadAllText((Join-Path $root $TokenName)).Trim()
    }
    return Invoke-RestMethod -Uri $Url -Headers $headers -TimeoutSec 5 -MaximumRedirection 0
}

function Assert-Idle {
    $evidence = Get-LocalStatus 'http://127.0.0.1:8792/v1/evidence/status' 'evidence.token'
    if ($evidence.state -notin @('idle', 'completed', 'failed')) { throw 'Evidence is active or unavailable' }
    $rules = Get-LocalStatus 'http://127.0.0.1:8787/v1/rules'
    foreach ($rule in $rules.rules) {
        if ($null -eq $rule.activeInvocations -or $rule.activeInvocations.Count) { throw 'Unexpected active Rule invocation' }
    }
}

function Get-OwnedTask($Item) {
    $registered = @(Get-ScheduledTask -TaskPath '\' -TaskName $Item.task.name -ErrorAction Stop)
    if ($registered.Count -ne 1) { throw 'Ambiguous task registration' }
    $task = $registered[0]
    $account = [string]$task.Principal.UserId
    if ($account -notmatch '^S-\d-') {
        $account = [Security.Principal.NTAccount]::new($account).Translate([Security.Principal.SecurityIdentifier]).Value
    }
    if ($account -ne $identity.User.Value -or $task.Principal.LogonType -ne 'Interactive' -or
        $task.Principal.RunLevel -ne 'Limited' -or $task.Description -cne $Item.task.description -or
        @($task.Actions).Count -ne 1 -or $task.Actions[0].Execute -cne $Item.path -or
        $task.Actions[0].Arguments -cne $Item.task.arguments -or [int]$task.Settings.RestartCount -ne 0 -or
        ($Item.id -ne 'watchdog' -and @($task.Triggers | Where-Object { $null -ne $_ }).Count -ne 0)) {
        throw "Registration differs from the reviewed interactive task for $($Item.id)"
    }
    return $task
}

function Get-OwnedProcess($Item) {
    $running = @(Get-Process -Name ([IO.Path]::GetFileNameWithoutExtension($Item.path)) -ErrorAction SilentlyContinue |
        Where-Object { $_.Path -eq $Item.path })
    if ($running.Count -gt 1 -or ($running.Count -eq 1 -and $running[0].SessionId -ne $session)) {
        throw "Ambiguous process or wrong interactive session for $($Item.id)"
    }
    if ($running.Count) { return $running[0] }
}

function Assert-VisualTask($Item) {
    # Only the exact, previously reviewed installation contract can be restored.
    $argsText = [string]$Item.task.arguments
    $match = [regex]::Match($argsText, '--rule-id "([^"\\/]+\.exe)" --model-base-url (https?://[^\s"?#@]+/v1) ')
    if (!$match.Success) { throw 'Missing approved Visual Log model endpoint or Rule' }
    $rule = $match.Groups[1].Value
    $model = $match.Groups[2].Value
    $expected = @(
        "--config `"$ruleIndex`" --rule-id `"$rule`" --model-base-url $model"
        "--model-api-key-file `"$root\omlx-api.key`" --event-base-url http://127.0.0.1:8788"
        "--event-token-file `"$root\event-api.token`" --status-listen 127.0.0.1:8789"
        "--status-token-file `"$root\visual-log-control.token`" --log-file `"$root\visual-log.jsonl`""
        "--status-file `"$root\visual-log-status.json`""
    ) -join ' '
    if ($expected -cne $argsText -or $Item.task.description -cne 'gameGuide independent passive Visual Log producer; interactive-user session required') {
        throw 'Unsupported Visual Log task arguments or ownership'
    }
    foreach ($name in @('omlx-api.key', 'event-api.token', 'visual-log-control.token')) {
        $token = Get-Item -LiteralPath (Join-Path $root $name)
        if ($token.Length -lt 1 -or $token.Length -gt 4096 -or ($token.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Missing or invalid Visual Log credentials'
        }
    }
    # Validate only local prerequisites. An unavailable model drops a
    # sample and never prevents installation or Evidence recording.
    $uri = [uri]$model
    if (!$uri.IsAbsoluteUri -or !$uri.Host -or $uri.AbsolutePath -cne '/v1' -or
        ![IO.File]::ReadAllText((Join-Path $root 'omlx-api.key')).Trim()) { throw 'Invalid local model configuration' }
    $generation = (Get-Json $ruleIndex).rules.$rule.generation
    if ($generation -cnotmatch '^[0-9a-f]{64}$') { throw 'Visual Log Rule generation is invalid' }
    $version = Join-Path $root "Rules\$rule\versions\$generation"
    $visual = Get-Json (Join-Path $version 'VisualLog\config.json')
    $evidence = Get-Json (Join-Path $version 'Evidence\config.json')
    if ($visual.targetExecutable -ine $rule -or $evidence.targetExecutable -ine $rule -or
        !$evidence.frameTap.name -or $evidence.frameTap.name -cne $visual.evidence.frameTapName) {
        throw 'Visual Log and Evidence do not share the approved Rule and frame tap'
    }
}

function Register-VisualTask($Item) {
    if ($Item.id -cne 'visual-log' -or !$Item.missingTask) { throw 'Task creation is restricted to a missing Visual Log' }
    $principal = New-ScheduledTaskPrincipal -UserId $identity.Name -LogonType Interactive -RunLevel Limited
    $settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
        -StartWhenAvailable -Hidden -ExecutionTimeLimit ([TimeSpan]::Zero) -MultipleInstances IgnoreNew
    $action = New-ScheduledTaskAction -Execute $Item.path -Argument $Item.task.arguments
    $definition = New-ScheduledTask -Action $action -Principal $principal -Settings $settings -Description $Item.task.description
    Register-ScheduledTask -TaskPath '\' -TaskName $Item.task.name -InputObject $definition | Out-Null
    $Item.created = $true
    $null = Get-OwnedTask $Item
    $receipt.restored_tasks += $Item.id
}

function New-RepairItem([string]$Id) {
    $name = "windows-$Id.exe"
    $old = @($baseline.binaries | Where-Object name -ceq $name)
    $artifact = @($catalog.artifacts | Where-Object name -ceq $name)
    if ($old.Count -ne 1 -or $artifact.Count -ne 1 -or $artifact[0].role -cne $Id -or
        $old[0].final_sha256 -cne $old[0].payload_sha256 -or $artifact[0].sha256 -cnotmatch '^[0-9a-f]{64}$') {
        throw "Incomplete artifact mapping for $Id"
    }
    $path = [string]$old[0].path
    if ($path -notin @((Join-Path $root $name), (Join-Path $root "bin\$name"))) { throw "Unexpected installation path for $Id" }
    foreach ($dir in @($root, (Split-Path -Parent $path))) {
        if ((Get-Item -LiteralPath $dir).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Redirected installation' }
    }
    $healthUrl = $null
    if ($Id -ceq 'watchdog') {
        $task = $baseline.final_state.watchdog.task
        if ($task.description -cne 'gameGuide external process watchdog; no automatic self-recovery') { throw 'Unknown Watchdog' }
    } else {
        $prior = @($baseline.final_state.targets | Where-Object id -ceq $Id)
        $target = @($config.targets | Where-Object id -ceq $Id)
        if ($prior.Count -ne 1 -or $target.Count -ne 1) { throw "Ambiguous installed target $Id" }
        $task = $prior[0].task
        $process = @($target[0].probes | Where-Object type -ceq 'process')
        $web = @($target[0].probes | Where-Object type -ceq 'http-json')
        if ($target[0].recovery.scheduledTaskName -cne $task.name -or $target[0].recovery.expectedTaskDescription -cne $task.description -or
            $process.Count -ne 1 -or !$process[0].requireInteractiveSession -or $process[0].executablePath -cne $path -or
            $web.Count -ne 1 -or $web[0].url -cnotmatch '^http://127\.0\.0\.1:[0-9]{1,5}/healthz$' -or
            $web[0].expectedStatusCode -ne 200 -or $web[0].expectedJsonStatus -cne 'ok') {
            throw "Watchdog mapping changed for $Id"
        }
        $healthUrl = $web[0].url
    }
    if ($task.name -cne $names[$Id] -or $task.execute -cne $path) { throw "Unsupported task identity for $Id" }
    $record = [ordered]@{name=$name; previous_sha256=$null; payload_sha256=$artifact[0].sha256; final_sha256=$null}
    $item = [pscustomobject]@{
        id=$Id; path=$path; task=$task; record=$record; url=$healthUrl
        source=(Join-Path $PSScriptRoot $name); backup=(Join-Path $transaction $name)
        candidate=(Join-Path $transaction "$name.next"); missingTask=$false
        previousPID=$null; stopped=$false; replaced=$false; created=$false; started=$false
    }
    if (Test-Path -LiteralPath $path) {
        $record.previous_sha256 = Get-Digest $path
        $expected = $old[0].final_sha256
        if ($receipt.repaired_hashes.ContainsKey($name)) { $expected = $receipt.repaired_hashes[$name] }
        if ($record.previous_sha256 -cne $expected) { throw "Installed file differs from the trusted receipt for $Id" }
    } elseif ($Id -cne 'visual-log') { throw "Missing installed file for $Id" }
    $item.missingTask = $task.name -notin $registeredNames
    $running = Get-OwnedProcess $item
    if ($item.missingTask) {
        if ($Id -cne 'visual-log' -or $running) { throw "Cannot reconstruct missing task for $Id" }
    } else {
        $current = Get-OwnedTask $item
        if (($current.State -eq 'Running') -ne [bool]$running -or $current.State -notin @('Ready','Running')) {
            throw "Task state does not match its process for $Id"
        }
    }
    if ($running) { $item.previousPID = $running.Id }
    if ($Id -ceq 'watchdog' -and !$running) { throw 'Watchdog must be running before repair' }
    if ($Id -ceq 'visual-log') { Assert-VisualTask $item }
    if ($Id -in $selection) {
        if ((Get-Digest $item.source) -cne $record.payload_sha256) { throw "Unverified candidate for $Id" }
        $receipt.binaries += $record
    }
    return $item
}

function Assert-Unchanged {
    if ((Get-Digest $configPath) -cne $configHash -or (Get-Digest $ruleIndex) -cne $ruleHash -or
        (Get-Digest $installedCatalog) -cne $baseline.runtime_catalog_sha256) {
        throw 'Watchdog configuration, Rule selection or base catalog changed'
    }
    $receipt.config_preserved = $true
}

function Stop-OwnedComponent($Item) {
    $task = Get-OwnedTask $Item
    if ($task.State -eq 'Running') {
        Stop-ScheduledTask -TaskName $Item.task.name -TaskPath '\'
        $Item.stopped = $true
    }
    $until = [DateTime]::UtcNow.AddSeconds($TimeoutSeconds)
    do {
        if (!(Get-OwnedProcess $Item)) { return }
        Start-Sleep -Milliseconds 150
    } while ([DateTime]::UtcNow -lt $until)
    throw "Timed out stopping $($Item.id)"
}

function Start-OwnedComponent($Item) {
    $task = Get-OwnedTask $Item
    if ($task.State -eq 'Running') { throw "Competing task start for $($Item.id)" }
    Start-ScheduledTask -TaskName $Item.task.name -TaskPath '\'
    $Item.started = $true
}

function Wait-Component($Item, [bool]$Restoring) {
    $until = [DateTime]::UtcNow.AddSeconds($TimeoutSeconds)
    do {
        $process = Get-OwnedProcess $Item
        if ($process) {
            if ($Restoring) { return }
            if ($Item.id -ceq 'watchdog') {
                $status = Get-Json $statusPath
                if ($status.watchdog.pid -eq $process.Id -and $status.watchdog.state -eq 'IDLE' -and
                    $status.targets.Count -eq $config.targets.Count -and
                    @($status.targets | Where-Object { $_.state -cne 'HEALTHY' -and !($_.id -ceq 'windows-intent' -and $_.state -ceq 'STOPPED') }).Count -eq 0) { return }
            } else {
                try {
                    $health = Get-LocalStatus $Item.url
                    if ($health.status -ceq 'ok') {
                        if ($Item.id -ceq 'visual-log') {
                            $visual = Get-LocalStatus 'http://127.0.0.1:8789/v1/visual-log/status' 'visual-log-control.token'
                            # This passive producer waits for the first Evidence frame.
                            # An idle recorder cannot complete model warmup.
                            if ($visual.state -cin @('active','warming') -and $visual.sessionId -and
                                (Get-NetTCPConnection -State Listen -LocalAddress '127.0.0.1' -LocalPort 8789).OwningProcess -eq $process.Id) { return }
                        } elseif ($health.pid -eq $process.Id -and $health.streamConnected) { return }
                    }
                } catch {
                    # Poll only read-only readiness while the selected process initializes.
                    $lastProbeError = $_.Exception.GetType().Name
                }
            }
        }
        Start-Sleep -Milliseconds 250
    } while ([DateTime]::UtcNow -lt $until)
    throw "Readiness timeout for $($Item.id)"
}

function Publish-Component($Item) {
    if ((Get-Digest $Item.candidate) -cne $Item.record.payload_sha256) { throw "Candidate changed for $($Item.id)" }
    if ($Item.record.previous_sha256) {
        if ((Get-Digest $Item.path) -cne $Item.record.previous_sha256) { throw 'Installed file changed after preflight' }
        [IO.File]::Replace($Item.candidate, $Item.path, $Item.backup)
    } else {
        [IO.File]::Move($Item.candidate, $Item.path)
    }
    $Item.replaced = $true
    if ((Get-Digest $Item.path) -cne $Item.record.payload_sha256) { throw "Publish hash mismatch for $($Item.id)" }
    if ($Item.missingTask) { Register-VisualTask $Item }
}

function Restore-Components {
    $receipt.rollback_performed = $true
    $issues = @()
    # The owner must be stopped until all selected components are back.
    if ($owner.started) { Stop-OwnedComponent $owner }
    foreach ($item in $plan) {
        try {
            if ($item.started -and $item.id -ne 'watchdog') { Stop-OwnedComponent $item }
            if ($item.created) {
                $null = Get-OwnedTask $item
                Unregister-ScheduledTask -TaskPath '\' -TaskName $item.task.name -Confirm:$false
            }
            if (!$item.replaced) { continue }
            if ((Test-Path -LiteralPath $item.path) -and (Get-Digest $item.path) -cne $item.record.payload_sha256) {
                throw 'Refusing to replace an unexpected file during rollback'
            }
            if ($item.record.previous_sha256) {
                if ((Get-Digest $item.backup) -cne $item.record.previous_sha256) { throw 'Invalid rollback copy' }
                [IO.File]::Copy($item.backup, $item.path, $true)
                if ((Get-Digest $item.path) -cne $item.record.previous_sha256) { throw 'Rollback hash mismatch' }
            } elseif (Test-Path -LiteralPath $item.path) {
                Remove-Item -LiteralPath $item.path
            }
        } catch { $issues += "restore $($item.id)" }
    }
    foreach ($item in @($companions) + @($owner)) {
        try {
            if ($item.previousPID -and $item.stopped) {
                if ((Get-Digest $item.path) -cne $item.record.previous_sha256) { throw 'Unverified prior executable' }
                Start-OwnedComponent $item
                Wait-Component $item $true
            }
            if ($item.missingTask -and $item.task.name -in @(Get-ScheduledTask -TaskPath '\' | ForEach-Object TaskName)) {
                throw 'Registration not restored'
            }
        } catch { $issues += "restart $($item.id)" }
    }
    if ($issues.Count) { throw ($issues -join ', ') }
    Assert-Unchanged
    $receipt.rollback_verified = $true
}

function Assert-ReadyForRepair {
    Assert-Idle
    Assert-Unchanged
    $status = Get-Json $statusPath
    if ($status.watchdog.pid -ne $owner.previousPID -or
        [DateTime]::UtcNow.Subtract(([DateTime]$status.watchdog.lastCycleCompletedAt).ToUniversalTime()).TotalSeconds -gt 30) {
        throw 'Watchdog identity or cycle is stale'
    }
    foreach ($target in $config.targets) {
        $observed = @($status.targets | Where-Object id -ceq $target.id)
        if ($observed.Count -ne 1 -or $observed[0].state -eq 'RECOVERING' -or
            ($target.id -notin $selection -and $observed[0].state -cne 'HEALTHY' -and
             !($target.id -ceq 'windows-intent' -and $observed[0].state -ceq 'STOPPED'))) {
            throw "Unexpected concurrent recovery or unhealthy unselected target $($target.id)"
        }
    }
    foreach ($item in @($companions) + @($owner)) {
        $current = Get-OwnedProcess $item
        if (($current -and $current.Id -ne $item.previousPID) -or (!$current -and $item.previousPID)) {
            throw "Process changed during preflight for $($item.id)"
        }
        if (!$item.missingTask) { $null = Get-OwnedTask $item }
    }
}

$mutating = $false
$lock = $null
$guard = $null
try {
    if (!$session -or $selection.Count -ne @($selection | Sort-Object -Unique).Count -or
        @($selection | Where-Object { $_ -cnotin $names.Keys }).Count) { throw 'Invalid repair scope or session' }
    $guard = [Threading.Mutex]::new($false, 'Local\WindowsAgentComponentRepair')
    if (!$guard.WaitOne(0)) { throw 'Another component repair is running' }
    $lock = [IO.File]::Open((Join-Path $root 'watchdog\config.json'), 'Open', 'Read', 'Read')
    $configHash = Get-Digest $configPath
    $ruleHash = Get-Digest $ruleIndex
    $config = Get-Json $configPath
    $baselinePath = Join-Path $root "deployments\binaries\receipts\$BaselineId.json"
    $installedCatalog = Join-Path $root 'bin\windowsagent-release.json'
    $catalogPath = Join-Path $PSScriptRoot 'windowsagent-release.json'
    if ((Get-Digest $baselinePath) -cne $BaselineSha256 -or (Get-Digest $catalogPath) -cne $RuntimeCatalogSha256) {
        throw 'Unverified baseline receipt or new catalog'
    }
    $baseline = Get-Json $baselinePath
    $catalog = Get-Json $catalogPath
    if ($baseline.deployment_id -cne $BaselineId -or $baseline.status -cne 'SUCCEEDED' -or
        !$baseline.published -or !$baseline.final_state.healthy -or !$baseline.task_actions_preserved -or
        $baseline.validated_only -or $baseline.phase -cne 'complete') { throw 'Baseline was not a verified full deployment' }
    if ([bool]$PreviousId -ne [bool]$PreviousSha256) { throw 'Incomplete previous repair identity' }
    if ($PreviousId) {
        $previousPath = Join-Path $root "deployments\repairs\$PreviousId\receipt.json"
        if ((Get-Digest $previousPath) -cne $PreviousSha256) { throw 'Previous repair digest mismatch' }
        $previous = Get-Json $previousPath
        if ($previous.deployment_id -cne $PreviousId -or $previous.status -cne 'SUCCEEDED' -or
            $previous.baseline_id -cne $BaselineId -or $previous.baseline_sha256 -cne $BaselineSha256 -or
            !$previous.healthy -or !$previous.tasks_verified -or !$previous.published -or $previous.validated_only) {
            throw 'Previous repair does not belong to this installation'
        }
        if ($previous.PSObject.Properties['repaired_hashes']) {
            foreach ($property in $previous.repaired_hashes.PSObject.Properties) {
                $receipt.repaired_hashes[$property.Name] = $property.Value
            }
        }
        foreach ($member in $previous.binaries) {
            if ($member.final_sha256 -cne $member.payload_sha256) { throw 'Invalid previous repair hash' }
            $receipt.repaired_hashes[$member.name] = $member.final_sha256
        }
    }
    $registeredNames = @(Get-ScheduledTask -TaskPath '\' | ForEach-Object TaskName)
    $owner = New-RepairItem 'watchdog'
    $companions = @(foreach ($id in $selection) { if ($id -cne 'watchdog') { New-RepairItem $id } })
    $plan = @($companions)
    if ('watchdog' -in $selection) { $plan += $owner }
    Assert-ReadyForRepair
    $receipt.phase = 'scan'
    Assert-CandidateScan
    $receipt.phase = 'recheck'
    Assert-ReadyForRepair
    if ($PreflightOnly) {
        $receipt.status = 'VALIDATED'
    } else {
        $receipt.phase = 'prepare'
        New-Item -Path $transaction -ItemType Directory -ErrorAction Stop | Out-Null
        foreach ($item in $plan) {
            [IO.File]::Copy($item.source, $item.candidate, $false)
            if ((Get-Digest $item.candidate) -cne $item.record.payload_sha256) { throw 'Candidate preparation failed' }
        }
        Assert-ReadyForRepair
        $receipt.phase = 'stop'
        $mutating = $true
        Stop-OwnedComponent $owner
        foreach ($item in $companions) {
            if ($item.previousPID) { Stop-OwnedComponent $item }
        }
        $receipt.phase = 'publish'
        foreach ($item in $plan) { Publish-Component $item }
        $receipt.phase = 'start'
        foreach ($item in $companions) { Start-OwnedComponent $item }
        foreach ($item in $companions) { Wait-Component $item $false }
        $receipt.phase = 'verify'
        Start-OwnedComponent $owner
        Wait-Component $owner $false
        foreach ($item in $plan) {
            $null = Get-OwnedTask $item
            $item.record.final_sha256 = Get-Digest $item.path
            $receipt.repaired_hashes[$item.record.name] = $item.record.final_sha256
            if ($item.record.final_sha256 -cne $item.record.payload_sha256) { throw "Read-back mismatch for $($item.id)" }
        }
        Assert-Unchanged
        $receipt.tasks_verified = $true
        $receipt.healthy = $true
        $receipt.published = $true
        $receipt.status = 'SUCCEEDED'
    }
    $receipt.phase = 'complete'
} catch {
    $receipt.error = "Line $($_.InvocationInfo.ScriptLineNumber): $($_.Exception.Message)"
    if ($mutating) {
        try { Restore-Components; $receipt.status = 'ROLLED_BACK' }
        catch { $receipt.rollback_error = $_.Exception.Message }
    }
} finally {
    if ($lock) { $lock.Dispose() }
    if ($guard) { $guard.Dispose() }
    $receipt.completed_at = [DateTime]::UtcNow.ToString('o')
    $data = $receipt | ConvertTo-Json -Depth 10 -Compress
    $utf8 = [Text.UTF8Encoding]::new($false)
    $local = Join-Path $PSScriptRoot 'deployment-receipt.json'
    [IO.File]::WriteAllText("$local.tmp", $data, $utf8)
    [IO.File]::Move("$local.tmp", $local)
    if ($mutating) { [IO.File]::WriteAllText((Join-Path $transaction 'receipt.json'), $data, $utf8) }
}
if ($receipt.status -notin @('SUCCEEDED','VALIDATED')) { exit 1 }
