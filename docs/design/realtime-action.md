# Realtime Action

## Status

**Partially landed.** Realtime Action defaults to local Qwen4 Streaming.
The [Go episode runner](../../cmd/realtime-action/README.md) combines
[Evidence pull v1](evidence-pull-transport.md), [native Qwen4 inference](../../cmd/qwen4-runtime/README.md),
a continuous decision session and foreground-bound input. The
[Python CLI](../../tools/realtime_action/streaming/README.md) remains an
experiment. Both use complete model replies as decision boundaries.
The [original GPT-Realtime design](realtime-action-retired.md) is retired.
Its ordered plans, Decisions calls, OCR resolver and campaign map tool are
historical experiments. They are neither dependencies nor fallback options.

## Responsibilities

- **Astra** preserves the user's goal and scope, chooses a strategy and
  writes fixed per-stage prompts and a guide plus an independently understandable visible
  completion condition. Follow the [authoring contract](../../.agents/skills/realtime-action-guide-authoring/SKILL.md).
  Guide authoring grants no permission to operate a live surface.
- **The selected model** reads the unmarked screen, chooses one operation, and locates
  any pointer targets on the same image. It checks effects and decides
  when to stop.
- **Go Runtime** exposes tools, runs the inference loop, streams the latest
  screen and reports execution facts. It has no task policy. The Guideline
  goes to the selected model intact. The runtime must not infer permissions, quotas,
  progress, correctness or recovery steps from it.

## Required loop and acceptance

```text
Continuous frame pull    → four fresh frames on the same binding
                         ↓
                      ┌─ Stability (pin fourth frame) ── WAIT → fresh turn
                      │  ↓ READY
                      │  staged                 direct
                      │  Observe → Decide   or   ACT
                      │           ├── DONE / HANDOFF → Astra
                      │           ├── WAIT → fresh turn
                      │           ↓
                      │  Locate each pointer target, if any
                      │           ↓
                      │  Check binding and record visual changes
                      │           ↓
                      │  Dispatch → Receipt
                      │           ↓
                      └─ Fresh post-receipt capture
```

Astra supplies one guide. The selected model owns every visual judgment. Each turn
starts with four eligible captures on one binding. Stability sees all four.
The trusted launcher chooses `mode`. The default `staged` path runs Observe and
Decide. The `direct` path runs ACT once. Both paths use only the fourth
image for the decision and any locator requests. New publications keep
replacing the latest slot during prefill and decoding. A pixel change
cannot interrupt inference or veto a valid command. The host records
the change even if it affects the target. The model checks the effect using
a frame acquired after the receipt and chooses how to proceed.

Honor authorized commands even if the target seems wrong. Report
transport, authorization and binding facts without advice. Preserve
receipts, the objective and the guide across foreground transitions.
A receipt proves delivery only. Astra checks the original goal after exit.

Test the production episode path with these independent oracles:

| Stimulus | Required evidence |
|---|---|
| Stability replies WAIT | One request, one decision, no reading, preflight, input or receipt. A fresh capture barrier precedes the next turn. |
| Stability replies READY despite motion | Continue on the fourth frame. Pixel changes cannot suppress a valid proposal. |
| ACT chooses two points for a drag | One ACT request, both original and native coordinates, one guarded drag, no locator inference |
| ACT mixes a point and a local locator | Run just the selected locator on the pinned image. Preserve endpoint order and dispatch only after both resolve. |
| The remote model connection drops before a complete answer | Record the failed inference and discard the turn. Acquire four new frames for Stability. Keep the previous receipt and never dispatch a partially located proposal. |
| Replace A by B during prefill in the same foreground | Finish A exactly once, honor its command, use the newest eligible frame on the next turn |
| Same pixels at a higher sequence or continuous animation | Make progress and use the newest published image for the next turn |
| Change pixels after a decision without changing foreground or display | Preserve the command and observe the effect on the next frame |
| Loading completes while handing off | Honor HANDOFF and let Astra check the fresh screen |
| Return a retired command | Discard the answer without extra tool inference or input, then decide on the latest full frame |
| Wrong placement, delay or missing effect | Model sees the target descriptions, receipt and new screen, can correct, wait or hand off |
| Change foreground A to B to A, STOP, uncertain write | Revoke stale work, respect cancellation, never replay uncertain input |
| Claim success | End without another inference, then Astra assesses the goal |

Use real Windows evidence for final acceptance. Score intended versus
delivered actions, visible effects and the final state separately. Do not
provide the grader's expected moves or labels to the executor.

## Device boundary

The runner attaches one [device](../../internal/realtime/device.go) and
uses the same feed, inference session, guard and receipt loop for both
transports. Windows keeps its Evidence lease and direct input adapters.
An explicitly selected local [Unix socket](../../cmd/realtime-action/device-protocol.md)
implements `frame-stream-v1` plus optional `input-action-v2`. Local input
preflight supplies the cursor origin for pointer gestures. Optional TEXT
and PRESS capabilities specify character limits and supported keys.
Keyboard dispatch uses the same fresh-frame guard and receipt lifecycle.
Go samples the same
[motion curves](../../internal/pointermotion/motion.go) used by Windows.
One dispatch carries the unpressed approach, button delays and any held
drag path. Device code schedules those samples and owns release. The
[Arc process](../../tools/realtime_action/arc_bridge/README.md) uses only
these wire contracts. Other device implementations can implement them
without importing Go packages, accessing inference settings or emulating a
Windows foreground. Local device tests cover the common loop. Windows
capture and injection still need signed-in Windows acceptance.

## Windows capture boundary

The [Evidence Recorder](evidence-recorder-runtime.md) owns persistent WGC
sampling. [Evidence pull v1](evidence-pull-transport.md) provides a native
frame on demand over loopback or optional mutual TLS. A reader can request
a post-receipt clock barrier in the same round trip. The Go inference client
preserves run, sequence, foreground epoch, Rule generation and Windows clocks
through inference. The episode runner checks the
active binding and a newer native frame before dispatch.
The Python experiment still uses its capture helper. Reaction continues to
use the separate 1 Hz tap.

## Inference selection

The [Go launcher](../../cmd/realtime-action/README.md#inference-profiles)
resolves trusted model settings and `tools` overrides once per
episode. Each tool's effective `api` selects local Qwen4, OpenAI Realtime,
Responses or a Chat Completions adapter. Configuration stays outside the
guide and task. All tools share one Evidence feed and one turn owner.
Changing encoders preserves the pinned native image and coordinate basis.
Decide or ACT uses its own tokenizer and output budget when fitting local history.
Workers start on demand. A local worker can share visual features across
requests with different sampling settings when its model and grid match.
The manifest records the mode and resolved tool settings. Its runtime
summary comes from Decide or ACT. A fully specified tool table needs no base
worker. Offline `--check-all` also validates a declared base and settings
superseded by command-line options.
Each adapter implements one frame and decision contract. With Chat
Completions the profile can specify the exact model ID returned by a
gateway and the field used for output limits. A mismatch ends the request. No
provider is a fallback for another. API mode sends resized unmarked PNGs
and the stage prompt to the selected endpoint. The API supplies no input
tools. The existing Go parser, permissions, evidence barriers, cancellation
and foreground checks apply to every model. The experimental API adapters
require signed-in Windows acceptance before live deployment.

The runner assigns a turn ID once it has a complete Stability window.
Failure during that turn, through input preflight, discards the unsent
proposal. The journal retains the cause and the runner advances the capture
barrier before the next Stability window. The rule is independent of the
tool and error code. For example, a model disconnect, request timeout or
failure to locate the second drag endpoint cannot replay a request, spend
an input or erase an earlier receipt. A parsed decision still counts.
Only model output errors and locator misses supply corrective feedback.
STOP, episode deadlines, lost capture or journal integrity and uncertain
dispatch remain terminal.

## Resident inference

The Go [runtime](../../cmd/qwen4-runtime) owns one local JSON-lines connection,
one Evidence reader or offline fixture root, one vision worker and
one dedicated Strata Metal language process. It never starts a recording
or attaches to a running chat server. Both Go launchers use the Strata GPU reader.
It receives lossless RGB pixels at the configured grid through a private FIFO.
The language process reads the SVE1 features over a private pipe.

An observation has a single opaque handle. By default the first question
computes all visual features. Further questions can branch from the
image-only prefix. New observations invalidate the old handle even if the
pixels match.
Cancellation discards the answer and drains the interrupted request before
another can start. A tool group releases a broken worker and starts the
same plan on its next use. A standalone stream without a plan stops if
its borrowed worker fails.
An answer is evidence for the episode runner. It grants no input authority.

The [Go stream](../../internal/qwen4/stream.go) separates the Evidence
pull loop from the decision owner. The episode samples the latest slot
immediately before Stability. Its four references appear in `stabilityFrames`.
Every branch records the fourth frame's sequence, digest and epoch.
Local Qwen4 Stability defaults to 512 × 288, independent of the base grid.
Observe and Locate on the same worker share an image checkpoint for the
current frame. Decide and ACT share a text checkpoint across turns. Both paths
use the same current visual features. Checkpoint eviction can increase
prefill work without changing the history sent to the model.
The [session](../../internal/realtime/session.go) calls the worker directly.
STOP and binding revocation remain independent of frame publication.

With `--reuse-identical` (on by default for all-local Qwen4 episodes),
byte-identical frames in a Stability window share one encode while retaining
four ordered image records. A later verified frame can reuse the last image's
features and image-only prefix if the complete native digest, geometry,
reader and foreground binding still match. The episode checks the source
against the last model read, independently of any intervening dispatch
guard. A fresh frame, new answer and all input checks are still required.
Changing even one pixel requires a new encode. No historical images enter
the decision prompt. The [Strata experiments](../../cmd/qwen4-runtime/README.md#prefix-reuse-and-interruption)
found an incorrect current reading with both incremental and recomputed
image history.

## Conversation and receipts

The [Go session](../../internal/realtime/session.go) has one owner, one
immutable task with a goal, guide, visible completion condition and fixed
per-stage prompts. Optional multiline prompts apply only to their own stage.

In [direct mode](../../cmd/realtime-action/README.md#direct-mode), ACT replaces
steps 1 and 2 below. Local Qwen4 runs Stability and any requested VLM
localization. Only ACT can use a remote model. It sees the goal, guide,
completion condition, optional `task.actPrompt`, granted actions, enabled
locators, retained history, feedback and pinned image. It returns one JSON
action. Each pointer endpoint may use an enabled local locator or a direct
`point` with integer x and y from 0 to 999 inclusive, measured from the
top left of the full frame. A point maps to native pixels without a worker.
Both modes share validation, dispatch, cancellation and receipt handling.

0. **Stability** asks the model whether the screen is settled enough to use.
   One request contains four separate full-screen images in capture order.
   Internal instructions define the comparison and the two valid replies.
   The external layer is the complete, unchanged `task.guide` shared with
   Decide or ACT, followed by any `task.stabilityPrompt` for task-specific motion cues.
   Stability receives no execution history or pixel statistics.
   All four must be fresh after a receipt or wait. Sequence numbers must
   increase even when pixels are identical. A binding change discards
   the window. The model decides whether visible motion matters.
   `WAIT` uses the ordinary wait barrier and ends the turn immediately.
   `READY` continues on the fourth frame without spending a decision.
   Any other answer is discarded before further inference.
1. **Observe** uses the pinned full image, goal and complete `task.observePrompt`
   to suggest useful actions with visible targets or explain the visible state.
   It receives no guide, completion condition, history or receipt. Decide sees
   the multiline suggestion and can correct or reject it. Only Observe sees
   its dedicated guidance. Tasks omitting that field retain the first-line
   visual question, `LATEST SCREEN NOW` reading and legacy command grammar.
2. **Decide** uses a system message for its role and JSON output contract.
   The user message starts with the goal, guide, completion condition and
   optional decision guidance. Each retained turn appends a JSON line with its
   observation, command and receipt. Feedback, the current Observe text and
   the pinned frame follow. A question after the frame asks for one action.
   Pointer actions supply one complete [locator request](../../cmd/realtime-action/README.md#pointer-targets)
   per endpoint. A drag uses `target` and `destination`.
3. **Locate** validates both requests before detection. Detector arguments
   come directly from Decide or ACT. By default
   PP-OCR reads a label near a required 8×8 ROI cell. If the first crop has
   no match or only low-confidence matches, Locate retries once on the same
   frame with each edge extended by 25% of the crop's corresponding dimension,
   clipped to the frame. A miss can then use the existing wider search.
   Multiple confident exact matches remain ambiguous. SAM 3 finds visual objects and
   Grounding DINO Tiny finds the required container on the same full frame. Go uses the full-frame
   `position` to choose the nearest container center among qualifying boxes.
   Ties and requests without a position use the highest confidence.
   Go filters object centers by the selected container before resolving the requested spatial
   order and native center. Only explicitly enabled `locate-vlm` uses the
   `locate` inference profile and `task.locatePrompt` for normalized
   coordinates. All searches stay on the pinned frame. An unresolved
   target returns a failure to the next decision without switching tools.
   Keyboard and non-input commands skip this stage.

History omits location answers and literal TEXT arguments. A bad location
discards the entire proposal. See [retired tools and profile migration](realtime-action-tools-retired.md).

The [local tool protocol](../../internal/realtime/tool.go),
`windowsagent-realtime-tool-v1`, has no network listener. Its call binds a
unique turn ID, source and newer guard references and one literal input.
Pointer calls carry native screen coordinates. `CLICK` and `RIGHT` select
the button and optionally carry ordered physical `modifierKeys`. The Harness resolves local
bindings once when authoring the guide and grants. The model chooses a literal
combination and locates its target separately. The adapter checks the complete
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
leaving the model to check its effect. HANDOFF and DONE end the
conversation. See the [native replay scenarios](../../cmd/qwen4-runtime/README.md#conversation-acceptance).

## Execution and foreground changes

The producer continues to pull frames during inference and input.
The [episode loop](../../internal/realtime/episode.go) takes a fresh guard
after preflight and checks the latest binding again before dispatch. A revoked foreground binding requires a new observation.
A parsed decision
spends one decision even if the proposal is later discarded or vetoed.
A rebind before a decision only spends elapsed time. The episode deadline
still includes startup and discarded work.

A pointer proposal needs a location on the decision image and a cursor
and button preflight. A keyboard proposal skips localization. Both
paths use one post-preflight capture. Evidence enforces acquisition freshness.
A foreground change invalidates pending input even if the original window
returns. The next turn retains the task and receipt history.

The `guard` and `input.sending` journal events compare their frames with the
pinned observation. Their `changes` fields report digest, native full-screen
and overlapping tile differences. Pointer events also report the target
neighborhood and, for a drag, the destination. None of these metrics enter
the model prompt or the authorization check. Neither terminal command waits
for another frame.
A stable region cannot establish identity or keyboard focus.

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

After `DONE`, record `model_done` and exit. Runtime performs no further
inference. The model claim leaves `accepted=false`. Astra checks the
original goal separately after exit using a fresh screen and the execution
record. Keep execution traces and receipts outside the checkout.

Evaluate model choices on completed tasks, time to the verified result
including recovery, and failure or handoff rates. An incorrect digit followed
by a model-selected Backspace and a verified correction can succeed. A
matching action on a recorded frame cannot establish recovery. Keep cold
start, decision and post-exit assessment timings separate.

The Go CLI supports ordinary and modified left and right clicks, pointer-only moves, single left-button drags, physical key presses, ordered
chords, time-bounded holds, Unicode text, waiting, completion and handoff.
See the [operation grammar and grants](../../cmd/realtime-action/README.md#explicit-input-authorization).
The model checks progress against the latest full frame and execution history.
Cross-turn key leases and persistent task memory remain open.
Only a new model decision can repeat an input. The guide owns retry strategy.
The CLI supports optional operation grants and caller budgets. With input
enabled, an omitted scope covers the visible desktop. Pixel bounds cannot
guarantee object protection or a once-only semantic operation. Report any
required capability gap before issuing an interactive guide.

The [Go tests](../../internal/realtime) cover authorization, continuous frame replacement,
cancellation, transitions and invocation failures. The
[native episode test](../../internal/evidencehttp/qwen4_episode_test.go)
exercises the production model and reverse mTLS on archived panels with
a simulated input driver. The [Windows acceptance record](../../cmd/realtime-action/README.md#signed-in-windows-acceptance)
covers a real panel and the remaining static-screen capture limitation. The experimental
[Python tests](../../tools/realtime_action/test_streaming.py) and
[offline replay](../../tools/realtime_action/experiments/README.md)
measure separate paths.
