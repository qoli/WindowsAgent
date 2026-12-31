# Quote a backpack item or sell an approved selection for gold

Require exclusive control, empty cursor, keyboard Doryani stock page from
vendor-trade OPEN, no overlay, default Traditional Chinese 2560×1440, a
fresh backpack-audit entry for each target and clipboard permission.
Use the measured backpack origin, dimensions and full fingerprint.

DIRECT accepts one item with SELL_ONE_FOR_GOLD. DIRECT_BATCH accepts
1–12 items in order, SELL_SELECTED_FOR_GOLD, and reviewedAt from the
verified audit. Both accept the offered price and omit amount OCR.
The Harness checks both invocation IDs, process, generation, order,
freshness and every audit match. Reject overlaps and out-of-bounds
selections before moving. Only a linked round may supply an internal
baseline or audited coverage for unchanged uncertain cells.

For direct sales, pin each audited or delivered rectangle to its top-left
cell centre for both fresh gear-copy and mapped Ctrl-click. Check bounds,
non-overlap, consistent dimensions per fingerprint and observed cursor.
Reject any EMPTY target cell. A fully OCCUPIED rectangle needs no second
highlight measurement. If any selected cell is UNKNOWN, require a fresh
guarded origin and matching dimensions for that item before copying.
Match all full fingerprints and any linked names before the first sale.
A changed last item blocks the whole selection. Confirm the stock page.
Emit durable SALE_PENDING before each mapped Ctrl-click. Between shortcuts
only move to the next centre, allow 50 ms to land and record intent.
Foreground, expected PID and exact cursor guards remain in force.
Cancellation or input failure ends the burst.

Park once at the end. Wait 750 ms for multiple items or 180 ms for one
then compare exactly one fresh native
KEYBOARD_FRAME with the baseline minus the union of the selected cells.
Require all 60 cells to match, including exact EMPTY on every target.
VENDOR_BAG_DELTA lists one-based locations and expected and observed
E/O/U states, frame time and elapsed milliseconds from the last click
return through the check. For direct sales also report the final rectangle,
releaseToReadMs up to the single frame request and readMs for that call
and comparison. These are host durations, not estimates of frame age.
The multi-item delay runs once after parking to allow transient feedback
near the last clicked cell to clear. Stop with pending intents on any difference.
No second read, stock recheck, gold, OCR, closing or compensating click.
Only inspect buyback on a separate player request. Emit SOLD only after
the full comparison passes. All direct receipts share a verification
time. DIRECT_BATCH events include one-based selectionIndex. The output
lists item and name pairs in input order. Linked events carry the
existing batch identity and actual backpack position.

## Price-dependent single-item path

PREVIEW parks, reads the backpack, balance, fresh hover copy and gold
offer. No clicks. APPLY requires authorization covering the quoted
item and amount. Repeat all checks including the starting balance. Read
PP-OCRv6 DirectML gold only in the footer and the expected tooltip band.
Accept ASCII and fullwidth digits and commas in any combination. Map
only ０–９ and ， to their ASCII equivalents before checking thousands
groups. Never infer missing digits or convert letters. Other decimal
scripts fail with VENDOR_NUMBER_UNCERTAIN even alongside a valid amount.
Two numeric boxes remain ambiguous even if they normalize to the same value. Reject ambiguous or missing
numbers, unknown cells or changed evidence.
In PREVIEW and APPLY reject a projected balance above 999999999 before
quoting or clicking. The nine-digit reader could not verify that sale.
Use a single guarded mapped Ctrl-click on the verified backpack centre.
This is the immediate sale boundary. No retry, alternate gesture, buyback
or rollback. SALE_PENDING is intent only. On interruption preserve
the pending intent and stop. SOLD requires exact footprint removal, unchanged remaining
occupancy, stock page and balance increase equal to the quoted price.

The final vendor backpack comparison alone requests same-frame diagnostics.
VENDOR_BAG_DELTA retains its full diff and existing timing. An optional
samples suffix describes up to four mismatches as
RrCc@centreX,stripTopY:branch:dark/mid/lit/colour from inventory-grid.
This cannot change the result, authorize a retry or add a frame.
