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
4096 bytes, the proof condition up to 4096 bytes and the file up to 64 KiB.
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

## Explicit input authorization

The first foreground is required at start. Append another object for each
authorized executable transition. Each entry can pin `pid`, `path` and a
matched Rule `generation`. First observation fixes all three, including
unmatched Rule status. The Harness checks the live installation and refreshes
the applicable catalog at a transition. An observed A → B → A invalidates
A's old proposal even with identical pixels. The original task and remaining
budgets stay in force. Unlisted foregrounds, process replacement and display
changes terminate the episode.

Use `--enable-input` on both commands only for an authorized interactive
task. Its document must have a positive `actions` budget, one or both of
`CLICK` and `RIGHT` in `operations`, and exactly one of `region` and
`"fullScreen": true`. For example, an isolated test panel could have this
scope in place of the read-only scope.

```json
{
  "foregrounds": [{"executable": "Test.exe", "pid": 91}],
  "operations": ["CLICK", "RIGHT"],
  "region": {"left": 740, "top": 512, "right": 1820, "bottom": 928}
}
```

- Bounds include the left and top edges and exclude right and bottom.
  Every permitted surface shares the same scope. Only use `fullScreen`
  with explicit whole-screen authority. An optional `motionRegion` must be
  disjoint from the input rectangle and irrelevant in every application.
  It can exempt small changes confined to that area. It never crops the
  model input or exempts whole-scene and target-local checks.
- Set 1–40 decision attempts, 0–20 actions, a positive `repeat` limit for
  consecutive nearby clicks of the same type, 1–900 seconds and 1–5000 ms
  for the guard age. The clock includes model startup and proof. Leave a
  decision after the final possible input. Two disallowed proposals stop
  the loop. The Harness cannot substitute a point or a button.
- The adapter checks the Rule, cursor and released buttons, requests a
  fresh guard, then checks newer pixels before sending the literal click.
  A 60 ms click uses `windows/direct-pointer-input`. Only a validated
  `COMPLETED` receipt ends the flight. Any ambiguity stops the episode
  without repeating the request. A receipt is never evidence of progress.
- To stop, create `STOP` in the output directory or interrupt the process.
  Cancellation cannot undo delivered input. Keep the private trace and
  resolve any uncertain outcome by fresh read-only observation.

## Read the result

`manifest.json` identifies the configuration, model and guide digest.
`events.jsonl` records bindings, frame references, model answers, guards,
invocation snapshots and receipts. `pixels/` holds lossless, unmarked PNGs
keyed by the native BGRX digest. `proof.png` is a separate fresh observation
taken after `DONE`. The verification prompt contains only the visible
condition with the new image, without previous decisions or cached image
state. Both reads use the same model and can share a visual mistake.

The terminal JSON line summarizes `assessment.json`. Require a zero exit
status and `accepted=true`. A `NO` or `UNKNOWN` after `model_done`, a handoff,
a budget stop, or a failed cleanup cannot pass. The Harness does not release
the PC recording itself. No keyboard or drag operations are available.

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
| Interactive, require green PASS | CLICK, RIGHT, DONE | YES | Yes | 11.53 s |

In the interactive trial the selected frames were 5, 48 and 87. Both
`sendinput-pointer` invocations completed, each with a separate cursor
preflight and a post-receipt barrier. The form recorded exactly Left,
Right and green PASS. Frame 116 was independently encoded and read with
zero reused tokens. The feed delivered 97 observations without a gap.
Closing the episode released the reader. No installed runtime or Rule
was replaced. This is a panel test, with no claim about game task success.

A fully static panel also exposed a limitation. Capture gaps caused the
recorder to advance the foreground epoch even when the next observed
process and pixels matched. Two decision attempts were discarded before
input. The successful panel included a small animated indicator outside
the input region to keep the compositor updating. No capture, binding or
drift checks were disabled. A static desktop can still exhaust its budget.
