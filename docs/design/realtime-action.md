# Realtime Action

## Status

**Partially landed.** Realtime Action uses local Qwen4 Streaming exclusively.
The [Go episode runner](../../cmd/realtime-action/README.md) combines
[Evidence pull v1](evidence-pull-transport.md), [native Qwen4 inference](../../runtimes/qwen4-vision/README.md),
a continuous decision session and foreground-bound input. The
[Python CLI](../../tools/realtime_action/streaming/README.md) remains an
experiment. Both use complete model replies as decision boundaries.
The [original GPT-Realtime design](realtime-action-retired.md) is retired.
Its ordered plans, Decisions calls, OCR resolver and campaign map tool are
historical experiments. They are neither dependencies nor fallback options.

## Responsibilities

- **Astra** preserves the user's goal and scope, chooses a strategy and
  writes one fixed guide plus an independently understandable visible
  completion condition. Follow the [authoring contract](../../.agents/skills/realtime-action-guide-authoring/SKILL.md).
  Guide authoring grants no permission to operate a live surface.
- **Qwen4** chooses one operation directly from the current unmarked screen,
  the goal, the entire guide and available execution history. It can request
  a grid or magnified views before committing to an action. For a click it
  locates the target from its own description and the latest screen. It checks
  effects and decides when to stop.
- **The Harness** captures frames, checks authorization and freshness,
  enforces budgets, dispatches foreground-bound input through WindowsAgent
  and records evidence. It can reject a proposal but cannot replace the
  target or decide that a visual goal has been met.

## Required loop and acceptance

Astra supplies one guide. Qwen4 owns the loop. At every inference boundary
sample the latest verified frame, including after a visual tool. A frame
is immutable for one request. Replace obsolete in-flight work by cancelling
and draining it, then ask again on current evidence. Never splice pixels
into running generation. Discard dependent proposals when their evidence
changes. Preserve receipts, the objective and the guide. Neither advancing
sequence numbers nor unrelated animation alone should starve inference.

Qwen4 may request further views, act, wait, finish or hand off. No fixed
READ or application-specific planner intervenes. Tell it what was actually
sent, which requests were blocked and what remains unverified. A receipt
is evidence of delivery only. Use a fresh observation to check effects.
Astra checks the original goal after exit.

Test the production episode path with these independent oracles:

| Stimulus | Required evidence |
|---|---|
| Replace A by B during prefill in the same foreground | Cancel A before natural completion, drain, answer B, zero writes from A |
| Same pixels at a higher sequence, or unrelated motion | Make progress and use the newest published image for the next request |
| Change evidence between a crop and a decision or before dispatch | No stale tool results or old input, replan on the new state |
| Loading completes while handing off | Reconsider on the changed screen |
| Ask for a grid, another view and then an operation | Full guide at each decision, no hidden choice or arbitrary view count |
| Wrong placement, delay or missing effect | Model sees the delivered endpoints and new screen, can correct, wait or hand off |
| Change foreground A to B to A, STOP, uncertain write | Revoke stale work, respect cancellation, never replay uncertain input |
| Claim success | Independent fresh proof followed by goal assessment |

Use real Windows evidence for final acceptance. Score intended versus
delivered actions, visible effects and the final state separately. Do not
provide the grader's expected moves or labels to the executor.

## Windows capture boundary

The [Evidence Recorder](evidence-recorder-runtime.md) owns persistent WGC
sampling. [Evidence pull v1](evidence-pull-transport.md) provides a native
frame on demand over loopback or optional mutual TLS. A reader can request
a post-receipt clock barrier in the same round trip. The Go inference client
preserves run, sequence, foreground epoch, Rule generation and Windows clocks
through inference and independent verification. The episode runner checks the
active binding and a newer native frame before dispatch.
The Python experiment still uses its capture helper. Reaction continues to
use the separate 1 Hz tap.

## Resident inference

The implementation notes below describe the original P2/P3 baseline. The required loop above governs changes.

The Go [runtime](../../cmd/qwen4-runtime) owns one local JSON-lines connection,
one Evidence reader or offline fixture root, one MLX C++ vision worker and
one dedicated Strata Metal language process. It never starts a recording
or attaches to a running chat server. Native BGRX goes directly to vision.
The language process reads the SVE1 features over a private pipe.

An observation has a single opaque handle. By default the first question
computes all visual features. Further questions can branch from the
image-only prefix. New observations invalidate the old handle even if the
pixels match.
Cancellation discards the answer and drains the interrupted request before
another can start. A broken worker ends the session. An independent check
requires a new capture, an isolated language state and a visible condition.
An answer is evidence for the episode runner. It grants no input authority.

The [Go stream](../../internal/qwen4/stream.go) separates the Evidence
pull loop from the decision owner. One frame is pinned for inference and
one latest sample is available for checks or the next decision. Normal
motion never restarts a question. A revoked binding cancels the request,
including a late successful reply. The stream provides receipt barriers
and a fresh proof check. These are scheduling primitives, with no
authority to choose or dispatch an operation.

Duplex operation here means capture and delivery continue during generation
and tool execution. Only a complete reply can advance a turn. The optional
[interruptible Strata worker](../../runtimes/qwen4-strata/README.md#interruptible-prefill)
checks for cancellation between groups of Metal layers during prefill.
An explicit replacement observation in the JSON-lines runtime cancels the
old question. The worker drains it, discards unfinished state and can then
answer about the new frame. The same mechanism shortens cancellation when
the episode loses its foreground binding. Ordinary Evidence updates still
leave the pinned decision alone. The runner cannot inject new visual
features into an answer in progress. Speculative encoding slowed the current
decision in the [M2 Ultra comparison](../../runtimes/qwen4-vision/README.md#vision-and-language-overlap).

With `--reuse-identical`, a later verified frame can reuse the last image's
features and image-only prefix if the complete native digest, geometry,
reader and foreground binding still match. The episode checks the source
against the last model read, independently of any intervening dispatch
guard. A fresh frame, new answer and all input checks are still required.
Changing even one pixel requires a new encode. No historical images enter
the decision prompt. The [Strata experiments](../../runtimes/qwen4-vision/README.md#prefix-reuse-and-interruption)
found an incorrect current reading with both incremental and recomputed
image history.

## Conversation and receipts

The [Go session](../../internal/realtime/session.go) has one owner, one
immutable goal and guide, and one independently understandable proof
condition. Every decision receives the full guide including its first line.
There is no mandatory screen description. The decision branch sees optional
observations, model actions and receipts across foregrounds
within the available model context. Old coordinates and raw
text input are excluded. Local inspection, localization and proof stay isolated. Equal readings
are a literal text comparison, never a claim about visual progress. Only
the target description and current image reach localization. Optional
[pointer detail](../../cmd/realtime-action/README.md#pointer-detail) adds
one same-frame location on a crop and a local observation after the receipt
barrier. Each view gets an isolated feature key and retains its parent
Evidence identity. Neither local observation nor receipt replaces fresh
full-screen proof.

The decision prompt reports repetitions among the last 16 acknowledged
inputs in the current foreground epoch. It only reports counts of two or
more, including the latest input. It compares the latest command
summary and target (case and whitespace ignored), and clicks with the same
button and modifiers within eight native pixels on each axis of the latest
click. Text comparisons use only character counts. Waits, vetoes and discarded
proposals never count as deliveries. These are observations of commands.
Qwen4 alone judges progress and chooses whether to change approach.

The [local tool protocol](../../internal/realtime/tool.go),
`windowsagent-realtime-tool-v1`, has no network listener. Its call binds a
unique turn ID, source and newer guard references and one literal input.
Pointer calls carry a button and native screen coordinates. A `MODCLICK`
also carries ordered physical `modifierKeys`. The Harness resolves local
bindings once when authoring the guide and grants. Qwen4 chooses a literal
combination and describes its target. The adapter checks the complete
combination, sends one [modified click](windows-action-runtime.md#modified-clicks)
and verifies its ordered key receipts and release. It never translates
key names or sequences independent key and pointer invocations. Keyboard
calls carry exact ordered key names and a duration, or a Unicode string.
The in-memory receipt must match every argument, including the actual
text. Decision history and the serialized call record only the character
count for text. Guides, screen readings and screenshots can still show
what was typed. Keep the whole trace private and never enter secrets.
The host persists the proposal metadata before sending it. Exactly one
acceptance supplies the Windows invocation
ID. The terminal receipt must echo the same call and invocation after
the adapter has validated the result. An acceptance cannot advance
the conversation. Evidence collection continues while the tool runs.

A confirmed input, a wait or a veto each require a fresh observation.
Scope and pointer-busy vetoes are recorded as unsent. They spend a decision
without resetting the previous input or ending the episode on a veto count.
A pre-write supersession discards the proposal. Missing, duplicated, mismatched or uncertain receipts stop
the session without retry. An acknowledgement describes the command,
leaving Qwen4 to check its effect. Handoff and successful verification end the
conversation. See the [native replay scenarios](../../runtimes/qwen4-vision/README.md#conversation-acceptance).

## Execution and foreground changes

The producer continues to pull frames during inference and input.
The [episode loop](../../internal/realtime/episode.go) keeps the original
image pinned through Decide, optional detail views and Locate. Each boundary
checks cancellation and binding revocation. Background animation does
not interrupt a question or prevent the next one. A parsed decision
spends one decision even if the proposal is later discarded or vetoed.
A rebind before Decide only spends elapsed time. The episode deadline
still includes startup, discarded work and proof.

A pointer proposal needs a location on the decision image and a cursor
and button preflight. A keyboard proposal skips localization. Both
paths use one post-preflight capture. Evidence enforces acquisition freshness.
A foreground change invalidates pending input even if the original window
returns. The next turn retains the task and prior observations.

The [pixel comparison](../../internal/realtime/drift.go) records whole-screen,
tile and click-site changes as diagnostics. Neither a stable neighborhood
nor a matching foreground can establish object identity or keyboard focus.

The [Windows adapter](../../internal/realtime/windows.go) binds direct
pointer and keyboard requests to the observed process independently of
installed Rule Actions. It validates the acceptance and polls the same invocation to completion.
The typed receipt includes both the proposal and fresh guard identities.
After a receipt, the next observation must start after that receipt.
Waiting requires a new capture. An uncertain dispatch stops execution
without replay. Cancellation after writing the POST allows a bounded read
of the acceptance, then a stop for that exact invocation and a bounded
wait for terminal status. A lost acceptance or release failure stays
uncertain. A handoff ends the episode. Resolve uncertain effects
through read-only observation before planning a new episode.

## Acceptance and limits

After `DONE`, keep the producer active and request fresh evidence in the same
foreground epoch. The same local Qwen4 model makes a separate judgment
using the visible condition, newly encoded pixels and zero reused tokens.
A negative or uncertain verdict returns to the model for reassessment while the episode remains active.
Only a `YES` verdict after model completion
can produce `accepted=true` in `assessment.json`. Keep execution traces,
receipts and proof outside the checkout.

Evaluate model choices on completed tasks, time to the verified result
including recovery, and failure or handoff rates. An incorrect digit followed
by a model-selected Backspace and a verified correction can succeed. A
matching action on a recorded frame cannot establish recovery. Keep cold
start, first question, same-frame branches and fresh proof timings separate.

The Go CLI supports ordinary and modified left and right clicks, pointer-only moves, single left-button drags, physical key presses, ordered
chords, time-bounded holds, Unicode text, waiting, completion and handoff.
See the [operation grammar and grants](../../cmd/realtime-action/README.md#explicit-input-authorization).
Qwen4 can read native regions or regular grids before deciding and
retain its own guide progress across windows within an episode.
A delivered drag schedules a fresh comparison at both endpoints.
Cross-turn key leases and persistent task memory remain open.
Only a new Qwen4 decision can repeat an input. The guide owns retry strategy.
The CLI supports optional operation grants and caller budgets. With input
enabled, an omitted scope covers the visible desktop. Pixel bounds cannot
guarantee object protection or a once-only semantic operation. Report any
required capability gap before issuing an interactive guide.

The [Go tests](../../internal/realtime) cover authorization, drift,
cancellation, transitions and invocation failures. The
[native episode test](../../internal/evidencehttp/qwen4_episode_test.go)
exercises the production model and reverse mTLS on archived panels with
a simulated input driver. The [Windows acceptance record](../../cmd/realtime-action/README.md#signed-in-windows-acceptance)
covers a real panel and the remaining static-screen capture limitation. The experimental
[Python tests](../../tools/realtime_action/test_streaming.py) and
[offline replay](../../tools/realtime_action/experiments/README.md)
measure separate paths.
