# Compact supported single-slot icons to the right

One interruptible linear invocation owns planning, input and all checks.
Use an open 2560×1440 Steam inventory, empty cursor, no modifiers, no
competing input, overlays or other panels. Only the bottom row is in scope.
Require at most three icons, one each of GEM, SHARD and SCROLL. These are
visual categories, not exact identities. Unknown or repeated icons block
the entire operation. Never infer that an unseen row is empty.

PREVIEW is read-only. APPLY requires explicit authorization. Without
anchors all supported icons are selected. Optional anchors are a single
batch of native {item,x,y} image predictions, e.g. from the Dexter locator.
Each must fall within the interior of a distinct matching source on the
fresh frame. Never use predicted pixels as click coordinates. Reject stale
or invalid anchors without broadening the selection. Preserve the order of
selected items, filling available slots right to left around unselected ones.

1. Observe and preflight the complete plan. Return it immediately for PREVIEW.
2. For APPLY hover the first empty destination and confirm the unchanged row without a carried icon. Require
   the same PID, increasing UTC capture times and unchanged unselected cells.
3. Click an occupied source once. Move over the empty destination without
   pressing. Require the source empty and the green icon over the intended
   destination. A missed pick cannot authorize a placement click.
4. Click there once. Park on the footer and require the complete expected
   row without highlight. Repeat for at most three moves. Confirm the final
   row again on a separate frame, including when already compact.
5. Emit phase, command, elapsed time, observation and decision evidence.
   The gate allows up to three fresh samples while an input settles.
   Stop on contradictory evidence, infrastructure failure, deadline,
   foreground change or cancellation. Never retry input or blindly roll
   back. The pointer driver releases its button. An interrupted transaction
   may leave a game item attached to the cursor and needs inspection.

Only a verified APPLY proves the observed arrangement. Independent inspection
is still required for the user's full goal. No stash or off-grid click.

## Caller examples

Use the live matched catalog and POST to `/v1/actions/invoke`. This request
performs one inspection and returns a plan through the watch stream.

```json
{"actionId":"poe2/compact-bottom-row","inputs":{"mode":"PREVIEW"}}
```

For a subset, obtain anchors on the model host. This example assumes a
cursor-free native frame and an open, unobscured default inventory.

```python
from tools.dexter.locator import locate_many

result = locate_many(
    image, roi=(1664, 752, 2560, 1256), cursor=(1890, 1098),
    targets={"SHARD": "Click the blue crystal", "GEM": "Click the round stone"},
)
request = {"actionId": "poe2/compact-bottom-row",
           "inputs": {"mode": "PREVIEW", "anchors": result["anchors"]}}
```

The caller chooses PREVIEW or APPLY. Each invocation starts with a new
inspection. A prior preview is never required for APPLY. Missing anchors
explicitly select the full supported row. Empty arrays are invalid.
