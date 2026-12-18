# Return one identified uncut gem

Use only for an explicitly approved return from the exact one-based keyboard
inventory cell. Same requirements as withdraw-gems, including a safe town or
hideout, Traditional Chinese Steam at 2560×1440, empty cursor, no other input,
pinned visible personal gem tab sorted by level at the top, one visible row
per group, no filters, and exclusive use of the shared clipboard. Confirm
the intended tab receives gems. Leave the cursor on the stash footer.

Pass expectedProcessId, tabIndex, expectedCount from the current footer
(1–83), inventoryRow, inventoryColumn, kind, level, mode and explicit CTRL
or WIN_AS_CTRL. Both modes move and overwrite the clipboard. PREVIEW checks
the occupied source and a complete header scan of the selected gem tab.
Require an identical uncut gem in a visible group with room, a stable bag
and selected tab, and a matching fresh inventory header. It never clicks.
APPLY repeats the checks and Ctrl-clicks exactly once. Require only that
cell to become empty and the new complete tab scan to contain exactly one
additional copy of the expected header. Group reordering is allowed.

Resident WGC and fresh copied headers are mandatory. Stop on ambiguous or
stale evidence, count, tab or foreground change, input failure, cancellation
or a 120 second deadline. The host releases injected controls. Only a
pre-click hover may be parked on failure. No retries, compensating clicks,
manual placement, currency, cutting, tab changes or raw clipboard output.
Inspect both panels and the cursor after interruption before doing more.

## Backpack evidence

The matching stash count alone cannot exclude a second backpack change.
Verify that only the requested inventory source disappears.
With the cursor stationary, poe2/settled-backpack can recheck transient
UNKNOWN cells twice at 120 ms intervals. All known cells must stay fixed.
Require all 60 cells resolved in one sweep before using the result.
No item input is repeated.
