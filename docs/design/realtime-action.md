# Realtime Action

## Status

**Partially landed.** [Qwen4 Streaming](../../tools/realtime_action/streaming/README.md)
is the only active Realtime Action path. The experimental Python CLI runs
on the Harness with a local MLX vision model and an existing WindowsAgent
installation. The production consumer is planned in Go.
The [original GPT-Realtime design](realtime-action-retired.md) is retired.
Its ordered plans, Decisions calls, OCR resolver and campaign map tool are
historical experiments. They are neither dependencies nor fallback options.

## Responsibilities

- **Astra** preserves the user's goal and scope, chooses a strategy and
  writes one fixed guide plus an independently understandable visible
  completion condition. Follow the [authoring contract](../../.agents/skills/realtime-action-guide-authoring/SKILL.md).
  Guide authoring grants no permission to operate a live surface.
- **Qwen4** reads the latest unmarked screen using the guide's first line.
  It uses the remaining instructions, its reading and limited retry history
  to choose one operation. For a click it locates the target from its own
  description and the same image. It checks effects and decides when to stop.
- **The Harness** captures frames, checks authorization and freshness,
  enforces budgets, dispatches foreground-bound input through WindowsAgent
  and records evidence. It can reject a proposal but cannot replace the
  target or decide that a visual goal has been met.

## Windows capture boundary

The [Evidence Recorder](evidence-recorder-runtime.md) owns persistent WGC
sampling. [Evidence pull v1](evidence-pull-transport.md) provides a native
frame on demand over loopback or optional mutual TLS. A reader can request
a post-receipt clock barrier in the same round trip. The planned Go Harness
must preserve the run ID, foreground epoch and Windows clock checks through
dispatch and independent verification. Consumer integration remains open.
The Python experiment still uses its capture helper. Reaction continues to
use the separate 1 Hz tap.

## Execution and foreground changes

The producer continues capturing during inference. Before dispatch the
Harness checks a newer capture for identity, geometry, scene and target
changes. A disjoint decorative motion region can be declared only when
irrelevant in every authorized program. Pixel checks detect stale proposals.
They cannot establish semantic progress.

Bind each authorized executable to its process, path and Rule state,
including generation when matched. An observed transition starts a new
foreground epoch. Discard outstanding proposals and screen-specific retry
history even on a return to identical pixels. Keep the guide, goal and
remaining budgets. An unauthorized foreground or a changed binding for
a previously seen executable stops the episode.

After a receipt, the next observation must start after that receipt.
Waiting requires a new capture. An uncertain dispatch stops execution
without replay. A handoff ends the episode. Resolve uncertain effects
through read-only observation before planning a new episode.

## Acceptance and limits

After `DONE`, stop the producer and capture fresh evidence in the same
foreground epoch. The same local Qwen4 model makes a separate judgment
using the visible condition. Only a `YES` verdict after model completion
can produce `accepted=true` in `assessment.json`. Keep execution traces,
receipts and proof outside the checkout.

The Windows CLI supports left and right clicks, waiting, completion and
handoff. It lacks keyboard input, dragging and persistent task memory.
Retry counts depend on consecutive identical readings. Pixel bounds cannot
guarantee object protection or a once-only semantic operation. Report any
required capability gap before issuing an interactive guide.

[Streaming tests](../../tools/realtime_action/test_streaming.py) and
[Windows adapter tests](../../tools/realtime_action/test_windows_streaming.py)
exercise the loop, transitions and verification with synthetic evidence.
Live acceptance requires a signed-in target, the actual model and a verified
postcondition. [Offline replay](../../tools/realtime_action/experiments/README.md)
measures inference behavior separately.
