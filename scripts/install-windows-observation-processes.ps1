# Installs the resident Evidence control process and passive Visual Log producer as independent interactive-user processes.
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [ValidateNotNullOrEmpty()]
    [string]$RuleId,

    [Parameter(Mandatory = $true)]
    [string]$EvidenceExecutablePath,

    [Parameter(Mandatory = $true)]
    [string]$VisualLogExecutablePath,

    [uri]$VisualLogModelBaseURL,

    [switch]$AllowVisualLogModelBaseURLChange,

    [string]$DataDir = (Join-Path $env:LOCALAPPDATA "gameGuide\windows-capture-agent"),
    [string]$EvidenceTaskName = "gameGuide Windows Evidence Recorder",
    [string]$VisualLogTaskName = "gameGuide Windows Visual Log",
    [string]$EvidenceListen = "127.0.0.1:8792",
    [string]$VisualLogListen = "127.0.0.1:8789",
    [timespan]$Timeout = ([timespan]::FromSeconds(20)),
    [ValidateNotNullOrEmpty()]
    [string]$EvidencePullConfig
)

Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

$evidenceDescription = "gameGuide independent resident Evidence control service; interactive-user session required"
$visualLogDescription = "gameGuide independent passive Visual Log producer; interactive-user session required"

function Get-WindowsPESubsystem {
    param([Parameter(Mandatory = $true)][string]$Path)
    $bytes = [IO.File]::ReadAllBytes($Path)
    if ($bytes.Length -lt 64 -or $bytes[0] -ne 0x4D -or $bytes[1] -ne 0x5A) {
        throw "executable does not have a valid DOS header: $Path"
    }
    $peOffset = [BitConverter]::ToInt32($bytes, 0x3C)
    $optionalOffset = $peOffset + 24
    if ($peOffset -lt 0 -or $optionalOffset + 0x46 -gt $bytes.Length -or `
        $bytes[$peOffset] -ne 0x50 -or $bytes[$peOffset + 1] -ne 0x45 -or `
        $bytes[$peOffset + 2] -ne 0 -or $bytes[$peOffset + 3] -ne 0) {
        throw "executable does not have a valid PE header: $Path"
    }
    return [BitConverter]::ToUInt16($bytes, $optionalOffset + 0x44)
}

function ConvertTo-NativeQuotedArgument {
    param([Parameter(Mandatory = $true)][string]$Value)
    if ($Value.Contains('"')) {
        throw "task arguments must not contain a double quote: $Value"
    }
    return '"' + $Value + '"'
}

function Assert-LoopbackListen {
    param([Parameter(Mandatory = $true)][string]$Value, [Parameter(Mandatory = $true)][string]$Label)
    $match = [regex]::Match($Value, "^127\.0\.0\.1:([0-9]{1,5})$")
    if (-not $match.Success) {
        throw "$Label must use explicit loopback form 127.0.0.1:<port>"
    }
    $port = [int]$match.Groups[1].Value
    if ($port -lt 1 -or $port -gt 65535) {
        throw "$Label port must be between 1 and 65535"
    }
    return $port
}

function Assert-RegularTokenFile {
    param([Parameter(Mandatory = $true)][string]$Path, [Parameter(Mandatory = $true)][string]$Label)
    if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) {
        throw "$Label does not exist: $Path"
    }
    $item = Get-Item -LiteralPath $Path -Force
    if ($item.PSIsContainer -or $item.Length -lt 1 -or $item.Length -gt 4096) {
        throw "$Label must be a regular file between 1 and 4096 bytes: $Path"
    }
}

function Get-TaskArgumentValue {
    param(
        [Parameter(Mandatory = $true)][string]$Arguments,
        [Parameter(Mandatory = $true)][string]$Name
    )
    $pattern = '(?:^|\s)' + [regex]::Escape($Name) + '(?:\s+)(?:"([^"]+)"|(\S+))'
    $matches = [regex]::Matches($Arguments, $pattern)
    if ($matches.Count -ne 1) {
        throw "scheduled task arguments must contain exactly one $Name value"
    }
    if ($matches[0].Groups[1].Success) { return $matches[0].Groups[1].Value }
    return $matches[0].Groups[2].Value
}

function Resolve-VisualLogModelBaseURL {
    param(
        [uri]$Requested,
        [Parameter(Mandatory = $true)][string]$TaskName,
        [Parameter(Mandatory = $true)][string]$Description,
        [string[]]$PreviousDescriptions = @(),
        [Parameter(Mandatory = $true)][bool]$AllowChange
    )
    $task = Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
    $existing = $null
    if ($task) {
        if (($task.Description -ne $Description -and $task.Description -notin $PreviousDescriptions) -or
            @($task.Actions).Count -ne 1) {
            throw "scheduled task '$TaskName' is not owned by the expected process"
        }
        $existingValue = Get-TaskArgumentValue -Arguments ([string]$task.Actions[0].Arguments) `
            -Name "--model-base-url"
        try { $existing = [uri]$existingValue } catch {
            throw "scheduled task '$TaskName' has an invalid --model-base-url value"
        }
    }

    if ($null -eq $Requested) {
        if ($null -eq $existing) {
            throw "VisualLogModelBaseURL is required for the first installation"
        }
        return [ordered]@{ URL = $existing; Source = "preserved" }
    }

    if ($existing -and $Requested.AbsoluteUri.TrimEnd('/') -ne $existing.AbsoluteUri.TrimEnd('/') -and -not $AllowChange) {
        throw "VisualLogModelBaseURL differs from the installed Task; pass -AllowVisualLogModelBaseURLChange to change it explicitly"
    }
    $source = if ($existing -and $Requested.AbsoluteUri.TrimEnd('/') -eq $existing.AbsoluteUri.TrimEnd('/')) {
        "unchanged"
    } elseif ($existing) {
        "changed"
    } else {
        "initial"
    }
    return [ordered]@{ URL = $Requested; Source = $source }
}

function Stop-OwnedTaskProcess {
    param(
        [Parameter(Mandatory = $true)][string]$TaskName,
        [Parameter(Mandatory = $true)][string]$Description,
        [string[]]$PreviousDescriptions = @(),
        [Parameter(Mandatory = $true)][string]$ProcessName,
        [Parameter(Mandatory = $true)][string]$ExecutablePath
    )
    $task = Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
    if ($task) {
        if ($task.Description -ne $Description -and $task.Description -notin $PreviousDescriptions) {
            throw "scheduled task '$TaskName' is not owned by the expected process"
        }
        Stop-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
    }
    $deadline = [DateTime]::UtcNow.Add($Timeout)
    do {
        $running = @(Get-Process -Name $ProcessName -ErrorAction SilentlyContinue |
            Where-Object { $_.Path -eq $ExecutablePath })
        if ($running.Count -eq 0) { return }
        Start-Sleep -Milliseconds 200
    } while ([DateTime]::UtcNow -lt $deadline)
    throw "$ProcessName did not stop before the deployment deadline"
}

function Wait-HealthyProcess {
    param(
        [Parameter(Mandatory = $true)][string]$TaskName,
        [Parameter(Mandatory = $true)][string]$ProcessName,
        [Parameter(Mandatory = $true)][string]$ExecutablePath,
        [Parameter(Mandatory = $true)][uri]$HealthURI
    )
    Start-ScheduledTask -TaskName $TaskName
    $deadline = [DateTime]::UtcNow.Add($Timeout)
    do {
        $process = Get-Process -Name $ProcessName -ErrorAction SilentlyContinue |
            Where-Object { $_.Path -eq $ExecutablePath } |
            Select-Object -First 1
        $health = $null
        try {
            $health = Invoke-RestMethod -Uri $HealthURI -TimeoutSec 2
        } catch {
            $health = $null
        }
        if ($process -and $process.SessionId -ne 0 -and $health -and $health.status -eq "ok") {
            return $process
        }
        Start-Sleep -Milliseconds 250
    } while ([DateTime]::UtcNow -lt $deadline)
    Stop-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
    throw "scheduled task '$TaskName' did not become healthy at $HealthURI"
}

if (-not $env:LOCALAPPDATA) {
    throw "LOCALAPPDATA is required"
}
if ($Timeout -le [timespan]::Zero) {
    throw "Timeout must be positive"
}
$evidencePort = Assert-LoopbackListen -Value $EvidenceListen -Label "EvidenceListen"
$visualLogPort = Assert-LoopbackListen -Value $VisualLogListen -Label "VisualLogListen"
if ($evidencePort -eq $visualLogPort) {
    throw "EvidenceListen and VisualLogListen must use different ports"
}
$sourceEvidence = [IO.Path]::GetFullPath($EvidenceExecutablePath)
$sourceVisualLog = [IO.Path]::GetFullPath($VisualLogExecutablePath)
foreach ($source in @($sourceEvidence, $sourceVisualLog)) {
    if (-not (Test-Path -LiteralPath $source -PathType Leaf)) {
        throw "source executable does not exist: $source"
    }
    if ((Get-WindowsPESubsystem -Path $source) -ne 2) {
        throw "independent process executable must use PE Windows GUI subsystem 2: $source"
    }
}

$resolvedDataDir = [IO.Path]::GetFullPath($DataDir)
$installedEvidence = Join-Path $resolvedDataDir "windows-evidence-recorder.exe"
$installedVisualLog = Join-Path $resolvedDataDir "windows-visual-log.exe"
$rulesRoot = Join-Path $resolvedDataDir "Rules"
$ruleIndex = Join-Path $rulesRoot "active.json"
$index = Get-Content -LiteralPath $ruleIndex -Raw -Encoding UTF8 | ConvertFrom-Json
$matchesById = @($index.rules.PSObject.Properties | Where-Object { $_.Name.ToLowerInvariant() -ceq $RuleId.ToLowerInvariant() })
if ($matchesById.Count -ne 1 -or $RuleId -notmatch '^[^\\/:"<>|?*\x00-\x1f]+\.exe$') { throw "Expected one installed executable Rule" }
$RuleId = $matchesById[0].Name
$generation = $matchesById[0].Value.generation
if ($index.schemaVersion -ne 1 -or $generation -cnotmatch '^[a-f0-9]{64}$') { throw "Missing or invalid active Rule" }
$selected = Join-Path $rulesRoot "$RuleId\versions\$generation"
$evidenceConfig = Join-Path $selected "Evidence\config.json"
$visualLogConfig = Join-Path $selected "VisualLog\config.json"
$evidenceToken = Join-Path $resolvedDataDir "evidence.token"
$visualLogToken = Join-Path $resolvedDataDir "visual-log-control.token"
$eventToken = Join-Path $resolvedDataDir "event-api.token"
$modelToken = Join-Path $resolvedDataDir "omlx-api.key"
foreach ($config in @($evidenceConfig, $visualLogConfig)) {
    if (-not (Test-Path -LiteralPath $config -PathType Leaf)) {
        throw "installed Rule configuration does not exist: $config"
    }
}
$recording = Get-Content -LiteralPath $evidenceConfig -Raw -Encoding UTF8 | ConvertFrom-Json
$visual = Get-Content -LiteralPath $visualLogConfig -Raw -Encoding UTF8 | ConvertFrom-Json
if ($recording.targetExecutable.ToLowerInvariant() -cne $RuleId.ToLowerInvariant() -or
    $visual.targetExecutable.ToLowerInvariant() -cne $RuleId.ToLowerInvariant() -or
    [string]::IsNullOrWhiteSpace($recording.frameTap.name) -or
    $recording.frameTap.name -cne $visual.evidence.frameTapName) {
    throw "Observation configuration must belong to the selected Rule and share one frame tap"
}
Assert-RegularTokenFile -Path $evidenceToken -Label "Evidence token"
Assert-RegularTokenFile -Path $visualLogToken -Label "Visual Log status token"
Assert-RegularTokenFile -Path $eventToken -Label "event stream token"
Assert-RegularTokenFile -Path $modelToken -Label "model API key"

$modelBaseURLResolution = Resolve-VisualLogModelBaseURL `
    -Requested $VisualLogModelBaseURL `
    -TaskName $VisualLogTaskName `
    -Description $visualLogDescription `
    -PreviousDescriptions @(
        "gameGuide independent resident Visual Log control service; interactive-user session required",
        "gameGuide independent on-demand Visual Log; interactive-user session required"
    ) `
    -AllowChange $AllowVisualLogModelBaseURLChange.IsPresent
$resolvedModelBaseURL = [uri]$modelBaseURLResolution.URL
# Model availability is per sample. Installation validates only the local
# configuration, even when the model host is offline or still starting.
if (!$resolvedModelBaseURL.IsAbsoluteUri -or $resolvedModelBaseURL.Scheme -notin @("http", "https") -or
    !$resolvedModelBaseURL.Host -or $resolvedModelBaseURL.Query -or $resolvedModelBaseURL.Fragment -or
    $resolvedModelBaseURL.AbsolutePath -cnotin @("/", "/v1", "/v1/")) {
    throw "VisualLogModelBaseURL must be an absolute HTTP or HTTPS URL with an optional /v1 path"
}
if (![IO.File]::ReadAllText($modelToken).Trim()) { throw "model API key is empty" }

$pullArguments = ""
if ($PSBoundParameters.ContainsKey("EvidencePullConfig")) {
    $pullPath = (Resolve-Path -LiteralPath $EvidencePullConfig -ErrorAction Stop).ProviderPath
    $quotedPullPath = ConvertTo-NativeQuotedArgument $pullPath
    $check = Start-Process -FilePath $sourceEvidence -ArgumentList "--check-pull-config $quotedPullPath" -Wait -PassThru
    if ($check.ExitCode -ne 0) { throw "Evidence pull configuration preflight failed" }
    $pullArguments = " --pull-config $quotedPullPath"
}

Stop-OwnedTaskProcess -TaskName $VisualLogTaskName -Description $visualLogDescription `
    -PreviousDescriptions @(
        "gameGuide independent resident Visual Log control service; interactive-user session required",
        "gameGuide independent on-demand Visual Log; interactive-user session required"
    ) `
    -ProcessName "windows-visual-log" -ExecutablePath $installedVisualLog
Stop-OwnedTaskProcess -TaskName $EvidenceTaskName -Description $evidenceDescription `
    -PreviousDescriptions @("gameGuide independent finite Evidence recorder; interactive-user session required") `
    -ProcessName "windows-evidence-recorder" -ExecutablePath $installedEvidence

Copy-Item -LiteralPath $sourceEvidence -Destination $installedEvidence -Force
Copy-Item -LiteralPath $sourceVisualLog -Destination $installedVisualLog -Force
foreach ($pair in @(@($sourceEvidence, $installedEvidence), @($sourceVisualLog, $installedVisualLog))) {
    if ((Get-FileHash -LiteralPath $pair[0] -Algorithm SHA256).Hash -ne `
        (Get-FileHash -LiteralPath $pair[1] -Algorithm SHA256).Hash) {
        throw "installed executable hash differs from source: $($pair[1])"
    }
}

$identity = [Security.Principal.WindowsIdentity]::GetCurrent().Name
if (-not $identity) {
    throw "could not resolve the current Windows identity"
}
$principal = New-ScheduledTaskPrincipal -UserId $identity -LogonType Interactive -RunLevel Limited
$settingsArguments = @{
    AllowStartIfOnBatteries = $true
    DontStopIfGoingOnBatteries = $true
    StartWhenAvailable = $true
    Hidden = $true
    ExecutionTimeLimit = [timespan]::Zero
    MultipleInstances = "IgnoreNew"
}
$settings = New-ScheduledTaskSettingsSet @settingsArguments

$evidenceArguments = @(
    "--config", (ConvertTo-NativeQuotedArgument $ruleIndex), "--rule-id", (ConvertTo-NativeQuotedArgument $RuleId),
    "--listen", $EvidenceListen,
    "--data-dir", (ConvertTo-NativeQuotedArgument (Join-Path $resolvedDataDir "evidence-data")),
    "--token-file", (ConvertTo-NativeQuotedArgument $evidenceToken)
) -join " "
$evidenceArguments += $pullArguments
$evidenceTask = New-ScheduledTask `
    -Action (New-ScheduledTaskAction -Execute $installedEvidence -Argument $evidenceArguments) `
    -Principal $principal `
    -Settings $settings `
    -Description $evidenceDescription
Register-ScheduledTask -TaskName $EvidenceTaskName -InputObject $evidenceTask -Force | Out-Null

$visualLogArguments = @(
    "--config", (ConvertTo-NativeQuotedArgument $ruleIndex), "--rule-id", (ConvertTo-NativeQuotedArgument $RuleId),
    "--model-base-url", $resolvedModelBaseURL.AbsoluteUri.TrimEnd('/'),
    "--model-api-key-file", (ConvertTo-NativeQuotedArgument $modelToken),
    "--event-base-url", "http://127.0.0.1:8788",
    "--event-token-file", (ConvertTo-NativeQuotedArgument $eventToken),
    "--status-listen", $VisualLogListen,
    "--status-token-file", (ConvertTo-NativeQuotedArgument $visualLogToken),
    "--log-file", (ConvertTo-NativeQuotedArgument (Join-Path $resolvedDataDir "visual-log.jsonl")),
    "--status-file", (ConvertTo-NativeQuotedArgument (Join-Path $resolvedDataDir "visual-log-status.json"))
) -join " "
$visualLogTask = New-ScheduledTask `
    -Action (New-ScheduledTaskAction -Execute $installedVisualLog -Argument $visualLogArguments) `
    -Principal $principal `
    -Settings $settings `
    -Description $visualLogDescription
Register-ScheduledTask -TaskName $VisualLogTaskName -InputObject $visualLogTask -Force | Out-Null

$evidenceProcess = Wait-HealthyProcess `
    -TaskName $EvidenceTaskName `
    -ProcessName "windows-evidence-recorder" `
    -ExecutablePath $installedEvidence `
    -HealthURI ([uri]("http://" + $EvidenceListen + "/healthz"))
$visualLogProcess = Wait-HealthyProcess `
    -TaskName $VisualLogTaskName `
    -ProcessName "windows-visual-log" `
    -ExecutablePath $installedVisualLog `
    -HealthURI ([uri]("http://" + $VisualLogListen + "/healthz"))

[ordered]@{
    evidence = [ordered]@{
        pull_enabled = ($pullArguments.Length -ne 0)
        task_name = $EvidenceTaskName
        task_state = (Get-ScheduledTask -TaskName $EvidenceTaskName).State.ToString()
        trigger_count = @((Get-ScheduledTask -TaskName $EvidenceTaskName).Triggers | Where-Object { $null -ne $_ }).Count
        restart_count = [int](Get-ScheduledTask -TaskName $EvidenceTaskName).Settings.RestartCount
        executable = $installedEvidence
        sha256 = (Get-FileHash -LiteralPath $installedEvidence -Algorithm SHA256).Hash.ToLowerInvariant()
        process_id = $evidenceProcess.Id
        session_id = $evidenceProcess.SessionId
        health = "ok"
    }
    visual_log = [ordered]@{
        mode = "passive"
        task_name = $VisualLogTaskName
        task_state = (Get-ScheduledTask -TaskName $VisualLogTaskName).State.ToString()
        trigger_count = @((Get-ScheduledTask -TaskName $VisualLogTaskName).Triggers | Where-Object { $null -ne $_ }).Count
        restart_count = [int](Get-ScheduledTask -TaskName $VisualLogTaskName).Settings.RestartCount
        executable = $installedVisualLog
        sha256 = (Get-FileHash -LiteralPath $installedVisualLog -Algorithm SHA256).Hash.ToLowerInvariant()
        process_id = $visualLogProcess.Id
        session_id = $visualLogProcess.SessionId
        health = "ok"
        model_base_url = $resolvedModelBaseURL.AbsoluteUri.TrimEnd('/')
        model_base_url_source = $modelBaseURLResolution.Source
    }
    lifecycle_owner = "independent"
    watchdog_managed = $true
} | ConvertTo-Json -Depth 5
