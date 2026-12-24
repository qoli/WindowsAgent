# Action OSD

## Status

**Landed.** The maintained companion, explicit activity contract, Ephemeral
Action Sequence projection, Evidence recording indicator, bounded startup
reconstruction, installer, lifecycle expiry, and live event client are
implemented and tested. Real-device acceptance used
`elite-dangerous/select-contacts-panel` over a live 4K HDR game. The installed
production task excludes the OSD from capture. The original card presentation
was subsequently replaced by the landed compact viewfinder presentation. The
recent-capture indicator was accepted in the signed-in session: one real
capture kept its signal active through 497 ms, the cyan indicator window was
visible with full alpha during that interval, it automatically hid afterward,
and display affinity 17 excluded it from the committed WGC image.

## Responsibility

The Action OSD is a display-only projection of the existing `action.runs`
stream, the PC-local Evidence recording-presence signal, and the PC-local
recent-capture signal. It never invokes, stops, retries, or changes an Action,
Evidence Recorder, or capture request. A missing or failed OSD alters none of
those processes.

The Host owns lifecycle presentation from `action.started`,
`action.completed`, `action.failed`, and `action.cancelled`. A Streaming Action
owns its human-readable activity semantics and publishes them explicitly with:

```python
stream.activity(message="Throttle set to 100%", level="info")
```

`message` is one canonical line of at most 160 Unicode characters. `level` is
exactly `info`, `warning`, or `error`. Invalid activity fails the Streaming
Action call explicitly. The OSD does not infer presentation from arbitrary
domain payloads and does not tail process logs as a substitute.

An Ephemeral Action Sequence remains one OSD session and one correlation
chain. `action.sequence.step.started` selects the current child Action and adds
the Host-owned `Step n/total` record. The OSD unwraps only a schema-valid
`action.activity` from `action.sequence.child.event`; arbitrary child domain
payloads are not converted into display text. Child output and step completion
advance validation without creating another OSD session. Only the parent
`action.completed`, `action.failed`, or `action.cancelled` sets terminal
presentation. Missing, out-of-order, unknown, or provenance-mismatched Sequence
events fail the OSD stream explicitly.

## Display

The overlay occupies a compact transparent region at the top-left of the
foreground monitor. It has no panel, card, border, status label, elapsed time,
or per-record timestamps. A fixed cyan dot is visible while the Capture Agent's
session-local `Local\WindowsAgent.Capture.Recent.v1` signal reports a full or
region capture accepted within the last 500 ms. Consecutive captures extend
the same visible interval rather than accumulating or replaying flashes. The
signal does not claim capture success and is not written to the durable event
journal.

A fixed yellow dot is visible while at least one
Evidence Recorder owns the signaled session-local named event
`Local\WindowsAgent.Evidence.Recording.v1`. The OSD opens and closes a fresh
observer handle on every polling interval; it never keeps the kernel object
alive after the finite run stops or the Recorder exits. An absent event means
recording is stopped. An
unexpected open or wait failure is fatal rather than rendered as a guessed
state.

While an Action is running the OSD also shows a fixed-size
red dot that alternates every 1000 milliseconds between fully visible and fully
absent, the short current Action name (the final segment of its canonical ID),
and at most three distinct activity records from oldest to newest. During a
Sequence the short name is the active child Action rather than
`ephemeral-action-sequence`; each new step clears the previous child's records
and begins with `Step n/total`. There is no
fade, opacity ramp, size change, or color change. The full canonical ID remains
in the event model. The newest record is
visually strongest. Text and the status dot are flat colors with no outline,
shadow, contrast plate, or readability fallback; insufficient contrast against
the foreground content is accepted. A running Action remains visible even when
no new activity has arrived.

Terminal presentation is `DONE`, `STOPPED`, or `FAILED`. Successful and stopped
Actions remain for three seconds; failed Actions remain for eight seconds. The
compact presentation does not render those status words: a static green, grey,
or red dot communicates the respective terminal state until expiry.

All windows are topmost, layered, click-through, tool-only, and non-activating.
They follow the foreground monitor and are excluded from capture by default.

## Process boundary

`windows-action-osd.exe` is an independent GUI-subsystem companion in the
signed-in interactive session. It reads the authenticated loopback event API.
The recording and recent-capture signals are read-only, session-local,
unauthenticated, and carry no frame, request data, control, game identity, or
authoritative success state.

Action OSD and Event Web pin a common replay boundary per consumer. Each
reconstructs up to the last 256 global records after its explicit
`minimum-event-cursor`. If this window begins inside an Action Sequence, the
consumer looks up the parent in the Action index and reads the missing
prefix from paged Action history. Pending parents are included even when
they have no recent records. The reducer validates each selected parent and
child in order. It retains up to 256 simultaneous sequence contexts by
invocation ID while displaying one Action. Interleaved Actions cannot erase
another parent's active step.

The minimum cursor is a hard lower bound. A value beyond the journal tail
fails startup. Reconstruction cannot cross that bound to supply a missing
parent. A rejected event blocks the subscription with its sequence and last
accepted cursor available on `/healthz`. A transport disconnect reconnects
to the same journal from that cursor. Reconstruction emits no live
notifications and never changes the journal or the configured minimum.
