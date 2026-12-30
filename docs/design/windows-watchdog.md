# Windows Watchdog

## Status

**Landed, not installed by default.**

`windows-watchdog.exe` is an optional external observer and bounded recovery
process for independently installed WindowsAgent processes. It has one-way
coupling: the watchdog knows how to observe its configured targets, while no
target imports, registers with, emits a heartbeat to, or otherwise knows about
the watchdog.

The watchdog is deliberately not highly available. Its Scheduled Task starts
at interactive-user logon and has a zero restart count. If the watchdog exits,
it remains stopped. Monitored processes continue independently and are not
children of a watchdog-owned Job Object. The last atomically published status
and append-only local log remain as evidence for an operator.

## Boundary

The watchdog accepts one strict external JSON configuration. Adding or
removing a target changes only this watchdog-owned file. Target executables,
Rule packages, runtime manifests, HTTP contracts, and build outputs remain
unchanged.

The watchdog is the AtLogOn entrypoint for watchdog-managed modules. Their
Scheduled Tasks are registered without triggers and with a zero restart count. On its
first cycle, the watchdog reconciles every explicit `desiredState: "running"`
target in dependency order. An absent or unhealthy bootstrap target is acted on
immediately rather than waiting for the steady-state failure threshold. A
dependent target remains `BLOCKED` until every target in its
`startAfterHealthy` list is observed healthy. The same dependency gate applies
before every later recovery action. A blocked recovery does not consume an
attempt. After bootstrap, healthy dependents continue to be observed normally
when an upstream target is unhealthy; only a pending restart is blocked. This
does not turn healthy independent processes into a shared failure domain.

Independent resident control processes, including Evidence and Visual Log, may
be explicit targets in that graph so their authenticated control APIs remain
available. Process recovery never starts a recording or inference run; those
capabilities remain explicitly on demand.

The Event Web projection is also a watchdog-managed resident process. It starts
only after Event Stream is healthy, preventing an interactive-logon race where
its required event source is unavailable and startup exits terminally. A
private-LAN Event Web listener has a separate loopback-only readiness endpoint.
Pair the exact process probe with `GET /healthz` on `127.0.0.1:8795` for
Event Web and `127.0.0.1:8794` for Action OSD. Both commands support an explicit
`--health-listen`. Use `--migrate-projection-health` with the binary deployer
to add these probes for installed targets. Preview with `--validate-only`.
Preflight and rollback retain the original probes.

Readiness requires an accepted event subscription, even when the journal is
idle. The OSD also checks progress on the window thread. Disconnection or
a window stall over three seconds returns HTTP 503 with `status=degraded`.
An unprojectable event during replay or live streaming stops that subscription
at the last accepted cursor. HTTP 503 with `status=blocked` and a stable
`reason` marks the target `REPAIR_REQUIRED`. The consumer stays available
for diagnosis, the failed sequence is recorded, and no automatic restart is
attempted. Correct the consumer and explicitly restart it to resume replay.

The default Event Web listener binds all IPv4 interfaces so a changed DHCP
lease does not block startup. If Windows has not assigned an explicitly
configured Event Web address (`WSAEADDRNOTAVAIL`), readiness returns
`blocked` with `reason=listen_address_unavailable`. The process retries that
address every two seconds and resumes once it can listen. A port
conflict or another bind error is terminal. The Web log records the first
failure and periodic counts with the first and last occurrence times.

The watchdog understands only two generic probe types:

- `process`: require exactly one process at an exact absolute executable path
  and the Watchdog user's SID. With `requireInteractiveSession=true` the
  process must also be in the Watchdog's own nonzero session. SFTP may use
  `false` for independence from the desktop.
- `http-json`: require an exact loopback URL, status code, and strict
  `{"status":"..."}` response. Redirects are never followed.

Each target has one leading process probe. Targets cannot share an executable
path or a root-level Scheduled Task, including case variants. The Watchdog
itself is never an eligible recovery target. Every configured probe must pass.
An absent process, a refused connection or a health probe timeout can establish
an unavailable service. An ambiguous process, mismatched owner or session,
denied inspection, redirected endpoint or interrupted response becomes
`OBSERVATION_FAILED`. This resets the unhealthy streak and cannot authorize
a restart.

`observationErrors` counts observation errors since startup.
`consecutiveObservationErrors` counts the current streak. At the configured
`failureThreshold`, `observationAlert` becomes true and the Watchdog logs
`watchdog_observation_alert` once. The next conclusive observation clears
the alert and streak, even if it establishes an unhealthy service. Its
health result still contributes to the separate `consecutiveFailures` count.

After the configured threshold, the watchdog may restart only the exact
Scheduled Task named by the target. Before each Stop or Run it reads a fresh
registration, checks the expected description, a single executable action,
exact command path, principal SID, applicable interactive logon policy and
task state. Stop requires the original PID to still match. The Watchdog waits
for the original process handle to signal exit, then checks for absence and
revalidates the task before starting it. Interactive starts specify the
Watchdog session. A rejected identity is `REPAIR_REQUIRED` and inhibits further
recovery until the target is observed healthy or the operator corrects the
registration and restarts the Watchdog. `restartAttempts` counts dispatched
requests, including requests rejected before mutation.
Task Scheduler `GetTask` error `0x80070002` also enters `REPAIR_REQUIRED`,
including when COM wraps it in a dispatch exception. The Watchdog leaves
the missing registration to the operator. Access and transport errors keep
their distinct recovery failure path.
`scripts/tests/verify-watchdog-identity.ps1 -BinaryDir <build>` checks this
against a same-description, wrong-executable fixture on Windows.

Restart attempts have an explicit window, backoff, action timeout,
startup grace period, and circuit breaker. The startup grace period begins
after the Scheduled Task restart returns; time spent observing or stopping
the previous process does not consume it. Probes continue during this window:
the first healthy observation ends startup protection immediately, while an
unhealthy observation remains `STARTUP_GRACE` without counting as a runtime
failure or causing another restart. The status exposes `startupDeadline` and
the latest probe evidence. When that deadline expires, the configured failure
threshold and recovery budget apply again. An observation error remains
`OBSERVATION_FAILED`, never a successful readiness result.

In resident mode the engine dispatches one recovery per target at a time.
Independent targets continue their checks while synchronous Task Scheduler
calls are outstanding. A cancelled context is checked immediately before
each Stop and Run. A call already in COM may still return later. A timeout
publishes `RECOVERY_FAILED` and inhibits another attempt until that call
returns and the target has been observed again. Cancellation after a stop
request leaves the restart unconfirmed. Shutdown never forces a compensating
start. The diagnostic `--once` waits for dispatched work up to its deadline.

`startupGraceMs` is a per-target initialization budget, not a fixed delay or a
steady-state HTTP timeout. Size it against the target's actual startup
contract. Assist setup gives Capture Agent 125 seconds to cover its two-minute
WGC initialization budget and five-second required Event Stream health check;
early readiness avoids delaying dependents for that full duration. Existing
operator-owned configurations remain explicit and are not silently rewritten.

The first healthy observation of each target ends its bootstrap phase. The
engine clears that target's attempt window and backoff once at this boundary.
Both phases use the configured attempt limit. A subsequent healthy observation
preserves the runtime window, so intermittent failures still trip the breaker.
`restartAttempts` remains the lifetime count for this Watchdog process and
`bootstrapAttempts` counts the subset before first readiness.

There is no alternate task lookup,
PID-only kill, direct executable launch, guessed path, port substitution, or
provider fallback.

The watchdog never interprets Action events, retries an Action invocation,
replays input, starts an action-scoped visual runtime, or repairs configuration.
Processes owned inside Capture Agent or an Action remain the responsibility of
their existing owner; the watchdog targets only explicitly installed
long-lived Scheduled Tasks.

## Configuration

All durations are integer milliseconds and all fields are required unless a
probe type makes them inapplicable:

```json
{
  "schemaVersion": 1,
  "checkIntervalMs": 5000,
  "targets": [
    {
      "id": "event-stream",
      "desiredState": "running",
      "startAfterHealthy": [],
      "failureThreshold": 3,
      "probes": [
        {
          "type": "process",
          "executablePath": "C:\\Users\\operator\\AppData\\Local\\gameGuide\\windows-capture-agent\\bin\\windows-event-stream.exe",
          "requireInteractiveSession": true
        },
        {
          "type": "http-json",
          "url": "http://127.0.0.1:8788/healthz",
          "timeoutMs": 2000,
          "expectedStatusCode": 200,
          "expectedJsonStatus": "ok"
        }
      ],
      "recovery": {
        "scheduledTaskName": "gameGuide Windows Event Stream",
        "expectedTaskDescription": "gameGuide durable local event stream; interactive-user session required",
        "maxAttempts": 3,
        "attemptWindowMs": 300000,
        "backoffMs": 30000,
        "actionTimeoutMs": 20000,
        "startupGraceMs": 10000
      }
    }
  ]
}
```

Configuration is never generated from running processes. The operator must
provide exact installed paths and Scheduled Task ownership evidence. Use
`--validate-only` to validate without probing or mutating targets, and `--once`
to execute one real cycle.

Dependency IDs must exist, be unique per target, and form an acyclic graph.
Unknown dependencies, self-dependencies, cycles, and any desired state other
than the currently implemented explicit `running` state reject the complete
configuration before observation or mutation begins.

A typical installed graph is:

| Target | `startAfterHealthy` |
|---|---|
| `event-stream` | `[]` |
| `evidence-recorder` | `[]` |
| `capture-agent` | `["event-stream"]` |
| `action-osd` | `["event-stream"]` |
| `event-web` | `["event-stream"]` |
| `visual-log` | `["event-stream", "evidence-recorder"]` |
| `sftp` | `[]` |

This ordering is watchdog-owned configuration only. None of the target
executables reads or references it. Evidence Recorder and Visual Log remain
independent executables even when this graph supervises their availability.

## Binary deployment

The deployment coordinator validates the installed configuration with the
candidate Watchdog before stopping any task. An unhealthy baseline blocks
publication. The receipt names the affected targets and includes the independent
probes in `preflight` and a matching Watchdog snapshot in `preflight_status`
when available. Repair the affected component before retrying publication.

The separate [scoped repair command](../../README.md#repair-installed-companions)
requires a trusted receipt, healthy unselected targets and an idle runtime.
The operator selects each companion explicitly. Watchdog remains stopped
during replacement and resumes for a complete health cycle. Only the repair
coordinator can reconstruct a missing Visual Log task from the verified
registration. Its local process health is independent of Gemma indexing.

The coordinator computes a wait allowance for
one cold start from the longest dependency chain of startup grace periods,
one probe pass per level, all serial task action timeouts and one extra probe
pass. A pass includes the check interval and all HTTP probe timeouts. The
configured deployment timeout is a lower bound. This budget does not guarantee
time for every possible retry. A healthy cycle can finish the wait early.

After starting the Watchdog, the coordinator checks its installed path,
interactive session, new process start time and PID. Only an `IDLE` snapshot
from that generation with the exact configured target IDs and all targets
`HEALTHY` allows independent task, process, HTTP and hash verification.
An observation or recovery error fails the attempt. An open circuit is
recorded while probes continue within the deadline because a running target
can still finish starting. The coordinator never restarts individual targets.

The receipt keeps `startup` and `rollback_startup` separate. Each records the
last status, completed cycle, observed open circuits and independent verification
when available. `final_state` describes the verified installation after the
transaction. Inspect `startup.last_status` first when a rollback succeeds.

The explicit `--migrate-startup-grace` option proposes increases by installed
task executable. Capture Agent requires 125 seconds. Event Stream and Evidence
Recorder use suggested allowances of 30 and 120 seconds respectively to cover
observed cold starts with margin. Operators can configure longer allowances.
New Assist installations use 30 seconds for Event Stream. Existing installations
retain longer values and all unrelated settings. Preview the proposed plan with
`--validate-only`. Publication atomically replaces the configuration while the
Watchdog is stopped and verifies both the backup and the replacement. Rollback
restores the original bytes and uses the previous startup plan.

### Optional Windows Intent target

After F9 enrollment, verify one successful listener heartbeat and an empty
queue. Preview with `scripts/configure-windows-intent-watchdog.ps1` on the PC.
Pass `-Apply` to add the target. Preview removal with `-Remove` after quitting
F9, then use `-Remove -Apply`. The script preserves the Watchdog logon setting,
backs up the config beside it, restarts only Watchdog, checks a complete cycle
and attempts rollback on failure. Removal retains the F9 installation.
Run the preview again to verify the resulting membership. Upgrade Watchdog
before enabling this option. Older binaries reject the new configuration.

The triggerless, limited interactive task runs the enrolled listener after
Capture and SFTP are healthy. Its process probe checks path, user and session.
A listener can be healthy while inactive, offline or awaiting authorization.
Use `pc.sh status` to check registration and heartbeat separately. The process
probe cannot detect a hung message pump. Three consecutive absences trigger
recovery with a ten-second backoff and at most three starts per five minutes,
including bootstrap.

An optional `stopGuard` on a single interactive process probe reads
`<executable directory>/<directory>/status.json` only on absence and again
before launch. The directory is a single local name. A matching top-level
string field suppresses recovery as `STOPPED` and cannot satisfy dependencies.
Missing, malformed, duplicate-key and oversized (over 8192 bytes) status
files block launch. For F9, directory `F9`, field `registration` and value
`stopped` preserve the producer's last reported stop across Watchdog restarts.
This records the reported state, not its cause. Explicitly start F9 again
after maintenance. A successful new heartbeat replaces the stop indication.
Do not use Task Scheduler End to request a persistent stop.

### F9 and the shared WGC worker

The Capture Agent and the F9 listener can run separate children from the
same installed `windows-wgc-worker.exe`. Stopping the Agent releases only
its own child. The full Windows coordinator and the standalone Capture
updater share [one helper](../../scripts/windows-intent-deployment.ps1).
The Harness verifies the helper alongside the coordinator. Windows owns
recovery even while Capture and SFTP are offline.

Preflight identifies the installed worker, its parent, the Windows user
and the interactive session. It checks the F9 heartbeat, display, forwarding
state and durable queue markers. It repeats these checks after backup.
An unknown owner, changed process generation, busy listener or unconfirmed
batch blocks shutdown. For an idle listener the coordinator requests
`--quit` and waits for both original processes to exit before stopping
the first task. For a managed listener, the stop guard keeps F9 stopped
through verification and rollback. The coordinator retains ownership of
restoring an attached listener. The F9 task participates in identity and
cycle checks but its executable stays outside the runtime payload.

| Receipt field | Meaning |
| --- | --- |
| `f9.state=not_attached` | No F9 owner of this worker. No F9 launch or quit. |
| `f9.state=planned` | Preview found an idle owner. The preview made no change. |
| `f9.state=restored` | The listener owns the verified worker again. Its registration is `armed` or `inactive`, and two heartbeats advanced at least ten seconds apart. |
| `f9.state=restore_failed` | Inspect `f9.restore_error` and the current listener before any further launch. |

After success, a stop failure or rollback, the coordinator checks the
original F9 executable and profile hashes and the expected installed worker
hash. It starts F9 once if needed. A failed F9 restart after verified
publication returns `published=true`, `status=FAILED` and
`failed_phase=restore_f9`. A prior deployment or rollback error keeps its
own phase and message. Scoped repairs do not replace WGC and leave F9
alone.

## Local evidence

Each steady healthy cycle publishes one atomic `IDLE` snapshot. Startup,
target state, detail or PID changes, recovery decisions and a probe taking
the cycle past one second publish intermediate `OBSERVING` snapshots.
Windows process probes share one list of executable names and candidate PIDs
per healthy cycle. Each probe still resolves the current full path and
session. A reused list is refreshed on absence or ambiguity and discarded
across task mutations and cycle boundaries.

The status file records the watchdog PID and start time, cycle
timestamps, target state, observation evidence, failure count, and recovery
count. A stale `lastCycleCompletedAt` plus an absent PID distinguishes a dead
watchdog from a currently idle one. File absence alone is not proof of a
watchdog failure unless installation previously verified the file.

On Windows, a reader can briefly deny replacement sharing while it has the
current status file open. Publication retries only the same atomic rename for a
bounded one-second window when Windows reports access denied or a sharing
violation. It never switches to an in-place or non-atomic write; a non-transient
error or exhausted retry budget remains terminal and preserves the cause
in `watchdog_stopped_on_error` when the independent log is writable.

Assist reports process presence separately from inspection progress. Startup
requires the installed interactive process, a matching PID and generation,
the complete configured target set and a fresh IDLE cycle begun after the
request. Each healthy observation must belong to that cycle. An OBSERVING
snapshot carries the previous completion time and cannot confirm readiness.
An expired snapshot, missing process or inaccessible file is reported without
restarting the Watchdog. The interactive test
`scripts/tests/verify-watchdog-progress.ps1 -BinaryDir <build>` exercises a
real file lock and an isolated target.

The JSONL log records target transitions and recovery decisions. Repeated
failures with the same cause are grouped per target. The first event has
complete evidence. Summaries include the count and first and last times
each minute and when the series ends. Restart budgets and probe counters
are unaffected. Watchdog and Event Web each roll local JSON logs at 8 MiB,
retaining two prior files (`.1` and `.2`). An existing oversized log is
preserved separately as `.pre-rotation` on first upgrade. If a reader blocks
rotation, the writer appends the record and retries on the next write.
Unhealthy observations preserve the exact probe evidence, including process PID/session,
per-probe duration, and the configured HTTP timeout and transport error when
the request fails. Status also exposes the latest total observation and
recovery durations. Recovery logs identify the attempt, duration, and startup
deadline so slow Task Scheduler calls can be distinguished from slow target
initialization. Event Stream logs its PID and `journal-open` phase before
scanning the journal, and records startup duration or the original scan error.
Neither status nor logging depends on Event Stream, so an Event Stream failure cannot
blind the watchdog.

## Installation

Build the GUI-subsystem executable, author and validate an environment-specific
configuration, then install it in the signed-in interactive session:

```powershell
.\scripts\install-windows-watchdog.ps1 `
  -ExecutablePath .\.build\windows-watchdog.exe `
  -ConfigPath .\watchdog-config.json
```

The installer verifies the source and installed configuration, executable
hash, GUI PE subsystem, interactive session, initial status publication, and
the registered task's zero restart count. It does not modify a firewall,
install a service, modify any monitored module, or grant the watchdog
self-recovery.

The Capture Agent/Event Stream, Action OSD, Event Web, and SFTP installers
default to `WatchdogManaged`: they register on-demand Tasks with no triggers
and a zero restart count, then start them once for installation acceptance. The
Evidence Recorder/Visual Log installer registers independent triggerless Tasks
with zero task-level restart; their Watchdog targets keep the resident services
available. A developer who deliberately needs independent startup behavior for
Capture/Event/OSD/Web/SFTP must pass `-StartupMode Standalone`; it is never
selected automatically.

Older installations may retain redundant target logon triggers. Run
`scripts/repair-windows-watchdog-startup.ps1` for a read-only plan and add
`-Apply` to migrate. Only one same-user logon trigger per exact owned task
is eligible. Any other trigger, task-level restart, ownership mismatch or
configuration drift stops the migration. The tool saves the original XML
under the local Watchdog directory, verifies each change and rolls back a
partial update. Use `-Restore <backupId>` against the unchanged target
configuration to restore the triggers. Neither action changes the Watchdog
sign-in setting or requests a process stop or start.

The opt-in `scripts/tests/verify-watchdog-startup.ps1 -BinaryDir .build`
uses disposable interactive tasks to test both sign-in settings, trigger
migration and rollback, target identity and dependency order without signing out.

## Acceptance

- Removing or stopping the watchdog leaves every monitored process running.
- Killing the watchdog leaves its Scheduled Task stopped with non-zero result;
  it is not automatically restarted.
- Killing one configured target results in a bounded restart of only its exact
  owned Scheduled Task.
- Changing the expected task description makes recovery fail without mutation.
- Exhausting the attempt budget enters `CIRCUIT_OPEN` without further actions.
- An unreadable process snapshot enters `OBSERVATION_FAILED` without recovery.
- A malformed or missing configuration prevents watchdog startup explicitly.
- Startup and recovery dependencies are ordered deterministically; unresolved
  prerequisites leave pending restarts `BLOCKED` without consuming attempts.
- A healthy dependent stays healthy and is still observed when its prerequisite
  fails; dependency changes alone do not restart it.
- Readiness can finish the startup window early; repeated unhealthy observations
  within the configured startup budget do not restart the initializing process.
- A slow restart does not consume the startup budget, and an expired startup
  budget still respects the configured failure threshold and recovery limits.

### Opt-in interactive Windows acceptance

Build the native fixture runner from the same checkout:

```bash
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c \
  -ldflags=-H=windowsgui \
  -o .build/watchdog-acceptance.test.exe ./internal/watchdog
python3 scripts/verify-windows-pe-subsystem.py \
  .build/watchdog-acceptance.test.exe --expect gui
```

Run it in the signed-in user's interactive Windows session:

```powershell
$env:WINDOWSAGENT_WATCHDOG_LIVE_ACCEPTANCE = '1'
$evidence = Join-Path ([IO.Path]::GetTempPath()) ('watchdog-acceptance-' + [guid]::NewGuid())
New-Item -ItemType Directory -Path $evidence | Out-Null
$env:WINDOWSAGENT_WATCHDOG_DESKTOP_LOG = Join-Path $evidence 'desktop.jsonl'
$process = Start-Process .\watchdog-acceptance.test.exe -WindowStyle Hidden -Wait -PassThru `
  -ArgumentList '-test.run=^TestWatchdog(Acceptance|LiveAcceptance$)', '-test.v', '-test.timeout=90s' `
  -RedirectStandardOutput (Join-Path $evidence 'stdout.log') `
  -RedirectStandardError (Join-Path $evidence 'stderr.log')
if ($process.ExitCode -ne 0) { throw "Acceptance failed; inspect $evidence" }
Get-Content $env:WINDOWSAGENT_WATCHDOG_DESKTOP_LOG
```

The runner creates two uniquely named, triggerless, limited-user Scheduled Tasks
with synthetic loopback HTTP targets. It exercises the production process
inspector, Task Scheduler recoverer, status sink, slow initialization, and
dependency recovery under eight seconds of below-normal-priority CPU pressure.
It verifies the observed process-start counts, final readiness and interactive
session, then removes its own Tasks and temporary files. Each fixture Task also
has a two-minute execution limit. Installed target paths and configuration are
outside the fixture's scope. Keep its runtime output outside the public checkout.

The runner and copied Task helpers require the GUI PE subsystem and no attached
console. A default console test build is rejected before any Task is registered;
TaskSettings.Hidden hides the Task Scheduler entry, not the application's
window. Every fixture PowerShell child uses `CREATE_NO_WINDOW` and `HideWindow`.
The fixture never activates a window, changes a display mode, or restores focus.

Before creating Tasks, a read-only desktop observer installs out-of-context
WinEvent hooks for foreground and top-level window-show events, plus a hidden,
non-activating top-level window for `WM_DISPLAYCHANGE`. Its JSONL trace includes
UTC and elapsed timestamps, native WinEvent timestamps, foreground handles,
PIDs, executable basenames, window classes, physical primary-display resolution,
refresh rate, Task operations, and final change counts. Window titles and full
executable paths are omitted. Observation continues through Task cleanup.
`WINDOWSAGENT_WATCHDOG_DESKTOP_LOG` selects a new evidence file; if omitted, the
runner creates and reports a private temporary log that survives fixture cleanup.

Keep the current foreground and display configuration stable during acceptance.
Any foreground change, console-show event, visible fixture-owned window, or
display-change event cancels further recovery work, retains its evidence, and
fails acceptance even if the original foreground or resolution returns. Cleanup
still runs. Other applications or user interaction can therefore fail this
strict desktop check; the trace records the observed change without assigning
causality. This synthetic desktop acceptance does not prove game-specific
fullscreen or frame-generation compatibility.
