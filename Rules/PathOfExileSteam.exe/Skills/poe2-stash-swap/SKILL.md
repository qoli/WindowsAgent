---
name: poe2-stash-swap
description: Predict and execute same-tab personal stash moves, swaps, cycles or clearing a rectangle in PoE2 using a saved NORMAL or QUAD page and one verified stream.
---

# Rearrange a personal stash page

Read the matching character's [decisions](../poe2-items/references/decisions.md).
Plan offline with [the planner](scripts/stash_plan.py) through the
[Python 3.10+ launcher](../../Tools/README.md#rearrange-one-personal-stash-tab).
Use JSON on stdin, stdout for results and stderr for errors. Keep all files
private outside the checkout. Only an explicit move or rearrangement request
allows input. Advice and a plan alone authorize no PC operations.

## Plan offline

Run `harness.sh stash-swap plan`. Supply `snapshot` as the decoded personal
stash.json, a [snapshot status](../poe2-snapshot/SKILL.md) object with a
complete page, or the full result from [items REVIEW](../poe2-items/SKILL.md#item-calls).
Supply the pinned one-based `tabIndex`. Do not use a profile pointer, partial
page, guild tab or count of occupied cells as a list of items.

Supply either `moves` or `clear`. All positions are one-based top-left cells,
x is the column and y is the row. Use the exact copied item name. For example

```sh
jq '{snapshot:.,tabIndex:2,moves:["重革腰帶@7,1 to 1,9"]}' review.json |
  Rules/PathOfExileSteam.exe/Tools/harness.sh stash-swap plan
```

Each string names an original source and its final destination. Multiple
strings can form chains or cycles. A target anchored at a stationary item
proposes an exchange with that item. Check both items are in scope before
applying. No unrelated item can move. To clear the right half of a normal
page, use `"clear":{"x":7,"y":1,"width":6,"height":12}`. This moves only
items touching the rectangle and keeps everything in this tab. A
`SWAP_CAPACITY` error gives the occupied cells inside the rectangle,
available free cells outside it and the minimum cell shortfall. Free cells
alone do not guarantee a rectangle of the right shape.

Inspect the changes, temporary steps, before and after grids and planId.
O is occupied and E is empty. An UNCHANGED result needs no input. Stop if
there is no safe vacant rectangle, a conflict, or the search or 20-step
stream budget is exhausted. A partial plan cannot run. Every move goes
to a completely free rectangle. A pair swap ordinarily takes three moves
through a same-page vacancy. Never split or merge stacks. Identical copies
cannot be distinguished by the visible fingerprint alone.

## Apply once

Follow [live checks](../../AGENTS.md#live-operations). Confirm the intended
unfiltered personal page, pinned tabs, Traditional Chinese keyboard UI,
clear hand, exclusive controls and clipboard, and a fresh matched capture
at 2560×1440. Respect the approved scope, including both sides of swaps.
A request to rearrange the page covers checks, pointer moves and copies.
For missing or invalidated evidence, use a fresh items REVIEW and replan.

Run `harness.sh stash-swap apply` with the original plan request plus the
reviewed `planId`, fresh `capture`, configured `modifier` (CTRL or WIN_AS_CTRL)
and `confirmation` set to MOVE_WITHIN_STASH. Do not submit raw user-authored
steps. The [Action](../../Actions/stash-swap/TASK.md) rechecks identity and
occupancy during one stream. Require its COMPLETED state, VERIFIED result
and matching final grid. Review affected positions, page and cursor
independently. Run `harness.sh stash-swap verify` offline with the original
plan request, planId and a new, full items REVIEW report in `review`.
For live acceptance also pass the completed apply or recover report as
`execution`. Expect `verifiedInvocationId` to identify that stream. Without
this field, MATCHED only compares the two layouts and proves no execution.
Verify every origin, size and fingerprint. Log the evidence and invalidate
older positions. This workflow grants no sales, backpack or trade operations.

## Interruption

Keep the original request, planId and private progress journal under
`windowsagent/poe2/stash-swaps` in the Harness state root. Preserve invocation
identity, initial and last sequence numbers, verified steps and pending effect.
After restoring the connection to the Windows Agent, run
`harness.sh stash-swap recover` with the original plan request and planId.
This read-only online query checks the accepted stream's terminal history.
It sends no game input. A failed or lost response can follow a successful
click. Never replay. Resolve terminal state
and hand before another operation. Reconcile remaining work against a new
complete page, including temporary positions. A timeout with
`dispatched=false` only rules out the named click. Earlier steps and a
held item still need verification. If a click or the cursor is
uncertain, stop and report it. Never guess where to drop an item.
