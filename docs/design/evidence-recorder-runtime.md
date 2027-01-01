# Evidence Recorder Runtime

## Status

**Partially landed.** WindowsAgent Runtime owns one persistent WGC source
per finite run. The 1 Hz shared tap, configurable H.264 recording, live
native frames and optional history have independent consumers. The
multi-rate path has been exercised in an isolated signed-in Windows process.
The [on-demand pull transport](evidence-pull-transport.md) has also been
exercised from a separate Harness. Automatic archive retention remains deferred.
[Qwen4 Streaming](realtime-action.md) still uses its existing producer.

## Recording contract

`windows-evidence-recorder.exe` is the recording owner. Process start exposes
the authenticated control and read interface but leaves recording idle. An
accepted finite run creates one persistent WGC session in the signed-in PC
user's session. WGC captures the visible system cursor in the primary-monitor
frame before projection. Live readers, recording, history and the 1 Hz tap
share that image. The legacy schema 3 `recording.includeCursor` field remains
readable for installed profiles and no longer controls capture.
A D3D11 shader provides native pixels for live readers and
1920×1080 for recording and history, with HDR tone mapping where needed.
Media Foundation writes H.264 MP4. This path makes no screenshot requests.

### GPU readback

The recorder keeps WGC and the D3D11 immediate context on one graphics
thread per run. The first run also acquires a [COM multithreaded apartment
reference](https://learn.microsoft.com/en-us/windows/win32/api/combaseapi/nf-combaseapi-coincrementmtausage).
The recorder keeps that reference until the run controller has stopped.
This avoids unloading the capture implementation while a background WGC
thread is finishing. Each run still closes its session, frame pool and
graphics resources and balances its own WinRT initialization.

On D3D12-capable adapters the recorder sends the shader output to a normal
priority COPY queue on that same adapter. This moves the full-size transfer
off the D3D11 staging path. The two APIs share a texture per projection
and a fence. A slot that needs both sizes submits both copies together.
At 1920×1080 the two consumers share one immutable pixel slice.

The COPY queue waits for the D3D11 shader fence on the GPU. The graphics
thread checks a separate [completion fence](https://learn.microsoft.com/en-us/windows/win32/direct3d12/readback-data-using-heaps)
before reading the mapped buffer or reusing its texture and command list.
It copies only the visible bytes of each row into owned bottom-up BGRX.
On an aborted run, GPU cleanup has a two-second budget. An outstanding
copy prevents a new run from starting until it retires or the device is
lost. A lost device is a terminal error.

The source timing fields retain their original names. On this path
`scaledMapUs` and `nativeMapUs` measure copying from an existing mapping.
`convertUs` includes packing the rows. `readbackUs` measures elapsed time
from submission through collection less that packing time, so it also
includes owner-thread work and polling delays.

The `wgc_video_stream_started` trace identifies `readback=d3d12_copy` or
`readback=d3d11_staging`. The latter is selected at startup only when
`D3D12CreateDevice` reports `DXGI_ERROR_UNSUPPORTED` or `E_NOINTERFACE`.
That choice emits `wgc_video_copy_unsupported`. Other setup failures
are reported, and the run never switches paths. The Capture Agent's
request-driven worker and region reads retain their own D3D11 paths.

### Rates and backpressure

| Consumer | Requested cadence | Delivery |
| --- | --- | --- |
| Reaction Action and Visual Log | Fixed `eventSyncHz=1` | One replace-in-place 1080p tap, independent reader cursors |
| Archive | `recordingFps`, 1–30 | 1080p H.264 with a frame or explicit gap for each assigned slot |
| Realtime or diagnostic reader | `readers?fps=N` or local `stream?fps=N`, 1–30 each | Native BGRX with one pending packet per reader |
| Recent diagnostic history | `historyFps`, 1–30 when enabled | A bounded ring of 1080p frames and gaps |

`recording.framesPerSecond` in the installed Rule supplies the recording
default. Both shipped profiles use 1 FPS. A start override applies only to
that run. A live reader can attach and detach without changing the recording
format, the run deadline, the event rate or the model interval.

At each whole UTC second the runtime takes the maximum of the recording,
history and active reader rates. The new sampling rate takes effect on this
boundary without restarting WGC. A consumer with rate `r` uses the first
source tick at or after each nominal slot `second + floor(i × 10⁹ / r) ns`.
This avoids drift and duplicate capture for rates such as 7 and 15. The
recording keeps its nominal slot and the physical `source.captureSlot`.
A higher target rate does not guarantee a new compositor frame at each tick.
The two WGC buffers can already contain frames from an earlier part of the
interval, particularly at startup or 1 Hz. Slot-to-callback latency measures
delivery time. Use the compositor timestamp to evaluate image age separately.

A fast reader cannot shorten the archive's sampling window. For example,
with 1 FPS recording and 30 FPS live demand, the first 33 ms may yield no
frame. The live slot stays a gap. The recorder can still accept the first
available 1080p projection in that same recording interval. It preserves
`source.firstMiss` with the original time, stage and error alongside the
actual `captureSlot` and `observedAt`. If acquisition stops or the interval
ends without a usable frame, the recorder writes the original gap. It never
borrows from the next interval or replaces an already committed gap.

The graphics thread pipelines up to four GPU readbacks and reserves capacity
for whole seconds. It delivers frames in order without waiting on a reader
or MP4 encoding. The writer queue retains up to eight 1080p jobs, reserving
two places for whole-second jobs. Overload produces explicit
`scheduler_overrun`, `gpu_overrun` or `recording_overrun` gaps. A failed
native projection produces a live `native_readback` gap even when the 1080p
projection succeeds. No consumer receives a repeated or silently resized
frame to fill a gap.

Every run is finite. `durationSeconds` is optional; omission selects 1200
seconds, and an explicit value must be an integer from 1 through 3600. The
default is 20 minutes and the hard maximum is one hour. The deadline begins
when the start request is accepted, so the interface can return the immutable
`endsAt` immediately. There is no renewal, extension, pause or
delete operation. When the deadline expires, the recorder releases WGC, finalizes the
open segment, publishes terminal status, and returns to an idle process ready
to accept a new run.

The finite deadline stops acquisition. A slot sampled before the deadline
can finish its write and tap publication for up to 30 seconds after the
deadline. Shutdown cancels both contexts. Failed writes remain terminal.

The independent executable is installed as an interactive-user Scheduled Task
without its own trigger or restart policy. The external Watchdog keeps that
control process available. Process start or recovery is not recording activity:
only an authenticated finite-run request starts WGC and evidence capture.

Before listening, the Recorder validates every committed segment manifest with
the same decoder used for exports. Up to four workers read manifests. Startup
retains only the intervals needed to reject overlaps and establish the latest
committed end. A missing, unreadable or malformed entry fails startup. There is
no persistent index or deletion of old recordings.

The local `startup.json` in the data directory records the process ID,
start time, runtime, current phase, elapsed milliseconds, phase timings and
the manifest count, worker count and scan time within `openStore`. Configuration,
frame tap, WGC construction, controller and listen times are separate.
`--startup-report` may point to a dedicated absolute `startup.json` for an
isolated run. Check the PID and start time before using the report. It is
diagnostic only. Readiness still requires the installed process and HTTP
health probe. The optional Watchdog grace migration allows 120 seconds and
honors earlier readiness or a longer configured allowance.

Before starting the session, the process requests Windows borderless-capture
access and requires `IsBorderRequired=false` to read back exactly. Unsupported,
denied, canceled, timed-out, or mismatched permission state is a terminal
startup failure; the recorder does not silently retain the system capture
border. This setting applies only to the Recorder's persistent session. The
Capture Agent owns a separate persistent WGC worker generation and retains its
current Windows border behavior; neither process borrows or controls the
other's WGC session.

Each assigned recording slot contains a new frame accepted into the current
video segment or an explicit gap with the failed stage and a bounded error.
A frame-capture failure affects only that slot.

The installed Rule owns the configuration. Its `targetExecutable` is matched
case-insensitively at startup. Each valid primary-monitor frame survives
foreground changes, including launcher handoffs and process crashes. The
manifest records the actual spelling in `foregroundExecutable` or a bounded
`foregroundError` if the lookup failed. The foreground snapshot and
`observedAt` are taken near acquisition, before GPU readback. The recorder
resolves the foreground's current installed Rule independently of the pinned
recording profile. A Rule lookup failure is explicit in `source.ruleError`.
Historical foreground gaps remain gaps.
The v1 tap retains its pixel layout and generation protocol. When the executable
length is zero, bytes 68–71 give the little-endian error length (1–2048 bytes)
and the error begins at byte 640. Update the producer and consumers together.

Failure to encode or durably commit the authoritative segment is terminal.

The recorder is independent of Gemma, Visual Log, the event journal, and
Actions. The high-level model may explicitly request a finite Evidence run,
but Visual Log startup has no implicit path to start, extend, pause, or
terminate it.

After the WGC session starts, the recorder holds the manual-reset named event
`Local\WindowsAgent.Evidence.Recording.v1` signaled for its exact stream
lifetime. The OSD may observe that presence to render one fixed yellow dot, but
the event exposes no control operation and the recorder never depends on the
OSD. When the recorder stops or exits, its handle closes; once the last
recorder handle is gone, the kernel object disappears and the OSD hides the dot
on its next one-second poll.

## Storage and frame tap

The recorder finalizes the video and atomically publishes its manifest
last. Only a committed manifest establishes coverage. It lists every
recording slot, half-open UTC bounds, frame and gap counts, Media Foundation
format, file length and SHA-256. A segment containing only gaps has no MP4.
An incomplete run may leave an unreferenced file.

The configuration stays at schema 3. Existing schema 3 segments remain
readable and new 1 FPS segments retain schema 3. Higher recording rates use
schema 4. The segment records its `runId` and `framesPerSecond`. Each
`scheduledAt` is derived from the segment origin and the integer slot index.
Missing frames still consume recording slots. A partial final
segment may end at a fractional UTC second. Startup and export validate the
timeline, including advancing sequence and compositor timestamps for new
source metadata. Readers must support schema 4 before enabling higher-rate
recording in a shared archive.

`video.firstFrameAt` is the UTC recording slot corresponding to MP4 time
zero. For earlier schema 3 videos, locate the first `frame` record. The
manifest preserves leading and trailing gaps. Given the zero-based record
index `i` and first frame index `j`, the exact presentation time in 100 ns
units is `floor((i − j) × 10,000,000 / framesPerSecond)`. This calculation
retains internal gaps even for rates that do not divide one second evenly.
For internal gaps the encoder sends
[Media Foundation stream ticks](https://learn.microsoft.com/en-us/windows/win32/api/mfreadwrite/nf-mfreadwrite-imfsinkwriter-sendstreamtick)
and marks the following sample as discontinuous. Never count an extended
display of the previous frame as an independent observation.

In each UTC second the first frame accepted by the encoder carries
`eventAt`, the whole-second event cursor. Earlier gaps stay in the archive.
For example, a 5 FPS recording can have a gap at `12:00:00.000Z` and a frame
at `12:00:00.200Z` whose `eventAt` is `12:00:00Z`. That frame's sequence,
`observedAt` and pixels are published once through
`Local\WindowsAgent.Evidence.*.v1`. A second with no accepted frame
advances no tap cursor. Adjacent events can skip source sequences.
Publication happens after encoder acceptance and may precede segment commit.
A failed tap write increments `tapFailures` and sets `lastTapError` without
changing the recording. A tap observation alone cannot prove archive coverage.

## Read interface

The control API listens only on an explicit loopback address. Its routes
include the optional local connection request for outbound pull profiles.

```text
GET /healthz
GET /v1/evidence/status
POST /v1/evidence/runs
GET /v1/evidence/runs/{runId}
GET /v1/evidence/runs/{runId}/stream?fps=<integer>
GET /v1/evidence/runs/{runId}/history
GET /v1/evidence/runs/{runId}/barrier
POST /v1/evidence/runs/{runId}/connect
POST /v1/evidence/runs/{runId}/readers?fps=<integer>
GET /v1/evidence/runs/{runId}/readers/{readerId}/frame
DELETE /v1/evidence/runs/{runId}/readers/{readerId}
POST /v1/evidence/runs/{runId}/stop
GET /v1/evidence/range?from=<UTC>&to=<UTC>
POST /v1/evidence/contact-sheet
```

`POST /v1/evidence/runs` requires `Content-Type: application/json` and one
strict JSON object. Send `{}` for the installed defaults. For a 5-minute
run with 5 FPS recording and two seconds of 10 FPS diagnostic history, send

```json
{"durationSeconds":300,"recordingFps":5,"historyFps":10,"historySeconds":2}
```

Omit both history fields to disable the ring. Otherwise specify both as
integers. `historySeconds` is 1–10 and the product of the two fields must
be at most 150 slots. Each retained frame uses 8,294,400 bytes, up to
about 1.16 GiB for a full ring. Choose the smallest useful window. Invalid
rates or history settings return HTTP 400. Unknown, repeated, null and
fractional fields are rejected. `eventSyncHz` is read-only.

A successful start returns HTTP 202. An abbreviated default response follows.

```json
{
  "state": "starting",
  "runId": "evr_...",
  "finite": true,
  "recordingFps": 1,
  "eventSyncHz": 1,
  "historyFps": 0,
  "historySeconds": 0,
  "defaultDurationSeconds": 1200,
  "maxDurationSeconds": 3600,
  "durationSeconds": 1200,
  "requestedAt": "2026-08-12T10:00:00Z",
  "endsAt": "2026-08-12T10:20:00Z"
}
```

State changes to `recording` and adds `startedAt` only after the WGC session
and recording-presence signal have started. The terminal state is `completed`
after automatic or requested stop and segment finalization, or `failed` with
`lastError`. `GET /v1/evidence/runs/{runId}` exposes retained in-process status
for recent runs. `GET /v1/evidence/status` returns the latest run status plus
`availableThrough` when committed evidence exists. An idle status still
returns `finite:true`, `defaultDurationSeconds`, and `maxDurationSeconds` so a
caller can discover the finite constraint before starting.

Status separates physical `captureFrames` and `captureGaps` from recording
`frames` and `gaps`. `delayedFrames` counts recordings accepted later in
their slot after a source miss. `eventFrames` counts accepted event projections before
tap delivery. `eventGaps` counts empty UTC seconds when the next second
begins or the run drains. Check `tapFailures` independently. `captureFps`
reports the current target, `liveFps` the highest requested rate among
`liveReaders`, and `liveGaps` the source slots with failed live output.
`liveReplacements` counts overwritten pending packets across readers.

Zero, negative, fractional, null, unknown-field, and over-3600 duration inputs
return HTTP 400. A second start while state is `starting`, `recording` or `stopping`
returns HTTP 409 `EVIDENCE_RUN_ACTIVE` and includes `activeRun` with its
`runId` and `endsAt`; it never extends or replaces that run.

An authenticated, bodyless `POST /v1/evidence/runs/{runId}/stop` targets
one retained run. Query parameters and payloads return 400. Before its
deadline, an active run enters `stopping` under the controller lock and
returns 202 with its original Location, immutable `endsAt` and new
`stopRequestedAt`. The latter cuts off acquisition. Previously sampled
slots may drain for up to 30 seconds and the open segment has its own
30-second close budget. WGC teardown and finalization precede terminal
publication. A startup callback cannot restore `recording` during a stop.

Read the same run until `completed` with `completedAt` and `stopRequestedAt`,
or report `failed` and its error. Repeated stops of that run return the
same pending (202) or terminal (200) status without touching later runs.
Unknown or evicted IDs return 404. An expired or terminal run without a
prior stop returns 409 `EVIDENCE_RUN_ENDED`. Never infer covered slots from
the scheduled deadline. Check committed manifests. No segments are deleted.
The passive Visual Log process stays available. A pending Reaction bound to
this recording loses its shared input when the run leaves `recording`.

Every loopback control route except health requires the Evidence Bearer
token. The optional [remote pull plane](evidence-pull-transport.md) uses
mutual TLS and exposes only reader operations and the clock barrier. Ranges are
half-open `[from,to)`, use RFC3339 UTC timestamps ending in `Z`, and cannot
exceed `maxRangeSeconds`. A request that reaches into the active uncommitted
segment returns HTTP 409 `EVIDENCE_RANGE_NOT_COMMITTED`; the caller may retry
using `availableThrough` from status.

A successful range request returns a ZIP containing `manifest.json` and
every complete committed MP4 segment overlapping the range. The archive
uses the highest included segment schema. In-range frame and gap counts
include fractional recording slots. `missingSlots` enumerates uncovered
whole UTC seconds only. Read individual records for subsecond coverage.
The archive builder checks video length and SHA-256 again.

### Streaming and history

Use the Evidence Bearer token and the exact run ID on Windows loopback.
The `stream`, `history` and `barrier` GET routes accept no body. Of these
three, only `stream` accepts a query.
A live reader requires a run in `recording`. The recorder accepts up to four
readers shared with pull. Slow readers receive the latest pending packet
and a `replaced` count. An in-progress write has a five-second deadline. Disconnecting
releases a subscription without stopping the run.

`history` returns a chronological snapshot of the configured ring. Only one
snapshot may be in flight. It has a one-minute transfer budget. The ring
expires 30 seconds after the run drains, at the next run, or on process
shutdown, whichever comes first. Requested history never reconstructs
time before acquisition. Unavailable history returns HTTP 409
`EVIDENCE_HISTORY_UNAVAILABLE`. A missing run returns 404, inactive live
acquisition returns 409, and a reader limit returns 429.

The Go reader [`evidencestream.ReadPacket`](../../internal/evidencestream/wire.go)
checks run identity, bounds, provenance and the pixel digest. The `stream`
and `history` responses use
`application/vnd.windowsagent.evidence.v1`. Read each packet in order.

1. Read a big-endian unsigned 32-bit header length, at most 256 KiB.
2. Read exactly that many bytes of UTF-8 JSON. Check `runId` and `kind`.
3. Read exactly `bytes` bytes. A `frame` has `width × height × 4` bytes
   of tightly packed `bgrx32-bottom-up` and a lower-case hex `sha256`.
   Verify length and digest before use. Native output is bounded to
   4096 × 2160 pixels in total. A 2560×1440 frame uses 14,745,600 bytes.
4. A `gap` carries `scheduledAt`, `stage`, `error` and no pixels.
   `end` has no pixels and closes the data stream. A truncated packet or EOF
   without `end` is a delivery failure. Read the run status separately to
   establish recording success or failure.

A frame identifies `sequence`, `scheduledAt`, `observedAt`, actual foreground
executable and path or a foreground error, and `source`. Source metadata
includes native geometry, monitor, HDR, process ID, installed Rule resolution,
`foregroundEpoch`, compositor timestamp and capture timings. The epoch
changes on observed foreground or Rule transitions, including an observed
A → B → A, and after a loss of identity. Unobserved changes between samples
cannot be ruled out. Old proposals must be discarded on transitions.
Authorization and dispatch still require fresh identity and Rule validation.

### Post-receipt observations

After receiving an input receipt, request `barrier` for the same active run.
It returns `runId` and `after100ns` on the PC performance-counter clock used
by [WGC SystemRelativeTime](https://learn.microsoft.com/en-us/uwp/api/windows.graphics.capture.direct3d11captureframe.systemrelativetime?view=winrt-26100).
For a later observation require a verified native frame from that run with
both `captureStarted100ns > after100ns` and
`source.systemRelative100ns > after100ns`. The first checks the start of
the WGC wait. The second excludes previously buffered frames.
[Pull readers](evidence-pull-transport.md#selecting-a-frame) can request
both checks in one round trip with `fresh=1`. Arrival time, a higher
sequence or a later wall-clock timestamp alone is insufficient. The barrier
cannot confirm the input's visible effect. The consumer must inspect the
new observation and check its foreground binding.

### Contact sheet

The contact-sheet route accepts one strict JSON request:

```json
{
  "from": "2026-08-12T12:00:00Z",
  "columns": 4,
  "rows": 4,
  "intervalSeconds": 10
}
```

`from` must be a whole UTC second. Cells are assigned in row-major order and
cell `i` represents `from + i * intervalSeconds`. Columns and rows are each
bounded to 1-8, the grid is bounded to 64 cells, and its total evidence span
must fit `maxRangeSeconds`. A successful response is one `image/jpeg` with a
480x270 thumbnail plus a 30-pixel timestamp footer per cell.

The recorder resolves every cell through committed segment manifests, verifies
the selected MP4 hashes, and decodes each selected segment from its beginning.
Only a Media Foundation sample whose timestamp exactly equals the requested
slot is accepted. A manifest `gap` or absent slot is rendered as a labelled
`GAP` or `MISSING` cell. A missing declared frame, corrupt MP4, decode error,
unexpected timestamp, or duplicate decoder output fails the whole request;
nearby frames are never substituted.

The JPEG is derived from authoritative Evidence but loses resolution and video
continuity. Its purpose is hierarchical timeline location: request a coarse
grid, request a finer grid around a candidate, then retrieve the exact MP4
range for authoritative analysis. Contact-sheet work has no recording-control
path and does not use WGC, the frame tap, Visual Log, or Gemma.

## Live acceptance

On 2026-12-29 the signed-in Windows process fixture also attached a 15 FPS
pull reader alongside a 10 FPS push reader, the 5 FPS archive, Visual Log
and a Reaction source. Three fresh pulls returned native sequences 31,
33 and 35. Two ineligible samples were discarded. Detach left the push
reader and Reaction active. Early stop completed with 17 recorded frames,
four event frames and no gaps. [Transport acceptance](evidence-pull-transport.md#acceptance)
covers the separate cross-machine measurements.

On 2026-12-29 an isolated signed-in Windows test with a 2560×1440 primary
display ran the recorder, Visual Log and Event Stream executables with a
private fixture Rule, a loopback model stub and an isolated journal. At
5 FPS recording and 10 FPS live demand, the Reaction source read successive
whole-second events at source sequences 11 and 21. Early stop completed
with 11 recorded frames, three events and no gaps. The old reader lost its
run binding. This exercised the readers without dispatching an Action or
evaluating model quality.

The opt-in `TestInteractiveEvidenceStream` also exercised native delivery,
the clock barrier, rate changes, bounded history, both tap readers, archive
reopen and contact sheets. A 15 FPS subscription with a 1 FPS archive
delivered 46 native frames over a three-second span with no replacements.
A 30 FPS stress run showed both missing source frames and replaced packets.
In a subsequent 30 FPS run with a 1 FPS archive, 13 missing physical ticks
included one failed initial sample. The first later frame in that interval
was retained with `delayedFrames=1`. All eight assigned seconds had
recorded frames and tap events. These are PC-loopback observations. They
do not establish sustained throughput, network latency or inference performance.

An isolated D3D12 COPY run on Windows build 26100 with an RTX 4070 Ti and
a 2560×1440 HDR primary display delivered all 5,400 native slots at 30 FPS
and all 180 whole-second projections. The 180-second test checked increasing
WGC timestamps and pixel ownership in memory. Slot-to-callback latency was
15.253 ms at the median, 30.008 ms at p99 and 33.376 ms at maximum. The first
image was already 869 ms old on delivery. The largest interval between
callbacks was 61.251 ms.

In 73 one-second intervals, at least two GPU utilization samples were
available and all read 100%. The longest consecutive stretch was five
seconds. All 2,190 slots in those intervals arrived within 33.1 ms of
their scheduled time. This measures the producer only. In three separate
loopback streaming runs the producer filled 412 slots, including 112
recording slots and 24 events, while the HTTP reader replaced 31 packets.
The encoder received synthetic pixels for these archive checks.

`TestSparseRecordingTiming` uses synthetic black and white frames on the
native Media Foundation path. It checks whole-second contact sheet pixels
after leading gaps for every integer rate from 1 through 30 FPS, plus
missing internal frames where the fixture leaves an empty slot.

To reproduce these checks, cross-compile the named test packages for
Windows amd64 and run only the intended tests in the signed-in PC session.
The interactive tests briefly capture the primary display. They use
temporary stores and do not install or replace resident components.

| Test package | Opt-in selector and prerequisites |
| --- | --- |
| `internal/evidencehttp` | `TestInteractiveEvidenceStream` with `-interactive-evidence-rules=<installed Rules root>`, `-interactive-recording-fps=<0 for default or 1–30>` and `-interactive-evidence-fps=<1–30>` |
| `internal/runtimeacceptance` | `TestInteractiveEvidenceReaders` with `-windowsagent-bin=<candidate directory>`, `-interactive-evidence` and `-interactive-foreground=<observed executable>`. Supply the Evidence Recorder, Visual Log and Event Stream binaries. |
| `internal/mfvideo` | `TestSparseRecordingTiming` with `WINDOWS_AGENT_MF_TIMELINE_TEST=1` uses synthetic pixels only. |
| `internal/wgc` | With `WINDOWS_AGENT_D3D_REGION_TEST=1`, `TestD3DRegionTexture` checks synthetic SDR and HDR pixels. `TestD3DVideoCopy` compares four reusable COPY slots against D3D11 staging, including a padded row pitch, on a D3D12 adapter. |
| `internal/wgc` | `TestWGCNative30FPSLive` with `WINDOWS_AGENT_WGC_30FPS_TEST=1` requires a continuously updating supported primary display. It checks 300 native frames and ten 1080p event projections over ten seconds, reports gaps and timing, and keeps the pixels in process. |

### Earlier acceptance

On 2026-08-11 the GUI-subsystem recorder ran in an isolated interactive-user
Scheduled Task with `EliteDangerous64.exe` foreground on a 3840x2160 HDR
display. The final persistent-WGC implementation recorded 24 consecutive
samples with zero gaps. The downloaded range contained 6-frame and 10-frame
H.264 segments; `ffprobe` verified 1920x1080, 1 FPS, and exact 6/10 second
durations. A decoded frame verified orientation, GPU HDR tone mapping, and the
actual Elite Dangerous scene.

During the later frame-tap/Gemma integration run, Evidence advanced from 5 to
9 frames with zero gaps and zero tap failures while Visual Log performed model
inference. The pre-existing capture Agent and event stream retained their PIDs,
proving this recorder did not depend on or disrupt screenshot requests.

On 2026-08-12 the final contact-sheet artifact decoded eight consecutive
committed Elite Dangerous samples into a labelled 4x2, 1920x600 JPEG in 997 ms.
The decoder accepted Media Foundation's 1920x1088 H.264 storage surface only
after validating its explicit 1920x1080 minimum display aperture; the rendered
frames were visually checked for correct orientation and row-major UTC labels.
An invalid grid returned HTTP 400 and a cell reaching the active segment
returned HTTP 409. Evidence advanced from 14 to 17 frames during the bounded
run with zero gaps and zero frame-tap failures. The isolated task, listener,
token, and private video data were removed; the existing Capture and Event
processes retained PIDs 15032 and 21072.

Later on 2026-08-12, isolated PC runs on Windows build 26100 verified
borderless permission and `IsBorderRequired=false`. The exact final Recorder
artifact reached three advancing frames with zero gaps and zero frame-tap
failures while the exact final OSD artifact displayed the new fixed yellow dot.
Stopping the Recorder task without a graceful in-process stop removed the dot
within the next poll while the isolated OSD remained running. The isolated
tasks, token, binaries, and private recordings were then removed; the installed
Capture Agent, Event Stream, and production OSD retained their original
processes.

The initial finite-run refactor was accepted on the same Windows build with
the game foreground. At that version, process startup returned `idle`,
`finite:true`, and both duration limits at 1200 without opening WGC or showing
the OSD dot. An explicit
15-second run returned HTTP 202 with an immutable 15-second deadline, moved
from `starting` to `recording`, rejected a concurrent start with HTTP 409, and
completed 28 milliseconds after its deadline while the control process and
listener remained alive. It committed 15 frames, zero gaps, zero tap failures,
and zero missing slots across 5-second and 10-second 1920x1080 H.264 segments;
both reported 1 FPS and exact matching durations. The yellow OSD dot appeared
only during recording and disappeared after automatic completion. An
over-limit request returned HTTP 400, and a later `{}` start returned an exact
1200-second deadline. The isolated tasks, listener, token, binaries, and
private recordings were removed; the pre-existing Capture Agent, Event Stream,
and production OSD retained their original processes.

The one-hour limit update was then accepted with the final Recorder artifact in
another isolated interactive-user task. Idle status advertised a 1200-second
default and 3600-second maximum. An omitted duration produced an exact
1200-second deadline, an explicit 3600 produced an exact 3600-second deadline,
and 3601 returned HTTP 400. Both accepted starts entered `recording`; the first
then committed explicit foreground-mismatch gaps because the target game was
not foreground, so no valid video frame is claimed by this API-boundary test.
The isolated task used its own frame tap and was removed with its token,
binaries, and private data. The pre-existing production Recorder retained its
process and listener throughout.

No automatic retention or deletion policy exists. Runtime video, manifests,
tokens, and logs are private operator data outside the public repository.
