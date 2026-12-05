# Reaction Action

## Status

**Draft.** This proposal gives callers a finite watch that invokes a
detector with rectangle coordinates on the shared 1 FPS Evidence cadence.
Registration requires an active Visual Log session. The first eligible
match starts an existing Streaming Action at most once per registration.

## Registration

The registration binds the current foreground process and its Rule. The
caller supplies four fields. The IDs in this example are illustrative.

```json
{
  "durationSeconds": 30,
  "region": {"x1": 120, "y1": 80, "x2": 560, "y2": 150},
  "detector": "example/ocr-ready",
  "onMatch": {"actionId": "example/continue", "inputs": {}}
}
```

| Field | Contract |
| --- | --- |
| `durationSeconds` | Positive integer duration in seconds from acceptance. The host returns the resulting `expiresAt`. |
| `region` | Rectangle in the shared 1920×1080 frame. The origin is the top-left pixel. The right and bottom edges `x2` and `y2` are exclusive. The rectangle must have positive area within the frame. |
| `detector` | The ID of the Rule-defined function that receives the four coordinates from `region` and returns a Boolean. |
| `onMatch` | The ID and schema-validated inputs of a public Streaming Action in the same Rule. The host resolves and validates it before arming the watch. |

An accepted registration returns its invocation ID, `expiresAt`, and status,
watch, and stop targets. The caller creates each watch explicitly. The
[Action Registration Model](action-registration-model.md) covers Rule v6
eligibility and catalog declarations.

## Detector function

```text
detector(x1, y1, x2, y2) → Bool
```

Reaction passes the four registered coordinates in that order on every call.
The Rule owns the detector's implementation, including how it uses the
coordinates, obtains its inputs, and decides the result. For example, an OCR
detector can obtain an image for the rectangle and test for a keyword.

## Shared 1 FPS source

Before accepting the registration, the host verifies both prerequisites using
the authenticated local status interfaces and the configured frame tap.

- `GET /v1/visual-log/status` reports `active` for the configured Visual Log
  session that uses the tap and targets the owning Rule. See [Visual Log](visual-log-runtime.md).
- `GET /v1/evidence/status` reports `recording` for a run publishing frames to
  that same tap. The tap must be readable and have a frame from the current
  run. See [Evidence Recorder](evidence-recorder-runtime.md).

The host rejects an unmet prerequisite with an error naming the unavailable
dependency. On acceptance, it records the Visual Log session ID and binds
the watch to the Evidence run ID and tap. The Watchdog owns Visual Log
process availability. The operator or caller starts the finite Evidence run
through its existing control interface before registering.

```mermaid
flowchart LR
    Evidence["Evidence Recorder"] --> Tap["Shared 1 FPS frame tap"]
    Tap --> VisualLog["Visual Log"]
    Tap -->|Fresh slots| Reaction["Reaction Action"]
    VisualLog -. Active at registration .-> Reaction
    Reaction -->|First true| Target["Streaming Action"]
```

Evidence produces one 1920×1080 BGRX frame per successful 1 FPS slot. Each
consumer keeps its own cursor on the local shared-memory tap. Fresh slots
pace Reaction's detector calls. Visual Log produces its untrusted
descriptions at its own configured interval.

## Matching and handoff

The watch schedules detector calls from slots scheduled and observed after
acceptance, with at most one evaluation per slot and one evaluation in flight
per registration.
It reads the newest available slot after the previous one. A slot that was
overwritten while the detector ran is skipped. A gap or an unchanged tap
cursor leaves the watch waiting while the bound source is available. A
`false` result also keeps it waiting. A detector or tap error ends the watch
with an explicit failure.

The tap supplies the frame's foreground executable and timestamps. The host
checks that executable against the bound Rule and obtains exact process
identity from live foreground snapshots. It verifies the same foreground
process and Evidence run again at handoff. A foreground change or the end
or replacement of the bound Evidence run ends a pending watch with an
explicit reason.

The first `true` can trigger a handoff, including on the first eligible
frame. The host serializes match recording, expiry, cancellation, and
dispatch authorization for the registration. It commits the match before
dispatch and grants the single start attempt only while the watch is pending
and before `expiresAt`. The attempt uses the
[existing Streaming Action invocation path](streaming-action-runtime.md).

## Completion and evidence

| Reaction result | Meaning |
| --- | --- |
| `COMPLETED` with outcome `started` | The target invocation was accepted. The result includes its invocation ID and watch target. |
| `COMPLETED` with outcome `expired` | The deadline elapsed before handoff. |
| `CANCELLED` | Stop won before handoff. It cancels any in-flight detector evaluation. |
| `FAILED` | A source, foreground, detector, journal, or target start failure ended the registration. The outcome records the failing stage. |

After handoff the target owns its status, watch, terminal result, and stop
behavior as declared in its existing execution contract. On Agent restart,
pending watches and interrupted handoffs receive a terminal failure record.
A later watch requires a fresh registration.

The event journal records the registration, match, and terminal result.
The match record identifies the Evidence run and slot that scheduled the
detector call, the slot's scheduled and observed timestamps, the rectangle,
foreground executable, detector ID, and target Action ID. A successful
handoff links the Reaction invocation to the target invocation. The
target's own events report its execution outcome.
