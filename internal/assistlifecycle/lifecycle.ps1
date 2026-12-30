Set-StrictMode -Version Latest
$ErrorActionPreference = "Stop"

$action = [string]$env:WINDOWSAGENT_LIFECYCLE_ACTION
if ($action -cnotin @("inspect", "start", "stop")) { throw "unsupported lifecycle action: $action" }
if (-not $env:LOCALAPPDATA) { throw "LOCALAPPDATA is required" }
$dataDir = [IO.Path]::GetFullPath([string]$env:WINDOWSAGENT_INSTALL_DATA_DIR)
$expectedRoot = [IO.Path]::GetFullPath((Join-Path $env:LOCALAPPDATA "gameGuide\windows-capture-agent"))
if ($dataDir -cne $expectedRoot) { throw "lifecycle data directory must equal the current user's WindowsAgent directory" }

$binDir = Join-Path $dataDir "bin"
$catalogPath = Join-Path $binDir "windowsagent-release.json"
$configPath = Join-Path $dataDir "watchdog\config.json"
$statusPath = Join-Path $dataDir "watchdog\status.json"
$watchdogTaskName = "gameGuide Windows Watchdog"
$watchdogDescription = "gameGuide external process watchdog; no automatic self-recovery"
$watchdogExecutable = Join-Path $binDir "windows-watchdog.exe"
$tailscaleStatusPath = Join-Path $dataDir "tailscale\status.json"
$tailscaleExecutable = Join-Path $binDir "windows-tailscale-adapter.exe"

function Get-ExactPathProcesses([string[]]$Paths) {
    $wanted = @{}
    foreach ($path in $Paths) {
        if ([string]::IsNullOrWhiteSpace($path)) { continue }
        $wanted[[IO.Path]::GetFullPath($path)] = $true
    }
    $matches = @()
    foreach ($process in @(Get-Process -ErrorAction SilentlyContinue)) {
        $path = $null
        try { $path = $process.Path } catch { continue }
        if (-not $path) { continue }
        $full = [IO.Path]::GetFullPath($path)
        if ($wanted.ContainsKey($full)) {
            $matches += [pscustomobject]@{
                Name = [IO.Path]::GetFileName($full)
                Path = $full
                ProcessId = [int]$process.Id
                SessionId = [int]$process.SessionId
            }
        }
    }
    return @($matches)
}

function Get-WatchdogProgress($Owners, $Config, [string]$StatusPath, [DateTimeOffset]$After = [DateTimeOffset]::MinValue) {
    # The caller has already matched the installed executable path. A live
    # process alone cannot establish progress or successful startup.
    if ($Owners.Count -eq 0) { return "STOPPED" }
    if ($Owners.Count -ne 1 -or $Owners[0].SessionId -ne [Diagnostics.Process]::GetCurrentProcess().SessionId -or
        $Owners[0].SessionId -eq 0 -or $null -eq $Config) { return "INVALID" }
    try {
        $process = Get-Process -Id $Owners[0].ProcessId -ErrorAction Stop
        if ($process.Path -ine $Owners[0].Path) { return "INVALID" }
        $launch = $process.StartTime.ToUniversalTime()
        $file = [IO.File]::Open($StatusPath, 'Open', 'Read', [IO.FileShare]::ReadWrite -bor [IO.FileShare]::Delete)
        try {
            $reader = [IO.StreamReader]::new($file, [Text.Encoding]::UTF8)
            try { $status = $reader.ReadToEnd() | ConvertFrom-Json -ErrorAction Stop }
            finally { $reader.Dispose() }
        } finally { $file.Dispose() }
        $owner = $status.watchdog
        $now = [DateTimeOffset]::UtcNow
        $started = [DateTimeOffset]$owner.startedAt
        $cycle = [DateTimeOffset]$owner.lastCycleStartedAt
        if ($status.schemaVersion -ne 1 -or $owner.pid -ne $process.Id -or $started -lt $launch -or
            $cycle -lt $started -or $cycle -gt $now -or $process.HasExited) { return "INVALID" }
        $targets = @($Config.targets)
        $actual = @($status.targets)
        if ($targets.Count -lt 1 -or $targets.Count -ne $actual.Count -or
            (@($actual.id | Sort-Object) -join ",") -cne (@($targets.id | Sort-Object) -join ",")) { return "INVALID" }
        $budget = 3 * [long]$Config.checkIntervalMs + 2000
        foreach ($target in $targets) {
            foreach ($probe in $target.probes) {
                if ($probe.type -ceq "http-json") { $budget += [long]$probe.timeoutMs }
            }
        }
        if ($owner.state -ceq "STOPPED") { return "STOPPED" }
        if ($owner.state -ceq "OBSERVING") {
            if (($now - $cycle).TotalMilliseconds -gt $budget) { return "STALE" }
            return "OBSERVING"
        }
        $completed = [DateTimeOffset]$owner.lastCycleCompletedAt
        if ($owner.state -cne "IDLE" -or $completed -lt $cycle -or $completed -gt $now) { return "INVALID" }
        if (($now - $completed).TotalMilliseconds -gt $budget) { return "STALE" }
        if ($cycle -lt $After) { return "WAITING" }
        foreach ($target in $actual) {
            if ($target.state -cne "HEALTHY" -and !($target.id -ceq "windows-intent" -and $target.state -ceq "STOPPED")) { return "NOT_READY" }
            $observed = [DateTimeOffset]$target.lastObservedAt
            if ($observed -lt $cycle -or $observed -gt $completed) { return "INVALID" }
        }
        return "HEALTHY"
    } catch { return "UNAVAILABLE" }
}


function Wait-PathsStopped([string[]]$Paths, [int]$Seconds, [bool]$ForceAfterTimeout) {
    $deadline = [DateTime]::UtcNow.AddSeconds($Seconds)
    do {
        $running = @(Get-ExactPathProcesses -Paths $Paths)
        if ($running.Count -eq 0) { return }
        Start-Sleep -Milliseconds 250
    } while ([DateTime]::UtcNow -lt $deadline)
    if ($ForceAfterTimeout) {
        foreach ($process in $running) { Stop-Process -Id $process.ProcessId -Force -ErrorAction Stop }
        $forceDeadline = [DateTime]::UtcNow.AddSeconds(10)
        do {
            $running = @(Get-ExactPathProcesses -Paths $Paths)
            if ($running.Count -eq 0) { return }
            Start-Sleep -Milliseconds 250
        } while ([DateTime]::UtcNow -lt $forceDeadline)
    }
    $identities = @($running | ForEach-Object { "$($_.Name) pid=$($_.ProcessId)" }) -join ", "
    throw "verified WindowsAgent processes did not stop: $identities"
}

function Read-TailscaleState {
    if (-not (Test-Path -LiteralPath $tailscaleStatusPath -PathType Leaf)) { return "DISABLED" }
    $status = Get-Content -LiteralPath $tailscaleStatusPath -Raw -Encoding UTF8 | ConvertFrom-Json -ErrorAction Stop
    if ([int]$status.schemaVersion -ne 1) { throw "TailscaleAdapter status identity is invalid" }
    return [string]$status.state
}

function Stop-TailscaleAdapter {
    if (-not (Test-Path -LiteralPath $tailscaleStatusPath -PathType Leaf)) {
        Wait-PathsStopped -Paths @($tailscaleExecutable) -Seconds 1 -ForceAfterTimeout $false
        return
    }
    $status = Get-Content -LiteralPath $tailscaleStatusPath -Raw -Encoding UTF8 | ConvertFrom-Json -ErrorAction Stop
    if ([int]$status.schemaVersion -ne 1) { throw "TailscaleAdapter status identity is invalid" }
    $adapterProcesses = @(Get-ExactPathProcesses -Paths @($tailscaleExecutable))
    if ([bool]$status.enabled) {
        if ($adapterProcesses.Count -eq 0) { throw "TailscaleAdapter status is enabled but its verified process is absent" }
        $stopFile = Join-Path $dataDir "tailscale\stop.request"
        [IO.File]::WriteAllText($stopFile, "stop`n", [Text.UTF8Encoding]::new($false))
        $deadline = [DateTime]::UtcNow.AddSeconds(20)
        do {
            Start-Sleep -Milliseconds 250
            $status = Get-Content -LiteralPath $tailscaleStatusPath -Raw -Encoding UTF8 | ConvertFrom-Json -ErrorAction Stop
            if (-not [bool]$status.enabled -and [string]$status.state -ceq "DISABLED") { break }
        } while ([DateTime]::UtcNow -lt $deadline)
        if ([bool]$status.enabled -or [string]$status.state -cne "DISABLED") {
            throw "TailscaleAdapter did not confirm logout and DISABLED state"
        }
    }
    Wait-PathsStopped -Paths @($tailscaleExecutable) -Seconds 20 -ForceAfterTimeout $false
}

$installed = Test-Path -LiteralPath $catalogPath -PathType Leaf
if (-not $installed) {
    if ($action -cne "inspect") { throw "installed release catalog is missing; run Install or Repair" }
    [ordered]@{
        installed = $false
        version = ""
        watchdogInstalled = $false
        watchdogRunning = $false
        watchdogStartAtSignIn = $false
        processes = @()
        tailscaleState = (Read-TailscaleState)
    } | ConvertTo-Json -Depth 6 -Compress
    exit 0
}

$catalog = Get-Content -LiteralPath $catalogPath -Raw -Encoding UTF8 | ConvertFrom-Json -ErrorAction Stop
if ([int]$catalog.schemaVersion -ne 1 -or [string]$catalog.target -cne "windows-amd64") { throw "installed release catalog identity is invalid" }
foreach ($artifact in @($catalog.artifacts)) {
    $name = [string]$artifact.name
    if ([string]::IsNullOrWhiteSpace($name) -or [IO.Path]::GetFileName($name) -cne $name -or -not $name.EndsWith(".exe", [StringComparison]::Ordinal)) {
        throw "installed release artifact name is unsafe: $name"
    }
}
$config = $null
$targets = @()
if (Test-Path -LiteralPath $configPath -PathType Leaf) {
    $config = Get-Content -LiteralPath $configPath -Raw -Encoding UTF8 | ConvertFrom-Json -ErrorAction Stop
    if ([int]$config.schemaVersion -ne 1 -or @($config.targets).Count -eq 0) { throw "installed Watchdog configuration identity is invalid" }
    $targets = @($config.targets)
} elseif ($action -ceq "start") {
    throw "installed Watchdog configuration is missing; run Repair"
}

$runtimeArtifactNames = @($catalog.artifacts | Where-Object {
    ([string]$_.class -ceq "runtime-required" -or [string]$_.class -ceq "runtime-optional") -and [string]$_.role -cne "tailscale-adapter"
} | ForEach-Object { [string]$_.name })
$runtimePaths = @($runtimeArtifactNames | ForEach-Object { Join-Path $binDir $_ })
$rootPrefix = $dataDir.TrimEnd([IO.Path]::DirectorySeparatorChar) + [IO.Path]::DirectorySeparatorChar
$ownedTasks = [ordered]@{
    "gameGuide Windows Capture Agent" = "gameGuide Go WGC screenshot agent; interactive-user session required"
    "gameGuide Windows Event Stream" = "gameGuide durable local event stream; interactive-user session required"
}
foreach ($target in $targets) {
    $taskName = [string]$target.recovery.scheduledTaskName
    $description = [string]$target.recovery.expectedTaskDescription
    if ([string]::IsNullOrWhiteSpace($taskName) -or [string]::IsNullOrWhiteSpace($description)) { throw "Watchdog target Scheduled Task ownership is invalid" }
    if ($ownedTasks.Contains($taskName) -and [string]$ownedTasks[$taskName] -cne $description) { throw "Watchdog target conflicts with repository Scheduled Task ownership: $taskName" }
    $ownedTasks[$taskName] = $description
}
$tasks = @()
foreach ($entry in $ownedTasks.GetEnumerator()) {
    $taskName = [string]$entry.Key
    $description = [string]$entry.Value
    $task = Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue
    if ($null -eq $task) {
        if ($action -ceq "start") { throw "Watchdog target Scheduled Task is missing; run Repair: $taskName" }
        continue
    }
    if ([string]$task.Description -cne $description -or @($task.Actions).Count -ne 1) { throw "Watchdog target Scheduled Task ownership mismatch: $taskName" }
    $execute = [IO.Path]::GetFullPath([string]$task.Actions[0].Execute)
    $intent = $taskName -ceq 'gameGuide Windows Intent' -and $description -ceq 'gameGuide interactive Windows Intent F9' -and
        !$task.Actions[0].Arguments -and $execute -ieq (Join-Path $env:LOCALAPPDATA 'WindowsIntent\windows-intent.exe')
    if (!$intent -and -not $execute.StartsWith($rootPrefix, [StringComparison]::OrdinalIgnoreCase)) { throw "Watchdog target executable escaped the WindowsAgent data directory: $execute" }
    if ($execute.Equals([IO.Path]::GetFullPath($tailscaleExecutable), [StringComparison]::OrdinalIgnoreCase)) { throw "TailscaleAdapter must not be a Watchdog target" }
    $tasks += [pscustomobject]@{Name=$taskName; Executable=$execute}
}
$watchdogTask = Get-ScheduledTask -TaskName $watchdogTaskName -ErrorAction SilentlyContinue
$startAtSignIn = $false
if ($null -eq $watchdogTask) {
    if ($action -ceq "start") { throw "Watchdog Scheduled Task is missing; run Repair" }
} else {
    if ([string]$watchdogTask.Description -cne $watchdogDescription -or @($watchdogTask.Actions).Count -ne 1) { throw "Watchdog Scheduled Task ownership mismatch" }
    $watchdogAction = [IO.Path]::GetFullPath([string]$watchdogTask.Actions[0].Execute)
    if (-not $watchdogAction.Equals([IO.Path]::GetFullPath($watchdogExecutable), [StringComparison]::OrdinalIgnoreCase)) { throw "Watchdog Scheduled Task executable mismatch" }
    $startAtSignIn = @($watchdogTask.Triggers | Where-Object { $_ -and $_.CimClass.CimClassName -ceq "MSFT_TaskLogonTrigger" }).Count -gt 0
}

if ($action -ceq "start") {
    $requested = [DateTimeOffset]::UtcNow
    Start-ScheduledTask -TaskName $watchdogTaskName -ErrorAction Stop
    $deadline = $requested.AddSeconds(180)
    $seen = $false
    do {
        $watchdogProcesses = @(Get-ExactPathProcesses -Paths @($watchdogExecutable))
        $progressState = Get-WatchdogProgress $watchdogProcesses $config $statusPath $requested
        if ($progressState -ceq "HEALTHY") { break }
        if ($seen -and $progressState -ceq "STOPPED") { throw "Watchdog exited during startup" }
        if ($watchdogProcesses.Count -gt 0) { $seen = $true }
        Start-Sleep -Milliseconds 500
    } while ([DateTimeOffset]::UtcNow -lt $deadline)
    if ($progressState -cne "HEALTHY") { throw "Watchdog recovery did not become healthy within 180 seconds: $progressState" }
}

if ($action -ceq "stop") {
    if ($null -ne $watchdogTask) { Stop-ScheduledTask -TaskName $watchdogTaskName -ErrorAction SilentlyContinue }
    Wait-PathsStopped -Paths @($watchdogExecutable) -Seconds 30 -ForceAfterTimeout $true
    foreach ($task in $tasks) { Stop-ScheduledTask -TaskName $task.Name -ErrorAction SilentlyContinue }
    $taskPaths = @($tasks | ForEach-Object { $_.Executable })
    $allRuntimePaths = @(($taskPaths + $runtimePaths) | Select-Object -Unique)
    Wait-PathsStopped -Paths $allRuntimePaths -Seconds 30 -ForceAfterTimeout $true
    Stop-TailscaleAdapter
}

$watchdogTask = Get-ScheduledTask -TaskName $watchdogTaskName -ErrorAction SilentlyContinue
$processes = @(Get-ExactPathProcesses -Paths @($runtimePaths))
$owners = @($processes | Where-Object { $_.Path -ieq $watchdogExecutable })
$watchdogRunning = $owners.Count -eq 1
$watchdogProgress = Get-WatchdogProgress $owners $config $statusPath
if ($action -ceq "stop" -and $processes.Count -ne 0) { throw "WindowsAgent process read-back found running installed runtime processes" }
[ordered]@{
    installed = $true
    version = [string]$catalog.version
    watchdogInstalled = ($null -ne $watchdogTask)
    watchdogRunning = $watchdogRunning
    watchdogProgress = $watchdogProgress
    watchdogStartAtSignIn = $startAtSignIn
    processes = @($processes)
    tailscaleState = (Read-TailscaleState)
} | ConvertTo-Json -Depth 6 -Compress
