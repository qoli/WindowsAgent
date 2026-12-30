# Windows PowerShell 5.1. Only the signed-in user's installed F9 listener can
# be suspended. Managed listeners report stopped before releasing their task.
function Enter-WgcUpdate {
    # Hold one session-local handle through recovery. Concurrent updaters
    # must not mistake a suspended listener for an initially absent one.
    $created = $false
    $handle = [Threading.Mutex]::new($false, 'Local\WindowsAgent.WGC.BinaryUpdate', [ref]$created)
    if (!$created) {
        $handle.Dispose()
        throw 'A WGC binary update is already running'
    }
    return $handle
}

function Get-F9WorkerOwner($Plan) {
    $processes = @(Get-CimInstance -ClassName Win32_Process -OperationTimeoutSec 5 -Filter (
        "Name='windows-intent.exe' OR Name='windows-wgc-worker.exe' OR Name='windows-capture-agent.exe'"))
    $listeners = @($processes | Where-Object {
        $_.Name -ieq 'windows-intent.exe' -and $_.SessionId -eq $Plan.Session
    })
    $owner = $null
    foreach ($worker in $processes) {
        if ($worker.ExecutablePath -ine $Plan.Worker) { continue }
        $parents = @($processes | Where-Object { $_.ProcessId -eq $worker.ParentProcessId })
        if ($parents.Count -ne 1 -or $parents[0].CreationDate -gt $worker.CreationDate -or
            $worker.SessionId -ne $Plan.Session -or $parents[0].SessionId -ne $Plan.Session) {
            throw 'Unrecognized owner of the installed WGC worker'
        }
        $parent = $parents[0]
        if ($parent.ExecutablePath -ieq $Plan.Agent) { continue }
        if ($parent.ExecutablePath -ine $Plan.Exe -or $listeners.Count -ne 1 -or $null -ne $owner -or
            $Plan.Session -le 0 -or $worker.CommandLine -notmatch ('\s--parent-pid\s+' + $parent.ProcessId + '$')) {
            throw 'Ambiguous WGC worker ownership. Close the other capture client before deploying.'
        }
        $sid = Invoke-CimMethod -InputObject $parent -MethodName GetOwnerSid -OperationTimeoutSec 5
        if ($sid.ReturnValue -ne 0 -or $sid.Sid -ne [Security.Principal.WindowsIdentity]::GetCurrent().User.Value) {
            throw 'F9 is not owned by the current user'
        }
        $owner = [pscustomobject]@{
            Id = $parent.ProcessId
            Born = $parent.CreationDate
            WorkerId = $worker.ProcessId
            WorkerBorn = $worker.CreationDate
        }
    }
    return $owner
}

function Get-F9FileHash([string]$Path) {
    $file = Get-Item -LiteralPath $Path -Force
    if ($file.PSIsContainer -or ($file.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw 'Expected an installed F9 file'
    }
    return (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash
}

function Assert-F9Files($Plan) {
    if ((Get-F9FileHash $Plan.Exe) -cne $Plan.ExeHash -or
        (Get-F9FileHash (Join-Path $Plan.Dir 'profile.json')) -cne $Plan.ProfileHash) {
        throw 'F9 executable or profile changed during deployment'
    }
}

function Read-F9Json([string]$Path, [int]$Limit) {
    $item = Get-Item -LiteralPath $Path -Force
    if ($item.Length -gt $Limit -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw 'Invalid F9 metadata file'
    }
    # Allow F9 to publish by rename during a read. Never log malformed JSON.
    $stream = [IO.File]::Open($item.FullName, 'Open', 'Read', [IO.FileShare]'ReadWrite, Delete')
    try {
        $reader = [IO.StreamReader]::new($stream, [Text.Encoding]::UTF8)
        try { return $reader.ReadToEnd() | ConvertFrom-Json }
        finally { $reader.Dispose() }
    } catch { throw 'Unreadable F9 metadata' }
    finally { $stream.Dispose() }
}

function Get-F9Heartbeat($Plan, $ProcessId) {
    $path = Join-Path $Plan.Dir 'status.json'
    if (!(Test-Path -LiteralPath $path -PathType Leaf)) { return $null }
    $status = Read-F9Json $path 8192
    $now = [DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds()
    if ($status.version -ne 1 -or $status.pid -ne $ProcessId -or
        [Math]::Abs($now - [long]$status.updatedMs) -ge 35000 -or
        $status.registration -cnotin @('armed','inactive') -or $null -eq $status.remote) {
        return $null
    }
    return $status
}

function Assert-F9QueueIdle($Plan) {
    # As in the F9 operator, consult durable markers too. A new press can
    # precede publication of the next heartbeat or queue summary.
    $index = Read-F9Json (Join-Path $Plan.Dir 'index.json') 262144
    if ($index.version -ne 1 -or $index.batches -isnot [array] -or $index.batches.Count -gt 90) {
        throw 'Invalid F9 index'
    }
    $markers = @{}
    foreach ($file in Get-ChildItem -LiteralPath (Join-Path $Plan.Dir 'queue') -File -Force) {
        if ($file.Name -cmatch '^([0-9a-f]{32})\.(waiting|dispatching|answering|done|cancelled)$') {
            if ($markers.ContainsKey($Matches[1])) { throw 'Conflicting F9 queue markers' }
            $markers[$Matches[1]] = $Matches[2]
        }
    }
    foreach ($batch in $index.batches) {
        if ($batch.id -cnotmatch '^[0-9a-f]{32}$' -or $batch.state -cnotin @('ready','failed','expired') -or
            ($batch.state -ceq 'ready' -and $markers[$batch.id] -cnotin @('done','cancelled'))) {
            throw 'F9 has an unfinished batch. Wait for it to finish before deploying.'
        }
    }
}

function Assert-F9Idle($Plan) {
    $status = Get-F9Heartbeat $Plan $Plan.Owner.Id
    if (!$status) { throw 'F9 listener heartbeat is stale or not ready' }
    # A dismissed card that was never painted remains "suppressed".
    if ($status.remote.state -cne 'idle' -or $status.remote.paused -isnot [bool] -or $status.remote.paused -or
        $status.osd.phase -cnotin @('idle','hidden','suppressed') -or $status.last.state -ceq 'collecting') {
        throw 'F9 is busy, paused or awaiting confirmation. Resolve its current work before deploying.'
    }
    foreach ($key in @('waiting','frames','dispatching','answering')) {
        if (($status.queue.$key -isnot [int] -and $status.queue.$key -isnot [long]) -or $status.queue.$key -ne 0) {
            throw 'F9 queue is active or unavailable'
        }
    }
    Assert-F9QueueIdle $Plan
}

function New-F9DeploymentPlan([string]$Agent, [string]$Worker) {
    $homeDir = Join-Path $env:LOCALAPPDATA 'WindowsIntent'
    $plan = @{
        Agent = $Agent
        Worker = $Worker
        Session = (Get-Process -Id $PID).SessionId
        Exe = Join-Path $homeDir 'windows-intent.exe'
        Dir = Join-Path $homeDir 'F9'
        Owner = $null
        Report = [ordered]@{
            state = 'not_attached'
            previous_pid = $null
            previous_worker_pid = $null
            quit_requested = $false
            stopped = $false
            restored = $false
            pid = $null
            worker_pid = $null
            registration = $null
            first_heartbeat_ms = $null
            last_heartbeat_ms = $null
            restore_error = $null
        }
    }
    $plan.Owner = Get-F9WorkerOwner $plan
    if ($null -ne $plan.Owner) {
        $plan.Report.state = 'planned'
        $plan.Report.previous_pid = $plan.Owner.Id
        $plan.Report.previous_worker_pid = $plan.Owner.WorkerId
        $plan.ExeHash = Get-F9FileHash $plan.Exe
        $plan.ProfileHash = Get-F9FileHash (Join-Path $plan.Dir 'profile.json')
        Assert-F9Idle $plan
    }
    return $plan
}

function Suspend-F9Listener($Plan, [int]$TimeoutSeconds) {
    # Recheck after backup, before the first Scheduled Task stop. Never
    # substitute a newly arrived listener or a different worker generation.
    $current = Get-F9WorkerOwner $Plan
    $old = $Plan.Owner
    if ($null -eq $old -and $null -eq $current) { return }
    if (!$old -or !$current -or $old.Id -ne $current.Id -or $old.Born -ne $current.Born -or
        $old.WorkerId -ne $current.WorkerId -or $old.WorkerBorn -ne $current.WorkerBorn) {
        throw 'F9 ownership changed after preflight'
    }
    Assert-F9Files $Plan
    Assert-F9Idle $Plan
    $report = $Plan.Report
    $timer = [Diagnostics.Stopwatch]::StartNew()
    $quit = Start-Process -FilePath $Plan.Exe -ArgumentList '--quit' -WindowStyle Hidden -PassThru `
        -WorkingDirectory (Split-Path -Parent $Plan.Exe)
    $report.quit_requested = $true
    $report.state = 'quit_requested'
    if (!$quit.WaitForExit($TimeoutSeconds * 1000)) { throw 'F9 quit command timed out' }
    while (Get-Process -Id $old.Id,$old.WorkerId -ErrorAction SilentlyContinue) {
        if ($timer.Elapsed.TotalSeconds -ge $TimeoutSeconds) { throw 'F9 listener or its WGC worker did not exit' }
        Start-Sleep -Milliseconds 150
    }
    $report.stopped = $true
    $report.state = 'stopped'
    if (Get-F9WorkerOwner $Plan) { throw 'F9 restarted during deployment' }
    Assert-F9QueueIdle $Plan
}

function Resume-F9Listener($Plan, [string]$WorkerHash) {
    $report = $Plan.Report
    if (!$report.quit_requested) { return }
    Assert-F9Files $Plan
    if (!$WorkerHash -or (Get-F9FileHash $Plan.Worker) -ine $WorkerHash) {
        throw 'Cannot restore F9 with an unverified worker'
    }
    # Never send a second launch after an uncertain one or compete with a
    # listener the user has already restarted.
    $running = @(Get-Process -Name windows-intent -ErrorAction SilentlyContinue |
        Where-Object { $_.SessionId -eq $Plan.Session })
    if ($running.Count -gt 1 -or ($running.Count -and $running[0].Path -ine $Plan.Exe)) {
        throw 'F9 process changed while suspended'
    }
    $listener = if ($running.Count) { $running[0] }
    $launched = $false
    # Require the same two heartbeats as tools/windows_intent/pc.py. A
    # successful process creation alone says nothing about WGC or hotkeys.
    $timer = [Diagnostics.Stopwatch]::StartNew()
    while ($timer.Elapsed.TotalSeconds -lt 30) {
        # A delayed exit after the stop deadline can still require recovery.
        if (!$listener -or (!$launched -and $listener.Id -eq $Plan.Owner.Id -and $listener.HasExited)) {
            $listener = Start-Process -FilePath $Plan.Exe -WindowStyle Hidden -PassThru `
                -WorkingDirectory (Split-Path -Parent $Plan.Exe)
            $launched = $true
            $report.first_heartbeat_ms = $null
        }
        $report.pid = $listener.Id
        if ($listener.HasExited) { throw 'F9 listener exited during startup' }
        $beat = Get-F9Heartbeat $Plan $listener.Id
        if ($beat) {
            if ($null -eq $report.first_heartbeat_ms) {
                $report.first_heartbeat_ms = $beat.updatedMs
                $since = $timer.ElapsedMilliseconds
            } elseif ($beat.updatedMs -ge $report.first_heartbeat_ms + 10000 -and $timer.ElapsedMilliseconds -ge $since + 10000) {
                $owner = Get-F9WorkerOwner $Plan
                if (!$owner -or $owner.Id -ne $listener.Id) { throw 'Restored F9 has no verified WGC worker' }
                Assert-F9Files $Plan
                $report.worker_pid = $owner.WorkerId
                $report.registration = $beat.registration
                $report.last_heartbeat_ms = $beat.updatedMs
                $report.restored = $true
                $report.state = 'restored'
                return
            }
        }
        Start-Sleep -Milliseconds 500
    }
    throw 'F9 listener heartbeat unconfirmed'
}
