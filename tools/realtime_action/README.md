# Realtime Action

**Local Qwen4 Streaming is the default.** Use the
[Go episode runner](../../cmd/realtime-action/README.md) on the Harness.
It supports [native workers](../../cmd/qwen4-runtime/README.md) and
[explicit API profiles](../../cmd/realtime-action/README.md#inference-profiles),
reads Evidence pull v1 and dispatches authorized input via WindowsAgent.
The [independent Arc bridge](arc_bridge/README.md) supplies frames and
literal pointer input to that same Go binary over a local Unix socket.
The [Python CLI](streaming/README.md) is a separate experiment.

## Running an episode

1. Use the [guide authoring skill](../../.agents/skills/realtime-action-guide-authoring/SKILL.md).
   Astra writes a goal, a guide, a visible completion condition and
   [per-stage prompts](../../cmd/realtime-action/README.md#per-stage-task-prompts).
   Inspect the unmarked full frame at the same size the model receives.
2. Go provides tools, streaming and the [inference loop](../../docs/design/realtime-action.md#required-loop-and-acceptance).
   For authorized interaction use `--enable-input` and supply only the task
   by default. Use explicit grants or limits only when the user requires them.
3. After Stability returns READY, the default staged mode runs Observe and
   Decide on the fourth frame. [Direct mode](../../cmd/realtime-action/README.md#direct-mode)
   uses a single ACT request to read that frame and return one JSON action.
   ACT may supply a normalized `point` directly. For other pointer endpoints the model supplies all arguments for an enabled
   [locator](../../cmd/realtime-action/README.md#pointer-targets) on the same frame.
   Text and object localization are enabled by default. VLM localization requires opt-in. The model checks the effect
   on a new frame after the receipt. The Go runner accepts `CLICK`, `RIGHT`, `MOVE`, `DRAG`,
   `PRESS`, `CHORD`, `HOLD`, `TEXT`, `WAIT`, `DONE` and `HANDOFF`.
   For a modified click the model names the physical modifiers. One invocation holds them through a left or right click.
4. Check `assessment.json` for the exit reason and assess the goal after exit. An input receipt or a
   `DONE` claim alone cannot establish success. See the
   [design and evidence requirements](../../docs/design/realtime-action.md).

## Scope

The [offline experiments](experiments/README.md) evaluate recorded frames
without dispatching input. Their optimizations are separate from live execution.

The original `python -m tools.realtime_action` GPT-Realtime prototype is
**retired**. Its [historical notes](RETIRED.md) preserve the exploration.
If a task needs an unsupported operation, report the gap and hand off.
Do not fall back to the prototype.
