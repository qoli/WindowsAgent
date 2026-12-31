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
  "scope": {
    "foregrounds": [{"executable": "Test.exe"}]
  },
  "limits": {
    "decisions": 6, "actions": 0, "repeat": 1, "seconds": 60, "maxAgeMs": 1700
  }
}
```

The guide's first line is the reading question. The remaining lines are
fixed decision instructions. The goal and guide together may use up to
8192 bytes, the proof condition up to 7936 bytes and the file up to 64 KiB.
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

## Explicit input authorization

List authorized executables in any order. A transition revokes the previous
proposal, including on A → B → A. An unlisted foreground pauses publication
until an authorized foreground returns or the deadline expires. No input
can target the skipped foreground. The guide and budgets survive the pause.
Only explicit `pid`, `path` and Rule `generation` pins constrain a rebind.
A restart therefore works without a PID pin. A display change can rebind
full-screen and keyboard tasks. Fixed pixel regions still require the same
display geometry. The adapter checks live Rule state before inputs and
refreshes the catalog on the first input of a matched foreground epoch.

Use `--enable-input` on both commands only for an authorized interactive
task. Set a positive `actions` budget and list each allowed input in
`operations`. A pointer grant requires exactly one of `region` and
`"fullScreen": true`. A keyboard grant requires `keyboard`. Keyboard-only
episodes omit pointer bounds. An isolated test panel could use this mixed
scope in place of the read-only scope.

```json
{
  "foregrounds": [{"executable": "Test.exe", "pid": 91}],
  "operations": ["CLICK", "RIGHT", "MODCLICK", "PRESS", "CHORD", "HOLD", "TEXT"],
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
| `MODCLICK LEFT Key_LeftShift blue item` | Locate the item and hold the named key through one left click |
| `MODCLICK RIGHT Key_LeftControl+Key_LeftShift blue item` | Hold both keys in order through one right click, then release them in reverse |
| `PRESS Key_Backspace` | Tap one named key for 60 ms |
| `CHORD Key_LeftShift Key_A` | Press the exact ordered combination for 60 ms, release in reverse |
| `HOLD 500 Key_W` | Hold the specified keys for the requested integer milliseconds |
| `TEXT "Hello 世界"` | Type one JSON-quoted string as Unicode |
| `WAIT`, `DONE`, `HANDOFF` | Take a new observation, request fresh proof, or stop |

- Grant each operation separately. A single key grants no chords or holds.
  Use exact [Windows key names](../../docs/design/windows-action-runtime.md#direct-keyboard-operations).
  A chord contains 2–8 distinct virtual keys. A hold contains 1–8 and has
  its own `maxMs` from 1 to 30000. Order matters. To allow
  `HOLD 800 Key_LeftShift Key_W`, add
  `{"keys":["Key_LeftShift","Key_W"],"maxMs":800}` to `holds`.
  The model cannot hold a key across decisions. The host owns release.
- `MODCLICK` requires a pointer region or authorized full screen and its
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
  The decision token limit is at most 256. Use short strings.
- Each assembled prompt must fit 8192 bytes, including the command menu,
  reading and context. Leave room for actual answers.
  Use `--check` to validate the complete scope. Every listed foreground
  shares the same grants. A rectangle cannot restrict the keyboard focus
  within a process. Never enter credentials or other secrets.
- Bounds include the left and top edges and exclude right and bottom.
  Only use `fullScreen`
  with explicit whole-screen authority. An optional `motionRegion` must be
  disjoint from the input rectangle and irrelevant in every application.
  It suppresses the tile diagnostic for changes confined to that area.
  It never crops the model input or changes dispatch eligibility.
- Set a positive decision budget, a nonnegative input budget, a positive `repeat` limit for
  consecutive nearby clicks of the same type (including the button and
  ordered modifier list) or identical keyboard
  commands, a positive duration in seconds and 1–5000 ms
  for the guard age. The clock includes model startup and proof. Leave a
  decision after the final possible input. Scope and repeat vetoes reject only
  that proposal and require a fresh observation before replanning.
  The Harness cannot substitute an operation or its arguments.
  The decision prompt lists only granted operations. For read-only tasks,
  after the final input and on the final decision, it offers only WAIT,
  HANDOFF and DONE. Dispatch still enforces the configured limits.
  An interrupted read costs time only. Malformed or truncated model
  replies spend one decision and trigger a new observation. A truncated
  branch can double its output limit up to 256 tokens. A busy Rule vetoes
  the proposed input. An expired guard discards the unsent proposal.
  Nearby clicks with different descriptions and different coordinates
  count separately. Descriptions cannot establish object identity. A parsed decision counts even if
  its target later moves or the action is vetoed.
- The adapter checks the Rule, requests a fresh guard and checks the
  latest binding and age before sending. A digest change in `guard` and
  the global and tile flags in `input.prepared.sceneDrift` are diagnostic.
  [Local drift](../../docs/design/realtime-action.md#execution-and-foreground-changes)
  at the proposed point causes `target.changed` and an unsent discard.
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

The terminal JSON line summarizes `assessment.json`. Require a zero exit
status and `accepted=true`. A `proof_contradicted` or `proof_unknown` result, a handoff,
a budget stop, or a failed cleanup cannot pass. The Harness does not release
the PC recording itself. Dragging and cross-turn key holds are unavailable.

### Token budget observations

The result line and `assessment.json` report `tokenBudget` totals and
`tokenBudgetByStage` for read, decide and locate. Independent proof is excluded.
Count `increases` for actual limit changes and `expandedRequests` for later
requests issued above their base limit. The latter can be zero if a stage
never runs again. `truncations` includes `truncatedAtCap`, which cannot raise
the limit further. Each `turn` in `events.jsonl` records `data.turn.tokenBudgets`
with stage, base, requested limit, next limit, truncation flag, elapsed time
and generated tokens when reported. Older assessments without these fields
have unknown counts.

```sh
jq '{tokenBudget,tokenBudgetByStage}' "$OUT/assessment.json"
jq -c 'select(.event=="turn") | .data.turn | .id as $id | .tokenBudgets[]? | select(.nextLimit > .limit) | {id:$id,stage,limit,nextLimit}' "$OUT/events.jsonl"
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
