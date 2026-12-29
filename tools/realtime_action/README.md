# Realtime Action

**Qwen4 Streaming is the only active execution path.** The
[native inference runtime](../../runtimes/qwen4-vision/README.md) runs on
the Harness and reads Evidence pull v1. It has no action dispatcher.
For an experimental episode, start with the
[Windows CLI and setup instructions](streaming/README.md). From a trusted
Harness at the repository root, inspect the available options with

```sh
python -m tools.realtime_action.streaming --help
```

## Running an episode

1. Use the [guide authoring skill](../../.agents/skills/realtime-action-guide-authoring/SKILL.md).
   Astra writes one fixed guide and a separate visible completion condition.
   If planning depends on the initial screen, use a read-only Qwen4 report.
2. The Harness binds the starting foreground and any authorized transitions.
   The CLI defaults to zero input. An authorized interactive run requires
   `--apply`, allowed operations, a pixel region or full-screen scope, and
   an action budget.
3. Qwen4 reads the latest frame, chooses one operation and locates its own
   click target. It checks the effect on a new frame after the receipt.
   Available outputs are `CLICK`, `RIGHT`, `WAIT`, `DONE` and `HANDOFF`.
4. Check `assessment.json` for `accepted=true`. A click receipt or a
   `DONE` claim alone cannot establish success. See the
   [design and evidence requirements](../../docs/design/realtime-action.md).

## Scope

The [offline experiments](experiments/README.md) evaluate recorded frames
without dispatching input. Their optimizations are separate from live execution.

The original `python -m tools.realtime_action` GPT-Realtime prototype is
**retired**. Its [historical notes](RETIRED.md) preserve the exploration.
If a task needs an unsupported operation, report the gap and hand off.
Do not fall back to the prototype.
