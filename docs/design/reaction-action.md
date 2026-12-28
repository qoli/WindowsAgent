# Reaction Action

## Status

**Partially landed.** The Capture Agent accepts caller-registered, time-limited
visual watches. Each registration requires active Visual Log and an Evidence
recording that publishes to the shared 1 Hz frame tap. The watch invokes one
detector with rectangle coordinates per eligible slot and starts an existing
Streaming Action at most once, on the first match.

## Registration

`POST /v1/reaction-actions/register` binds the current foreground process and
its Rule. The caller supplies four fields. The IDs in this example are
illustrative.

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
| `detector` | The ID of a public finite Action in the same Rule. Its input schema accepts the four coordinates from `region` and its output schema declares a JSON boolean. |
| `onMatch` | The ID and schema-validated inputs of a public Streaming Action in the same Rule. The host resolves and validates it before arming the watch. |

An accepted registration returns HTTP `202` with an invocation ID,
`expiresAt`, and watch and stop targets. The `Location` header points to the
existing invocation status resource. Registration uses the Capture Agent's
network reachability boundary and resolves both IDs from the public Action
catalog of the foreground Rule. The
[Action Registration Model](action-registration-model.md) covers eligibility
and declarations in `rule.json` for the read-only registration catalog.

## Detector function

```text
detector(x1, y1, x2, y2) → Bool
```

Reaction supplies these arguments as the flat JSON inputs object
`{"x1":120,"y1":80,"x2":560,"y2":150}`. The Action returns a JSON root
`true` or `false`. The Rule owns the detector's implementation, including how
it uses the coordinates, obtains its inputs, and decides the result. An OCR
detector can obtain an image for the rectangle and test for a keyword.

## Shared 1 Hz source

Before accepting the registration, the host verifies both prerequisites using
the authenticated local status interfaces and the configured frame tap.

- `GET /v1/visual-log/status` reports `active` for the configured Visual Log
  session that uses the tap and targets the owning Rule. See [Visual Log](visual-log-runtime.md).
- `GET /v1/evidence/status` reports `recording` for a run publishing frames to
  that same tap. The tap must be readable and have a frame from the current
  run. See [Evidence Recorder](evidence-recorder-runtime.md).

The host returns HTTP `503` with `reaction_source_unavailable` for an
unavailable source. On acceptance, it records the Visual Log session ID and binds
the watch to the Evidence run ID and tap. The Watchdog owns Visual Log
process availability. The operator or caller starts the finite Evidence run
through its existing control interface before registering.

```mermaid
flowchart LR
    Evidence["Evidence Recorder"] --> Tap["Shared 1 Hz frame tap"]
    Tap --> VisualLog["Visual Log"]
    Tap -->|Fresh slots| Reaction["Reaction Action"]
    VisualLog -. Active at registration .-> Reaction
    Reaction -->|First true| Target["Streaming Action"]
```

The tap publishes the first 1920×1080 BGRX frame accepted for each UTC
second. A high-rate recording may have an earlier gap within that second.
The event keeps the real frame sequence and observation time. Use the event
slot as the cursor, since adjacent events can skip source sequences.
Higher live, history or recording rates never schedule extra detector calls.

Each consumer keeps its own cursor on the local shared-memory tap. Reaction reads
slot metadata to pace its detector calls. Visual Log produces its untrusted
descriptions at its own configured interval.

## Matching and handoff

The watch considers slots with scheduled and observed timestamps after
acceptance, with at most one evaluation per slot and one evaluation in flight
per registration. It reads the newest available slot after the previous one.
A slot that was overwritten while the detector ran is skipped. A gap or an unchanged tap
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
| `COMPLETED` with outcome `started` | The target invocation was accepted. The output includes its `targetInvocationId`, `targetWatch`, and, for interruptible targets, `targetStop`. |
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
foreground executable, detector ID, and target Action ID. The target's
`action.started` records the `action.reaction.matched` event ID as its
`causationId`. The target's own events report its execution outcome.

## Windows trial

On 2026-12-05, Capture Agent `0.1.16-reaction-action-trial` ran two
registrations in a signed-in Windows session with Elite Dangerous in the
foreground, active Visual Log, and a shared Evidence run.

- With no target lock, the Reaction completed as `expired`. Its watch
  replay contained the start and terminal events.
- With the target already locked, the first eligible slot matched. The
  Reaction started one `elite-dangerous/return-to-main-menu` invocation.
  Its start event linked to the match by `causationId` and its terminal
  output reported two main-menu confirmations. A fresh capture
  independently showed the main menu.
