# Run one Qwen4 Streaming episode

`realtime-action` is the Go Harness entry point for
[Realtime Action](../../docs/design/realtime-action.md).
The Harness keeps the MLX and Strata workers resident for one episode.
Only Qwen4 reads the unmarked screen, proposes operations, chooses points,
checks their effects and judges the final condition. The Windows service
continues to own capture, foreground checks and literal input.

## Prepare

1. Use the [guide authoring contract](../../.agents/skills/realtime-action-guide-authoring/SKILL.md).
   Keep the original goal separate from the guide. Authorization to write a
   guide does not grant access to a live desktop.
2. [Build the vision worker and select the private artifacts](../../runtimes/qwen4-vision/README.md#build).
   Run `go build -o .build/qwen4/realtime-action ./cmd/realtime-action` from
   the repository root. The Go process uses the native inference library
   directly. There is no Python, cloud service or shared chat server in the loop.
3. Save an immutable UTF-8 JSON document outside the checkout. Set
   `EPISODE` to its absolute path. This read-only example uses a test panel.

```json
{
  "task": {
    "goal": "Recognize the initial test panel without input.",
    "guide": "Read the single word in the colored rectangle.\nRead only. If the word is START on a blue rectangle, DONE. Otherwise HANDOFF. Never click.",
    "condition": "The central rectangle is blue and reads START."
  },
  "scope": {},
  "limits": {
    "decisions": 6, "actions": 0, "seconds": 60, "maxAgeMs": 1700
  }
}
```

The minimal document needs only the task.

```json
{"task":{"goal":"Open the menu","guide":"Find and open the menu. Confirm the result.","condition":"The menu is visible."}}
```

For a single line the operator receives the whole guide and the reader uses a
general screen question. In a multiline guide the first line supplies a custom
reading question and the rest goes to the operator. Live inference uses the
native token context, including the image and output allowance. The episode
file can contain up to 64 KiB. The offline check cannot predict the size of a
future reading.
Use exact field names and omit unused optional constraints. Duplicate,
unknown, null and incomplete fields are errors.

## Check and attach

Check the document and local model metadata without opening a network
connection, starting a worker or issuing input.

```sh
.build/qwen4/realtime-action --check --episode "$EPISODE" \
  --model "$QWEN4_TEST_MODEL" --vision "$QWEN4_TEST_VISION" \
  --strata-profile "$QWEN4_TEST_PROFILE"
```

To allow cancellation during a long Metal prefill, select the private
[two-layer worker profile](../../runtimes/qwen4-strata/README.md#interruptible-prefill)
for both checks and execution. Check for `prefillLayers` in the runtime
identity. The live worker must confirm the same group size at startup.
The default profile and the episode's frame selection policy are unchanged.

For live operation, identify the foreground from a fresh WindowsAgent
capture. Use the same signed-in PC for the trusted WindowsAgent origin and
the [Evidence pull v1 recording](../../docs/design/evidence-pull-transport.md).
The origin has no path or trailing slash. Direct input and inventory use
the existing trusted private WindowsAgent network boundary. Only the
[reader profile](../../runtimes/qwen4-vision/README.md#evidence-mode)
carries the Evidence mutual TLS configuration. Keep the origin, credentials,
profile, run ID and all output private. `EPISODE_OUT` must name a new
absolute directory under an existing directory outside a Git checkout.

```sh
.build/qwen4/realtime-action --episode "$EPISODE" --out "$EPISODE_OUT" \
  --model "$QWEN4_TEST_MODEL" --vision "$QWEN4_TEST_VISION" \
  --strata-profile "$QWEN4_TEST_PROFILE" \
  --origin "$WINDOWS_AGENT_HTTP_ORIGIN" --pull-config "$PRIVATE_READER_PROFILE" \
  --run-id "$EVIDENCE_RUN_ID" --fps 15
```

The recording owner supplies a running Evidence recording. In reverse
mode, wait for the JSON line `event=listening` before the authorized Windows
owner makes the local connect request. In dial mode the Harness connects.
The episode owns only its reader lease. Requested rates are 1–30 fps,
independent of the 1 Hz event tap. Samples can be replaced before use.
Neither configuration nor requested fps guarantees inference throughput.
The default vision size is 960×544, with 510 visual tokens. Guards, saved
evidence and input coordinates use the full native primary display.

### Repeated frames

The default is to encode every new decision frame. To enable
[exact image reuse](../../runtimes/qwen4-vision/README.md#prefix-reuse-and-interruption),
add `--reuse-identical` to the check and run commands. Both the check
result and `manifest.json` report `reuseIdentical`. The first read on a
matching new frame records `reusedImageSequence` in `events.jsonl` and
`visionMs=0`. See `answer.reusedTokens` for the actual language prefix.
This option never reuses a previous answer or bypasses a capture barrier.
The full native image must match even inside a decorative motion region.
Proof always gets a new image key, a fresh encode and zero reused tokens.

## Pointer detail

Add `--pointer-detail` to both check and execution. The default is off.
The check and manifest report `pointerDetail`. This option grants no input.
For CLICK, RIGHT and MODCLICK, Qwen4 first locates the target on the full
frame. A second cold question (`refine`) uses the same target and a
640×360 native crop centered on that estimate. The crop shifts inward at
screen edges and shrinks on smaller displays. The worker scales it to its
configured vision size. Only the remapped result goes through the existing
scope and fresh dispatch checks. An invalid answer discards the proposal.

For DRAG, locate both endpoints on the same full frame before refining each
in its own crop. Grid addresses already resolve to native centers.

With or without refinement, an authorized drag adds two baseline reads
on the pinned decision image and two inspections on the first eligible
post-receipt image. Qwen4 compares the source and destination against
the two baseline descriptions, then sees both observations alongside
the fresh full screen. The model judges the effect. A receipt alone
cannot establish a successful transfer. A foreground or display change
clears the pending comparison. Stopping before the next turn can leave
the drag unverified.
Use the full screen to check the source as well.

On the next eligible frame after a completed pointer gesture, `inspect` asks Qwen4
about the visible effect near the dispatched point. The full-screen read
is separate. The decision sees both observations and judges progress.
No region is carried into a different foreground epoch or display geometry.
A decision limit, cancellation or termination can leave the effect unobserved.
Keep enough budget for the following turn and independent full-screen proof.

Trace fields include `turn.coarse`, final `turn.point`, `turn.inspects`
(the earlier proposal ID), and each detail branch's `region` (native
top-left Min inclusive, Max exclusive) and `regionSha256` (bottom-up BGRX).
View changes invalidate image reuse. Inspect the additional per-stage
time and token counts before choosing a deadline.

## Explicit input authorization

The episode follows the visible primary screen across applications. No
process list is required. A foreground transition revokes the old proposal,
including on A → B → A. Qwen4 sees the new screen and decides again with
the same guide, delivered input history and remaining budgets. Each input
is still bound to the foreground observed for that decision.

Old documents containing `scope.foregrounds` fail strict decoding. Review
the screen-wide scope and remove that field before using them. New display geometry does not interrupt observation.
Explicit rectangles still refer to physical pixels within the current frame.

Without `--enable-input` an omitted scope is read-only and needs no input
origin. **With `--enable-input`, omitting scope enables all existing direct
keyboard and pointer operations across the visible desktop.** Use this only
when that scope matches the authorized task. A mistaken model action can
affect any foreground window. The guide describes intent and cannot enforce
a forbidden region, key or text value. An explicit scope narrows access,
including during recovery. An empty scope grants nothing.
For an explicit scope, list each allowed input in `operations`.
A pointer grant requires exactly one of `region` and
`"fullScreen": true`. A keyboard grant requires `keyboard`. Keyboard-only
episodes omit pointer bounds. An isolated test panel could use this mixed
scope in place of the read-only scope.

```json
{
  "operations": ["CLICK", "RIGHT", "MODCLICK", "MOVE", "DRAG", "PRESS", "CHORD", "HOLD", "TEXT"],
  "region": {"left": 740, "top": 512, "right": 1820, "bottom": 928},
  "modifiedClicks": [
    {"button": "LEFT", "keys": ["Key_LeftShift"]},
    {"button": "RIGHT", "keys": ["Key_LeftControl", "Key_LeftShift"]}
  ],
  "keyboard": {
    "keys": ["Key_7", "Key_9", "Key_Backspace"],
    "chords": [["Key_LeftShift", "Key_A"]],
    "holds": [{"keys": ["Key_W"], "maxMs": 800}],
    "maxTextChars": 16
  }
}
```

Qwen4 chooses one complete command per decision. The following commands
are independent examples for that scope.

| Model reply | Authorized effect |
| --- | --- |
| `CLICK Start` or `RIGHT Start` | Locate a target and click it within the pointer grant |
| `MOVE blank margin` | Move the pointer without pressing a button |
| `DRAG blue tile \| empty slot` | Locate both endpoints and drag once with the left button |
| `MODCLICK LEFT Key_LeftShift blue item` | Locate the item and hold the named key through one left click |
| `MODCLICK RIGHT Key_LeftControl+Key_LeftShift blue item` | Hold both keys in order through one right click, then release them in reverse |
| `PRESS Key_Backspace` | Tap one named key for 60 ms |
| `CHORD Key_LeftShift Key_A` | Press the exact ordered combination for 60 ms, release in reverse |
| `HOLD 500 Key_W` | Hold the specified keys for the requested integer milliseconds |
| `TEXT "Hello 世界"` | Type one JSON-quoted string as Unicode |
| `WAIT`, `DONE`, `HANDOFF` | Take a new observation, request fresh proof, or stop |

- Qwen4 sees repeated target and nearby click counts when the latest input
  matches an earlier delivery in the same foreground epoch. Repetition alone
  does not establish whether the task progressed.
- In an explicit scope grant each input operation separately. A single key grants no chords or holds.
  Use exact [Windows key names](../../docs/design/windows-action-runtime.md#direct-keyboard-operations).
  A chord contains 2–8 distinct virtual keys. A hold contains 1–8 and has
  its own `maxMs` from 1 to 30000. Order matters. To allow
  `HOLD 800 Key_LeftShift Key_W`, add
  `{"keys":["Key_LeftShift","Key_W"],"maxMs":800}` to `holds`.
  The model cannot hold a key across decisions. The host owns release.
- `MOVE target` requires its own grant in an explicit scope. It costs one
  input. Windows reports the cursor position and released buttons through
  `setcursorpos`. Only the next image shows whether a tooltip cleared.
  No automatic pointer movement follows a drag.
- `DRAG source | destination` uses two independently recognizable descriptions.
  An explicit scope must grant `DRAG` and cover both points. One 275 ms gesture
  consumes one action. The receipt checks the released buttons and final cursor
  position. Verify the actual drop on a new frame.
- In an explicit scope `MODCLICK` requires a pointer region or authorized full screen and its
  own `modifiedClicks` list. Each entry grants exactly one button and one
  ordered list of 1–8 distinct physical modifiers. Use `LEFT` or `RIGHT`
  and the left or right Control, Shift, Alt or Win keys. Join multiple
  names with `+` in the model reply. Only the target description goes to
  the locator. Neither `CLICK` plus `PRESS` nor a keyboard chord grants
  this operation. A modifier click alone needs no `keyboard` grant and
  permits no standalone keys or ordinary clicks.
- One episode can allow several combinations. The list defines which
  combinations are legal. `limits.actions` counts inputs across all
  operations. Each complete modified click uses one action, including
  key and button release. The pointer bounds apply to each target.
- Resolve any local bindings once in the Harness before writing the
  guide. Put the same final `Key_*` names in the guide and grant.
  Qwen4 selects a literal combination. Windows sends those exact keys.
  Keep mapping instructions and logical aliases out of the episode.
  [Panel cases](testdata/keyboard/modified-clicks.json) assume a standard layout.
- Physical keys follow the PC's layout and remapping. `TEXT` requests
  Unicode injection directly. A game using raw keyboard input may ignore
  it. The Harness never substitutes physical keys for text or vice versa.
  Authorize text only when the intended field and focus can be verified.
  Set `maxTextChars` to 1–256 Unicode scalars. Control characters and
  line separators are rejected. A truncated reply is never dispatched.
  Each stage starts with a 256-token output limit. Use short strings.
- `limits` is optional. Omit `actions`, `decisions` or `seconds` for no
  corresponding episode quota. Explicit zero actions means read-only.
  A deadline includes model startup and proof. Without a deadline or decision
  quota the episode may run until stopped, including on repeated bad replies.
  Evidence accepts `maxAgeMs` of 1–5000 ms and uses 5000 when omitted.
  The legacy `repeat` field is ignored. A new model decision may repeat an
  input. A parsed decision counts even if vetoed. A failed read does not.
  The final decision may send input but cannot establish success by itself.
- Both pointer and keyboard operations use one fresh pre-dispatch frame.
  Direct inputs use the foreground identity and need no Rule catalog.
  A held mouse button blocks that proposal and returns control to the model.
  Screen, tile and target changes are diagnostic. A moving target can cause
  a misclick within the same foreground. Qwen4 checks the next observation.
  Explicit bounds exclude right and bottom edges. `motionRegion` affects only
  diagnostics. Never enter credentials or secrets.
  Keyboard input has no target pixel check. The foreground binding cannot
  guarantee focus within the application. A 60 ms click uses
  `windows/direct-pointer-input` after a cursor and released-button check.
  A [modified click](../../docs/design/windows-action-runtime.md#modified-clicks)
  is one action with one invocation and receipt. It requires ordered scan
  code evidence, released keys and an observed button and cursor state.
  Keyboard operations skip localization and the cursor check. They use
  `windows/direct-key-input` with `windows-key-action-v1`. Only a validated
  `COMPLETED` receipt ends the flight. Any ambiguity stops the episode
  without repeating the request. A receipt is never evidence of progress.
- To stop, create `STOP` in the output directory or interrupt the process.
  For a running invocation the adapter requests a stop and checks for a
  terminal state. Cancellation cannot undo delivered input. A key release
  error or missing terminal status requires investigation. Keep the private trace and
  resolve any uncertain outcome by fresh read-only observation.

## Read the result

`manifest.json` identifies the configuration, model and guide digest.
`events.jsonl` records bindings, frame references, model answers, guards,
invocation snapshots and receipts. `pixels/` holds lossless, unmarked PNGs
keyed by the native BGRX digest. A `TEXT` decision and its receipts record
the character count. The guide, model readings and images can still expose
typed content. Keep all artifacts private.
`proof.png` is a separate fresh observation
taken after `DONE`. The verification prompt contains only the visible
condition with the new image, without previous decisions or cached image
state. Both reads use the same model and can share a visual mistake.
A NO or UNKNOWN returns feedback to Qwen4 on the same stream if another
decision is available. The latest proof replaces `proof.png`. Each attempt
is recorded in the journal.

The terminal JSON line summarizes `assessment.json`. Require a zero exit
status and `accepted=true`. A `proof_contradicted` or `proof_unknown` result, a handoff,
a budget stop, or a failed cleanup cannot pass. The Harness does not release
the PC recording itself. Cross-turn key holds are unavailable.

### Token budget observations

The result line and `assessment.json` report `tokenBudget` totals and
`tokenBudgetByStage` for read, decide, locate, refine and inspect. Independent
proof has its own budget recorded in `verification.prompt` outside these totals.
Each stage starts at 256 output tokens per episode. On truncation, discard the
answer and reobserve. The next request for that stage gets 2048 tokens, then
4056 after another truncation. The limit stays raised through success and
foreground changes. Other errors do not increase it.
`increases` counts upward steps, `expandedRequests` counts requests above 256,
and `truncatedAtCap` counts truncations at 4056. Each `turn` in `events.jsonl` records `data.turn.tokenBudgets`
with stage, base, requested limit, next limit, truncation flag, elapsed time
and generated tokens when reported. Older assessments without these fields
have unknown counts.

```sh
jq '{tokenBudget,tokenBudgetByStage}' "$OUT/assessment.json"
jq -c 'select(.event=="turn") | .data.turn | .id as $id | .tokenBudgets[]? | select(.truncated) | {id:$id,stage,limit,elapsedMs}' "$OUT/events.jsonl"
```

## Offline still-pair regression

With the private worker configuration above, set `QWEN4_STILL_DIR` to a
private folder containing two distinct opaque 2560×1440 PNG or JPEG
files named `first` and `second` and a `task.json` with just `goal`,
`guide` and `condition`. Choose an independently visible condition true
in both pictures. The fixture replaces the first still during inference,
requires one decision on the first and independent proof on the second,
and provides only a loopback catalog. No Windows host is involved.

```sh
QWEN4_NATIVE_ACCEPTANCE=1 go test -count=1 -run '^TestNativeReadOnlyStillPair$' ./internal/evidencehttp
```

On 2027-01-01 the same two archived game HUD captures and short read-only
guide exhausted one decision with one discard on the old loop at
`0111fad4`. The revised loop reached `DONE` and independent `YES` in
four runs with zero inputs.
An earlier, longer reading prompt hit the output limit and was excluded
from both sides of the comparison. These repeats exercise a single pair.
They do not measure click accuracy or live gameplay success.

## Signed-in Windows acceptance

On 2026-12-31 the M2 Ultra Harness used the UD-IQ4_XS profile with MTP4
and a 960×544 visual input. A temporary `wgc-evidence-video-v1` recorder in
Windows session 1 delivered 2560×1440 HDR observations over reverse mutual
TLS at a requested 15 fps. The recording and event tap each ran at 1 Hz.
The foreground was an isolated PowerShell WinForms panel, unmatched by a
Rule and pinned by PID and path. The installed WindowsAgent supplied
`windows/direct-pointer-input` with `windows-pointer-action-v1`.

| Trial | Model decisions | Fresh verdict | Accepted | Total with startup |
| --- | --- | --- | --- | --- |
| Read-only, require blue START | DONE | YES | Yes | 7.48 s |
| Read-only, require green PASS | DONE | NO | No | 7.49 s |
| Interactive, require green PASS, initial submission order | CLICK, RIGHT, DONE | YES | Yes | 11.53 s |
| Read blue START twice, exact reuse enabled | WAIT, DONE | YES | Yes | 7.49 s |
| Interactive, require green PASS, current submission order | CLICK, RIGHT, DONE | YES | Yes | 10.61 s |

In the first interactive trial the selected frames were 5, 48 and 87. Both
`sendinput-pointer` invocations completed, each with a separate cursor
preflight and a post-receipt barrier. The form recorded exactly Left,
Right and green PASS. Frame 116 was independently encoded and read with
zero reused tokens. The feed delivered 97 observations without a gap.
Closing the episode released the reader. No installed runtime or Rule
was replaced. This is a panel test, with no claim about game task success.

In the repeated-read trial the model read frame 6, chose `WAIT`, then read frame
43 with the same native digest. That second reading took 139 ms with
528 reused tokens. Proof on frame 52 used zero. The feed delivered 41
observations with no gaps or input. A second launch failed the test
fixture's window-title check before model startup. Another setup attempt
before the final interactive trial stopped at the same check. Neither
issued input. Both are excluded from the table.

The last run [submitted the current request before encoding](../../runtimes/qwen4-vision/README.md#submitting-the-current-frame).
It used the same guide, region and two-action budget with exact reuse off.
The fixture reported its own window as foreground on every sampled tick.
Frames 6, 49 and 80 produced the two operations and `DONE`. Both receipts
matched the form's events. Frame 99 yielded `YES` with no prefix reuse.
The feed delivered 80 frames without a gap. The language log recorded no
model release. Each live timing is one observation. Use the matched
offline trials to compare scheduling.

A fully static panel also exposed a limitation. Capture gaps caused the
recorder to advance the foreground epoch even when the next observed
process and pixels matched. Two decision attempts were discarded before
input. The successful panel included a small animated indicator outside
the input region to keep the compositor updating. No capture, binding or
drift checks were disabled. A static desktop can still exhaust its budget.

### Keyboard and mixed input

On 2026-12-31 the [keyboard fixture](testdata/keyboard/README.md) ran in
one PowerShell WinForms process in signed-in Windows session 1. Each
episode had its own fixed guide, PID and path binding, input grants,
private journal and recording. The installed `windows/direct-key-input`
adapter reported `windows-key-action-v1` with `sendinput-scancode` for
physical keys and `sendinput-unicode` for text. The test used a temporary
`wgc-evidence-video-v1` recorder, 2560×1440 HDR, reverse mutual TLS,
15 fps pull demand, 1 fps recording and 1 Hz event sync.

The M2 Ultra ran Qwen4 35B A3B UD-IQ4_XS, MLX 0.33.0 Metal BF16 vision,
Strata 0.1.89 Metal FP16 with MTP4 and two-layer prefill groups.
Image size was 960×544 with 510 visual tokens. Exact image reuse was off.
These are single trials. Elapsed time includes worker startup.

| Case | Observed input or lifecycle | Fresh proof | Episode time |
| --- | --- | --- | --- |
| Mixed editor | Left click, 9, Backspace, 9, 7 | YES at frame 222 | 18.80 s |
| Chord | Shift down, A down, A up, Shift up | YES at frame 73 | 9.04 s |
| Timed hold | W down for 801 ms on an 800 ms request | YES at frame 77 | 8.93 s |
| Unicode | Four characters, next reading `Hi世界` | YES at frame 62 | 7.65 s |
| Cancellation | Shift+W requested for 12000 ms, W up at 942 ms, then Shift up | Halted as requested | 6.07 s |
| Read-only release check | No input, model read `RELEASED` | YES at frame 34 | 5.68 s |

In the mixed case Qwen4 opened START and read 0. The fixture received
the physical 9 and deliberately displayed 6. On frame 111 the model read
6 and chose Backspace. It then read 0, 9 and 97, choosing 9, 7 and
`DONE`. The Harness supplied no correction. Each keyboard proposal
used only read and decide. The click also used a 209 ms location branch.

The suite recorded nine distinct input submissions and eight completed
receipts. The ninth received `STOP` during the hold. Windows reported
`CANCELLING` then `CANCELLED` for that invocation. The episode ended with
`REALTIME_UNCERTAIN_INPUT`, zero successful receipts and no replay.
The window recorded both key-up events in reverse order and no keys
left down. A separate read-only episode checked the visible result.

All five proofs used zero reused tokens. The six feeds delivered 394
observations with zero gaps. Every reader detached and the temporary
recorders reported zero remaining live demand. This verifies the fixture
and delivery path. A game can handle physical keys or Unicode differently.

### Modified clicks

On 2026-12-31 Qwen4 ran three [isolated panel cases](testdata/keyboard/README.md#test-a-modified-click)
through the installed `windows/direct-pointer-input` adapter
(`windows-pointer-action-v1`) in signed-in session 1. Each episode bound
the specific PowerShell process and its unmatched Rule state. The Harness
resolved the desktop's bindings when preparing the private guides. The
model's key names, grants and `sendinput-scancode` receipts matched exactly.
The panel independently recorded the following effects.

| Modifiers at mouse down and up | Button | Send to receipt | Qwen4 fresh proof |
| --- | --- | --- | --- |
| Shift | Left | 473 ms | YES at frame 224 |
| Control | Left | 455 ms | YES at frame 290 |
| Control and Shift | Right | 462 ms | YES at frame 323 |

Each case had one read-only cursor check, one `modified-click` invocation
using `sendinput-pointer` and one successful receipt. The model read
`READY`, located the target, read `PASSED` after delivery and chose `DONE`.
All three proofs used zero reused tokens. The panel recorded button up
before key up, reverse key release and no remaining held keys. The three
15 fps Evidence pull sessions recorded zero gaps and detached cleanly.
The second recorder completed before a temporary-file cleanup error.
The test owner verified cleanup and ran the third case on a fresh panel.

Times above span `input.sending` to `receipt`, including transport and
polling. Each is a single observation. The three full episodes took
37.10, 38.26 and 36.88 seconds including worker startup and independent
proof. Strata logged model release and reload during these runs. These
timings do not establish unloaded M2 Ultra throughput.

## Model-selected native views

Before committing to an operation Qwen4 can reply
`ZOOM 100,200 450,600 read the small caption`. Both corners are inclusive
and normalized to 0–999 on the full display. The worker crops native pixels
before resizing. The final decision sees the full image and quoted local
evidence from that same pin. This also works on observation-only turns.
One request per turn, no input or extra decision slot. Each crop has its
own zoom timing, rectangle and digest. Invalid requests discard the turn.

Separate up to eight views with semicolons in one request, for example
`ZOOM 0,0 300,400 read left label; 700,0 999,400 read right label`.
All regions are validated first. A revoked pin or failed branch prevents
a decision from partial results. The decision sees each numbered answer.

### Regular grids

Qwen4 may instead ask `GRID 0,0 959,959 12x12 read the color or empty`.
The dimensions are rows × columns, up to 144 cells, at least one native
pixel per axis per cell. The session partitions the selected rectangle
without gaps. Identical shapes and SHA-256 pixel digests share a reading
only within this request. The journal maps each cell to its inference
branch. Distinct tiles require separate model calls and can be expensive.

Qwen4 receives row-major labels and can use `CELL 1,2` as a target
in that decision, including both ends of a drag. Rows start at 1 at the
top, columns at 1 on the left. Cell centers bypass free-form localization
and refinement. Both native points still require the usual input grants.
No cell address survives as an executable reference on another turn.

### Guide progress

`NEXT current stage | cumulative completed work` records Qwen4's own
summary (120 and 400 Unicode characters respectively). It consumes a
decision, sends no input and requests a new observation. The latest note
replaces the previous one and survives history trimming and foreground
changes within the episode. It is visible to the decision stage and in
the private assessment. It never changes the fixed guide, selects an
operation, carries a pending target across windows or satisfies proof.

## Fixed board observations

An optional `task.board` describes a regular native grid for a specific
display layout. Supply `width`, `height`, a half-open pixel `region` with
left/top/right/bottom, `rows`, `columns` and a single-cell `question`.
The region must divide evenly. A model request for BOARD or GRID uses
this geometry without estimating it again. A display mismatch rejects
the request. Input grants remain separate.

Set `center` to the side length of a discriminative central square only
when that area determines the class. Omit to hash the entire cell.
Every frame hashes every current tile. Matching signatures can reuse
classification within the frame and from the last completed board in
this foreground epoch. Each cell records its signature, original
sequence and branch index. Never use a center that omits meaningful marks.

Declare `labels` as distinct uppercase ASCII letters and explain each in
the single-cell question. Include a separate class for protected objects.
A board episode starts a 96×96 MLX vision worker with the same weights,
sharing the existing serialized Strata language worker. The manifest
records its identity. Each unseen tile gets six output tokens and must
return exactly one declared class. An unclear or malformed result never
enters the cache. No alternate model or full-screen classification retry.

A completed scan records `turn.board` with the current Evidence frame,
top-to-bottom rows of class letters and class counts. The decision sees
this matrix and its label legend. Partial scans cannot produce a board.

For an exact arrangement add `layout` inside `task.board`. Set `empty`
to the one empty class, `movable` to the movable letters, and `goal` to
an array of target row strings. Other classes must stay in place.
On BOARD, the model gets the board crop and matching groups of misplaced
sources and currently empty destinations. Only Qwen4 selects a pair.
A different inventory, moved protected class, unlisted pair or premature
DONE cannot authorize a transfer. Use a DRAG-only scope for transfers
when no other inputs are intended. A blocked permutation without a free
matching destination requires another strategy.
