# Persistent WGC Worker Runtime

## Status

**Landed.** The versioned worker protocol, Agent-side generation
owner, borderless WGC/D3D11 runtime, build/install/update
integration, capture-activity projection, and non-replay tests are
implemented and accepted in the signed-in Windows session. Acceptance verified
`borderlessAccess=allowed`, `borderRequired=false`, no yellow capture border,
a 500 ms capture pulse with capture exclusion, sixty alternating region/OCR
calls on one generation, one deliberately failed in-flight capture without
Agent restart or request replay, and a healthy borderless second generation.

## Responsibility

`windows-wgc-worker.exe` is the crash boundary for the Capture Agent's full
and region captures. One healthy worker generation retains its primary-monitor
WGC capture item, D3D11 device and immediate context, and region compute
shader. It executes requests serially on the same locked Windows runtime thread.
Each request creates and closes its own two-frame pool and capture session,
acquiring a frame after that session starts. WGC can stop producing frames for
an unchanged desktop; draining a resident pool and waiting for another frame
made idle desktop captures time out even while the Agent remained healthy.
The new pool cannot contain a frame from an earlier request.

The Capture Agent and the optional F9 listener each own a separate worker
through private framed stdin/stdout. Both can use the same installed binary.
[Binary updates coordinate the two owners](windows-watchdog.md#f9-and-the-shared-wgc-worker)
before replacing that file. The worker is not a service, Watchdog target,
Action, resident inference runtime, or public endpoint. Closing the pipe ends
an idle worker. A dedicated Windows parent-process waiter terminates the
worker if its owner exits even while the WGC thread is blocked inside native
code. The independent Evidence recorder and finite Observer jobs retain
their own capture lifecycles.

The Agent starts and negotiates the initial worker generation during Agent
startup with a bounded two-minute initialization deadline. The worker requests
Windows borderless-capture access, sets `IsBorderRequired=false`, reads the
property back, and only then starts its verification capture session. The
session is closed after initialization. Every request session sets and reads
back `IsBorderRequired=false` before starting. The initialize response reports
`borderlessAccess=allowed` and `borderRequired=false`; the Agent verifies both.
A denied permission, unsupported interface, deadline, or property mismatch
fails initialization explicitly. There is no bordered-capture fallback.

## Display-mode changes

The pool size follows each acquired frame's `ContentSize`, rather than the
monitor size observed when the worker started. A size change makes the old
surface clipped or padded; that frame is closed before `Recreate`, and only a
new frame with matching pool and content dimensions can reach full encoding or
region sampling. The latest size is retained for the next request's fresh
pool. Repeated size changes remain bounded by the original request context and
deadline, without restarting the worker or changing capture provider.

The finite capture and Evidence paths use the same frame-size acquisition
contract. Capture and region metadata use the accepted frame's dimensions;
status queries read the current display mode instead of initialization
metadata. Pool-resize logs record old/new dimensions and the persistent
operation ID, without recording pixels or foreground details.

The 2026-10-31 interactive acceptance observed 3840x2160, 2560x1440, and
3840x2160 captures from one worker PID and start time in Session 1. Each image,
current monitor status, and independent native display measurement agreed.
The opt-in `TestWGCFramePoolResizeLive` also exercised undersized and oversized
buffers against actual 3840x2160 WGC content, verifying replacement texture
dimensions without changing the display mode. Portable tests cover exact
2560x1440/3840x2160 transitions, release-before-recreate, consecutive changes,
invalid content, native errors, and cancellation.

## Failure contract

There is no capture-provider or in-process fallback. A protocol EOF or region
`capture_readback_failed` retires that generation. Because a region capture is
an idempotent observation, one unchanged request may run once on a fresh
generation after a readback failure. Transport EOF retains its separate
five-attempt bound. Each attempt acquires a new frame and revalidates
capture-time foreground identity; no pixels or metadata from a failed attempt
are returned. Recovery, exhaustion, generation, and process identifiers remain
visible in runtime logs. Caller cancellation and the original absolute
deadline bound the complete retry set. Full-capture provider failures,
non-transient failures, and an exhausted region recovery retain the exact final
cause and remain terminal. There is no capture backend, provider, algorithm,
or cached-frame fallback.

Worker stderr is bounded and forwarded into the Agent's runtime diagnostics.
With WGC trace enabled, it records each operation's frame-wait start, frame
arrival, and completion time. Any failure records its operation ID, exact
session or frame stage, elapsed time, and error even when the request deadline
wins the caller-side race.
The installer and complete binary deployment path configure process-scoped
Windows Error Reporting full dumps for both the Agent and worker. Dumps and
runtime logs remain private operator data.

## Protocol and lifecycle

Protocol `2026-12-15-persistent-wgc-binary-v4` carries a successful full
capture as a JSON result with a positive size and null inline content,
immediately followed by exactly that many binary bytes (maximum 128 MiB).
Both peers must negotiate v4. Region and error replies remain JSON only.
The Agent logs full capture stage timings in microseconds. Worker time
includes session setup, frame wait, foreground, readback, conversion,
encoding and cleanup. Payload read and HTTP queue time are separate.

The previous v3 protocol added ordered, native
multi-region requests to `capture/region`. A request uses either the single
rectangle or an array of up to 16 rectangles. The worker maps and budgets
the whole array before reading pixels. It stacks adjacent equal-width source
boxes in a D3D11 texture and reads the group at native density. A width change
or a texture-height limit starts another group on the same captured frame.
The response supplies ordered physical rectangles and one contiguous pixel
buffer. Cancellation or a failed group discards the entire batch.

The first message must negotiate the exact protocol version and return the
worker PID, WGC backend, persistence flag, verified border state, and current
monitor support. Initialization and every later call carry distinct bounded
absolute deadlines. Unknown JSON fields, trailing values, mismatched response
identifiers, oversized frames, and unsupported methods fail explicitly.

After accepting a full or region capture request, the Agent publishes a
session-local recent-capture pulse. The pulse contains no frame, request data,
foreground identity, or success claim and stays active for at least 500 ms
after the latest accepted request. Notification failure is logged once and
does not change capture execution. The OSD is an optional observer; it cannot
invoke, cancel, retry, or make a capture succeed.

The adapter exposes the existing generic `capture.Capturer` and
`capture.RegionCapturer` interfaces. Worker construction, restart policy, RPC,
and process diagnostics remain hidden inside `internal/wgcworker`; WGC and
D3D11 pointer ownership remain hidden inside `internal/wgc`.

## Acceptance boundary

Local Go tests and cross-compilation prove only the protocol and build
contract. Live acceptance must run in the signed-in interactive Windows
session and record:

1. the installed Agent and worker hashes, interactive session, protocol
   version, worker generation, and PID;
2. repeated alternating OCR-sized and heat-sized region captures through the
   real Action path, plus full capture, without Agent restart;
3. one deliberately failed transient in-flight capture where the current
   generation is retired and the unchanged idempotent request succeeds on
   exactly one fresh generation, plus an exhausted case that remains terminal;
4. current foreground identity and domain postconditions independently from
   transport and process health;
5. absence of fallback, changed-request replay, stale-frame substitution,
   orphaned workers, and unbounded crash artifacts;
6. Windows reports borderless access allowed and `IsBorderRequired=false`, no
   yellow capture border remains, and the capture pulse appears without being
   included in captured output or stealing focus.
