# Return one backpack item to one pinned personal stash rectangle

This is a linear, interruptible stream. It never opens the stash, changes
tabs, uses affinities, merges stacks, swaps items, lists goods or clicks a
merchant. No NPC decision is required. Use the matched PathOfExileSteam.exe
Rule generation and PID in a safe hideout or town, default keyboard UI
at 2560×1440, with an unfiltered NORMAL or QUAD personal page selected,
pinned list visible, empty cursor, released controls and no overlays.
Require exclusive input and clipboard overwrite permission. Stop on any
interference. The classifier and centre alignment require live acceptance
before unattended use.

## Contract

Use the exact visible-content SHA-256 from gear-copy and one-based upper
left cells in both grids. Supply the full reviewed width (1–2) and height
(1–4). Confirm a single non-stacking item. The digest cannot distinguish
two physically different copies with identical visible fields. Never use
a name as a digest. Respect the configured Ctrl binding.

Example PREVIEW inputs with a synthetic digest follow.

```json
{
  "mode":"PREVIEW", "expectedProcessId":7, "modifier":"WIN_AS_CTRL",
  "inventoryRow":1, "inventoryColumn":1, "width":2, "height":2,
  "tabIndex":2, "tabCount":5, "layout":"QUAD", "row":12, "column":4,
  "fingerprint":"0000000000000000000000000000000000000000000000000000000000000001"
}
```

PREVIEW moves and copies but never clicks. Require PLANNED. The trusted
caller must bind its completed invocation, generation, identity, both
rectangles and modifier to explicit approval. Reject expired or superseded
plans. For APPLY keep those fields, change mode, set reviewedAt to the
preview verifiedAt and confirmation to RETURN_ONE_TO_STASH. The Action
requires newer frames and checks everything again. It does not authenticate
a caller's approval or provide a persistent replay ledger.

1. Require matching foreground, keyboard stash, layout, index and tab count.
   Compare two complete board sweeps. Every source cell must be OCCUPIED
   and every target cell EMPTY. Unrelated UNKNOWN cells must remain unchanged.
   Check the exact backpack hover footprint, boundary and fresh fingerprint.
2. Issue one pickup, park and require exactly the source rectangle emptied
   with unchanged stash. Aim at the projected rectangle centre. Require two
   matching green placement footprints separated by a fresh page check.
3. Issue one placement. Require precisely that rectangle newly occupied
   and the backpack still cleared. Independently verify destination origin,
   dimensions, fresh digest and a final unchanged board. Require COMPLETED
   and VERIFIED. Keep the invocation ID and events.

## Interruption

PICK_PENDING and PLACE_PENDING precede injection and record uncertainty.
HELD records a matching preview after a verified pickup delta. On any
failure, cancellation, missing terminal or 60-second budget exhaustion stop.
An item may still be held or already placed. Never replay the request or
click, attempt a compensating drop, or assume a failed transfer left the
source intact. Only a pre-pick hover may park on failure. Inspect the cursor
first. With a clear cursor and authorization, use check-item independently
on each side. Resolve any conflict before considering a new operation.

## Registration

Register poe2/return-item as public windows-streaming-action-v1 with stream
completion, linear lifecycle and interruptible true. Register the following
as internal with return completion. All four use empty registrableAs and
their corresponding Actions/<name> paths. No sequence changes.

- poe2/return-item-aim and poe2/return-item-click use windows-pointer-action-v1.
- poe2/return-item-highlight uses windows-observation-v1.
