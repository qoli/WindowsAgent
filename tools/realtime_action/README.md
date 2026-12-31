# Realtime Action

**Qwen4 Streaming is the only active execution path.** Use the
[Go episode runner](../../cmd/realtime-action/README.md) on the Harness.
It owns the [native workers](../../runtimes/qwen4-vision/README.md),
reads Evidence pull v1 and dispatches authorized input via WindowsAgent.
The [Python CLI](streaming/README.md) is a separate experiment.

## Running an episode

1. Use the [guide authoring skill](../../.agents/skills/realtime-action-guide-authoring/SKILL.md).
   Astra writes one fixed guide and a separate visible completion condition.
   If planning depends on the initial screen, use a read-only Qwen4 report.
2. The episode follows the visible primary screen across processes.
   The CLI defaults to zero input. An authorized interactive run requires
   `--enable-input`, allowed operations, an action budget and the applicable
   [pointer region or keyboard grants](../../cmd/realtime-action/README.md#explicit-input-authorization).
3. Qwen4 reads the latest frame, chooses one operation and locates its own
   click target. Keyboard commands skip localization. It checks the effect
   on a new frame after the receipt. The Go runner accepts `CLICK`, `RIGHT`, `MODCLICK`,
   `PRESS`, `CHORD`, `HOLD`, `TEXT`, `WAIT`, `PIVOT`, `DONE` and `HANDOFF`.
   Qwen4 can choose `PIVOT` to reconsider its approach on a fresh frame within the same guide.
   For a modified click the guide and grant name the exact physical
   modifiers. One invocation holds them through a left or right click.
4. Check `assessment.json` for `accepted=true`. An input receipt or a
   `DONE` claim alone cannot establish success. See the
   [design and evidence requirements](../../docs/design/realtime-action.md).

## Scope

The [offline experiments](experiments/README.md) evaluate recorded frames
without dispatching input. Their optimizations are separate from live execution.

The original `python -m tools.realtime_action` GPT-Realtime prototype is
**retired**. Its [historical notes](RETIRED.md) preserve the exploration.
If a task needs an unsupported operation, report the gap and hand off.
Do not fall back to the prototype.
