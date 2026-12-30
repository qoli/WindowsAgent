# Realtime Action with local Qwen4 Streaming

Run `python -m tools.realtime_action.streaming` from a trusted Harness. The
supervising model writes one guide. The local vision model receives the full screen,
reads it, chooses one operation and, when needed, locates its own target.
The capture producer runs throughout inference. There is no per-step
instruction channel, scripted navigator, lookup table of targets or model
fallback. This page documents the experimental Python CLI. Use the
[Go episode runner](../../../cmd/realtime-action/README.md) for continuous
Evidence pull v1 and [native inference](../../../runtimes/qwen4-vision/README.md).
The [original GPT-Realtime prototype](../RETIRED.md) is retired.

## Before starting an episode

Use the [guide authoring skill](../../../.agents/skills/realtime-action-guide-authoring/SKILL.md)
to decide the strategy, define visible progress and try a no-effect case.
In the Astra and Qwen4 workflow, Astra only authors the guide. When planning
depends on the initial screen, use Qwen4's read-only report. Qwen4 reads
the stream, selects each operation, checks its effects on a fresh frame
and confirms the final result. Keep the review record on the supervising
side. Send only the fixed short guide to `run`. The first line must stand
alone as a screen-reading question.
Check that the selected surface can actually enforce any required input
limits. The model's instructions alone cannot guarantee those limits.
If a capability is missing, report the gap. Astra cannot build or change
a controller, surface adapter or verifier to complete an episode.

## Windows CLI

The [Windows surface](windows.py) and [independent verifier](episode.py)
run on the Harness. An existing WindowsAgent installation suffices.
No OpenAI credentials or external inference service are required. Use a
signed-in WindowsAgent PC and an Apple silicon Harness with Metal.
From the repository root, use a Python 3.12
environment with the [tested MLX dependencies](requirements.txt). The generic
streaming library still only needs Python 3.11+ and Pillow.

Choose a trusted local Qwen4 MLX vision checkpoint. The [loader](local.py)
uses `mlx_vlm.utils.load_model` with strict weights and no checkpoint Python
code. It expects a Qwen4Exp-compatible `qwen4_moe` or `qwen4_exp` model,
local safetensors, `config.json`, `generation_config.json`, a
`Qwen4Tokenizer` configuration in `tokenizer_config.json` and its
`tiktoken.model`. Visual token IDs and EOS must agree. There is no model
download, precision switch, experimental prefill mode or provider fallback.
`--size WIDTH HEIGHT` sets the model input size, default 960 × 544, both
positive multiples of 32. All Windows coordinates remain native.

Follow [PC setup](../../../.agents/skills/use-windows-pc/SKILL.md). Read the
configured PC spec and establish the authorized foreground with the
maintained helper. Supply its path as `CAPTURE_HELPER` and the checkpoint
directory as `QWEN4_MODEL`. Keep guides, captures and private configuration
outside the checkout. For a **read-only** check on an authorized calculator
test window, put the following text in the UTF-8 file named by `GUIDE_FILE`.

```text
Read the calculator display. Return the digits only or UNKNOWN.
If the entire display reads exactly 64, DONE. Otherwise HANDOFF. Never click.
```

```bash
source .agents/skills/use-windows-pc/scripts/resolve-pc.sh
cat "$(dirname "$windows_agent_pc_env")/pc-spec.md"
python -m tools.realtime_action.streaming \
  --model "$QWEN4_MODEL" --capture-helper "$CAPTURE_HELPER" \
  --exe "$FOREGROUND_EXE" --pid "$FOREGROUND_PID" \
  --guide "$GUIDE_FILE" \
  --completion-check 'The entire calculator display reads exactly 64.'
```

### Foreground transitions

Use the executable name and PID from fresh evidence. `--exe` is the required
starting executable. `--pid` and `--generation` can further constrain it.
By default only that foreground is authorized. For a task that also needs
other programs, name each one before starting the episode. For example,
an authorized desktop task that opens Windows Settings and returns to the
desktop can use these foreground options with the command above.

```text
--exe explorer.exe --allow-foreground ApplicationFrameHost.exe --allow-foreground SystemSettings.exe
```

Use only the programs in scope for the target machine. All authorized
programs share the same fixed guide, input region, permitted operations,
time and action budgets. The first encounter pins the PID, executable
path and Rule status/version separately for each name. Another instance
of a pinned executable, an unlisted program, a Rule change or a different
monitor or geometry stops execution. Each matched binding, including a
return to a previous program, checks the installation and live catalog.

Every observed switch starts a new foreground epoch. Proposals, points
and screen-specific retry memory do not carry across epochs, even on a
quick A → B → A round trip. The complete dispatch history remains in the
audit trail. The direct pointer request pins the exact foreground. Rule
generation is rechecked in the Harness before dispatch. After `DONE`,
both the producer's last binding and the separate proof must agree with
the decision's foreground epoch, even if another program is authorized.

### Input and limits

By default the action budget is zero and no pointer request is sent, even
if Qwen4 proposes a click. For an authorized interactive task, replace
the read-only guide with its reviewed guide, supply its own completion
condition, and add **all** of the following options, for example

```text
--apply --allow CLICK RIGHT --region 100 120 900 640 --actions 2
```

- List only permitted operations. `CLICK` means left click and `RIGHT`
  means right click. Both use a 60 ms hold. The rectangle is left/top
  inclusive and right/bottom exclusive in native primary-monitor pixels.
  Use `--full-screen` only with explicit whole-screen scope. No clipping,
  substitute targets, keystrokes or drags are available.
- If a small animation has no bearing on the task in **every** authorized
  program, optionally specify its bounds with `--motion-region LEFT TOP RIGHT BOTTOM`.
  For example, `--motion-region 0 0 300 60` can cover a decorative clock
  above the input rectangle in the example. It requires `--region` and
  the rectangles must be disjoint and on screen. The exception applies
  to pointer proposals only, when **all** changed pixels lie inside the
  declared rectangle and it is clear of the pointer's local check.
  Foreground, geometry, whole-scene and local checks still apply. The model,
  verifier and saved evidence always receive the full unaltered image.
  Leave this option unset when the area could contain task information.
- An executable pin does not establish ownership of every visible pixel.
  The model sees the entire scene even with a small input rectangle. Do not
  use this entry point if the task requires application-specific guards
  beyond these checks. A prompt cannot enforce a protected object or
  guarantee a once-only semantic action across different locations.
- The CLI allows 1–20 actions in apply mode. Defaults are 18 decisions,
  2 consecutive nearby attempts of the same kind, 100 seconds including
  verification after model loading, and a 1700 ms frame age limit.
  Configure with `--decisions`, `--repeat`, `--seconds` and `--max-age-ms`.
  The last decision slot cannot send input.
- The maintained `capture_go_agent.py` helper requests a fresh cursor-free
  `native-png` and checks health without restarting the Agent. The surface
  checks capture identity, time, integrity, geometry and foreground. It
  serializes capture and dispatch. Before sending it captures again, checks
  for drift, revalidates the installation and samples cursor and buttons.
  If a newer frame invalidates a click before submission, discard it and
  take a new decision. This consumes a decision, but no action or repeat
  allowance. Continuous movement can still prevent safe clicks. A timeout,
  failed input or uncertain send is terminal.
- Each input is submitted at most once. The adapter checks the terminal
  invocation identity, runtime, operation, backend, button, hold, display,
  point and available readback. A missing or conflicting reply stops the
  episode. Never infer no effect from a failed receipt.

## Completion and evidence

`--completion-check` supplies a separate visible condition. Only after a
`model_done` and a joined capture thread does the surface start a new
capture with the same binding. When only pixels change during `DONE`,
the trace flags `changed_before_verification` if the drift check triggers.
The new independent read decides acceptance. A new Qwen4 adapter shares
the weights and tokenizer and starts with an empty cache. Its single
read sees only the screenshot and the condition, with no guide, prior
answer, action history or input
channel. This is an independent read by the same model, so both reads can
make the same visual mistake.

- Only an exact `YES` and valid fresh evidence can yield `accepted=true`.
  `NO` and `UNKNOWN` both fail acceptance and remain distinguishable.
  Empty, truncated, malformed or frame-mismatched generations are errors.
  Verification never retries, sends input or reopens the episode.
- The CLI prints the session path on stderr and a terminal JSON summary
  on stdout. Exit 0 means accepted, 2 means unaccepted or invalid CLI
  arguments, 3 means a halt or technical failure. Check the recorded end
  and reason. A technical failure can leave no assessment.
- `--output` must be new and outside the checkout. The default is a unique
  directory under `~/.local/state/windowsagent/realtime/`. Create `STOP`
  there to cancel cooperatively. Keep all evidence private.
  `windows.jsonl` records bindings, preflight, invocation IDs and cursors.
  `preflight-*.png` records dispatch checks. `proof.png` and `proof.json`
  describe the final read. `foreground_epoch` links samples and final proof.
  `inputs` counts dispatch attempts including failures, excluding proposals
  explicitly discarded before sending. `completed_inputs` counts validated
  click receipts. Neither counter proves a visual effect.

## Python API

```python
from tools.realtime_action.streaming import WindowsScope, load_qwen4, run_windows

vision, metadata = load_qwen4(model_dir, (960, 544))
result = run_windows(
    private_path, helper_path, WindowsScope(exe, pid=pid), vision,
    guide, "The entire calculator display reads exactly 64.",
    provenance=metadata,
)
```

For multiple programs use `WindowsScope(exe, pid=pid, additional_foregrounds=("Panel.exe",))`.
The example is read-only. To allow input set `WindowsScope.operations` to
a tuple of authorized operations, `region` to the allowed rectangle
(`None` permits the full screen), and pass `limits=Limits(actions=...)`.
The optional `WindowsScope.motion_region` takes one disjoint pixel rectangle.
Use the same reviewed guide and condition for one episode. The lower-level
`run` and `assess` APIs remain available for other Harness surfaces.
`run` alone stops at the model claim. `assess` records a supplied judgment.
Use `verify_after_done=True` only when the caller enforces an independent
fresh check after the feed stops. By default, scene drift also invalidates
the generic loop's completion claim.

- `Vision.ask(image, prompt, maxout)` returns raw text, generated token count
  and the SHA-256 of the exact full RGB input bytes. A frame mismatch,
  empty generation, token limit or invalid action format stops the run.
- The policy can issue `CLICK description`, `RIGHT description`, `WAIT`,
  `DONE` or `HANDOFF`. The policy prompt includes counts of previous attempts
  and waits while its own reading repeats. It receives no DOM, hit boxes,
  verifier results, capture metadata or forced next step.
- The separate grounding prompt on pointer turns sees only the same pixels
  and the model's chosen description. The Harness maps a single 0–999 pair
  to full-frame coordinates. Only the unmodified proposed point can be sent.
- For Qwen4, use `Qwen4MLX` in [qwen4.py](qwen4.py) with an already loaded
  Qwen4Exp-compatible MLX model, matching tokenizer, EOS IDs, vision end
  token and a size divisible by 32. The tokenizer must support
  `encode(text, parse_special=True)` and `decode(ids)`. The provider needs
  MLX, NumPy, the matching vision embeddings, positional and cache APIs.
  The Harness selects the exact weights, routing and precision. The adapter
  reuses a visual prefix only for identical RGB bytes, dimensions and prefix
  tokens. New pixels trigger full image encoding. This is a latest-frame
  control loop, with no reuse of vision tokens across changed frames.
  The separate [offline replay experiment](../experiments/README.md)
  measures approximate reuse on recordings without sending input.

## Surface contract

Other Harness adapters must implement [Surface](feed.py) for their authorized scope.
Keep its binding, approval and postcondition rules separate from the actor.
No Windows runtime installation or API changes are needed by this library.

1. `receive(seq, stop)` runs in a producer thread. Return the actual capture
   start on the `ms()` clock, an immutable RGB image, a nonempty binding
   tuple and JSON metadata. An idle interval may return `None`. Raise on
   errors. Bound external I/O and respect the stop signal. Save lossless
   images via `retain`. Protect shared transports against concurrent calls.
2. Consume only the latest published frame. After a receipt, require the
   next capture to have **started** after the receipt. After a wait, require
   a new capture. A later image with the same pixels is valid evidence.
3. Compare a newer frame against the proposal. Check binding, geometry,
   global scene change, the proposed region and overlapping tiles for small
   high-contrast changes. Drop superseded proposals without adding them to
   request history. These comparisons are heuristics. They do not prove a
   semantic postcondition.
4. `permit(frame, operation, point)` can only return a boolean. Recheck at
   dispatch, including foreground identity, applicable Rule and generation
   on Windows. The adapter owns validation of the operation, point, binding,
   terminal status and receipt. Raise on failure or uncertainty. Never
   silently resend an input. Return `Superseded` only for confirmed drift
   before any input was submitted. Keep task-specific rules with the adapter or
   owning Rule. On Windows, use the maintained capture helper and the
   foreground-pinned pointer client.
5. The final decision slot cannot send input. Limits bound attempts and
   elapsed time. Create `STOP` inside the private run directory to cancel.
   Cancellation is cooperative at loop boundaries. A running inference or
   external call must return before the next check. No partial run resumes
   automatically.

## Shared evidence format

The root directory must be new and outside the checkout. `manifest.json`
binds the guide, source, limits, input size, source digests and optional
Harness provenance. `stream.jsonl` records every published sample, backed by
content-addressed PNGs. `trace.json` contains prompts, raw outputs, frame
references, dispatch and receipt timing. `end.json` records the terminal
reason and counters. The `inputs` count is dispatch attempts, including a
failed dispatch whose external effect may be unknown.

Only `assessment.json` with `accepted=true` records a verified success.
The Harness supplies an independent observation captured after the loop
stops. A visible match with an incomplete execution, and a model claim
without a matching observation, both fail acceptance. A new episode is
required to continue after handoff. Inspect `handoff.json` and the trace
to distinguish a model-requested handoff from a veto, stale stream,
exhausted budget, invalid output, infrastructure failure or failed check.

Run the synthetic controller tests from the checkout root.

```sh
python3 -m unittest tools.realtime_action.test_streaming tools.realtime_action.test_windows_streaming
```

The Windows tests use synthetic helper and HTTP responses, including failure
cases. Set `QWEN4_TEST_MODEL` to a local checkpoint for the optional real
MLX positive and negative image checks. No test command above contacts a
PC. Live acceptance requires the real model, signed-in target and
independently checked result.
