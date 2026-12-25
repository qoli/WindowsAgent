# Local streaming execution

Use this opt-in Python API from a trusted Harness. The supervising model
writes one guide. The local vision model receives the current full screen,
reads it, chooses one operation and, when needed, locates its own target.
The capture producer runs throughout inference. There is no per-step
instruction channel, scripted navigator, lookup table of targets or model
fallback. The other [Realtime Action entry point](../README.md) is unchanged.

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

## One episode

Use Python 3.11 or newer and Pillow. Keep the session path, credentials,
surface adapter, model configuration and captures in the private Harness
environment. The following integration example assumes a bound surface,
a loaded vision model and an independent postcondition checker. In the
Astra and Qwen4 workflow, the existing checker must obtain a fresh read
from Qwen4 after the episode, without feeding it the previous verdict.
The library does not supply that checker. `assess` records the supplied
evidence and match decision.

```python
from tools.realtime_action.streaming import Limits, assess, ms, run

guide = """Read the calculator display. Return digits only.
Use the on-screen digit buttons to enter 64. A lone zero means empty.
Read the entire display after every input. DONE only when it shows 64.
Enter one missing digit at a time. Remove errors with Backspace.
If the calculator is missing or the result is unclear, HANDOFF."""

with surface as active:
    end = run(private_path, active, vision, guide, Limits(actions=5, decisions=14))

# Inspect this in the supervising Harness. Infrastructure errors are terminal.
if end["end"] == "model_done":
    observed_at = ms()
    matched, evidence = verifier.fresh_check()
    result = assess(private_path, observed_at=observed_at, matched=matched, evidence=evidence)
    if result["accepted"]:
        print("Verified")
```

The example shows the interface. Supply an actual item, procedure, scope
and visible stopping condition in the guide. Its first line is the fixed
question for a history-free read of the screen. The remaining text is the
fixed guide for operation selection. Both are recorded before capture starts.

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

Harness developers implement [Surface](feed.py) for the authorized scope.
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
   silently resend an input. Keep task-specific rules with the adapter or
   owning Rule. On Windows, use the maintained capture helper and the
   foreground-pinned pointer client.
5. The final decision slot cannot send input. Limits bound attempts and
   elapsed time. Create `STOP` inside the private run directory to cancel.
   Cancellation is cooperative at loop boundaries. A running inference or
   external call must return before the next check. No partial run resumes
   automatically.

## Reading the evidence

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
python3 -m unittest tools.realtime_action.test_streaming
```

These tests use a fake surface and vision provider. Live acceptance
requires the real model, signed-in target and independently checked result.
