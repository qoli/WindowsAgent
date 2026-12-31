# Sell successive backpack loads to Doryani

One interruptible invocation executes 1–8 rounds of 1–12 explicitly
authorized whole objects. Start at the Traditional Chinese keyboard HUD
in a safe hideout near the personal stash and Doryani, with pinned list,
empty pointer, released controls, default bindings, 2560×1440, exclusive
input and permission to overwrite the clipboard. Require the Steam PID,
CTRL or WIN_AS_CTRL and SELL_SELECTED_FOR_GOLD. Never run for advice.

Each items array element is a backpack load. Each entry requires tabIndex,
exact itemName, quantity 1, fingerprint and origin (one-based row, column,
width, height). Use only personal NORMAL or QUAD pages. Before any child
call, reject overlapping cells on a tab across all rounds, invalid names
and origins outside the largest supported grid. Predict first-fit capacity
on a fresh 12×5 grid for every round in first-seen tab order, preserving
order within a tab. This conservative estimate can reject some packings.
The real page size, available backpack cells, fingerprints and dimensions
are verified again during each round. No assumed destination is sold.

Use the shared stash-sale stages to open the stash, preflight all pages
of this round, withdraw, close, open the shop, audit, sell by DIRECT
without price or balance OCR, then close and verify HUD. Require a newer
stash observation than the preceding verified HUD before withdrawing again.
Never proceed on stale evidence, failed verification, cancellation or error.

action.poe2.stash-sale emits stage, roundIndex and completed within that
round. QUICK_CLICK, ITEM_VERIFIED, SALE_PENDING and SOLD carry one-based
batch.roundIndex, saleIndex in execution order, itemIndex within the input
round, unitIndex 1 and source coordinates. Delivery adds backpack coordinates.
SOLD means the exact removal was verified in the shop. VERIFIED ends one
round at HUD. Successful rounds are returned in order as rounds with each
round's sold receipts and the final verifiedAt on the outer result.

Failure may leave transferred or sold items. Retain durable pending and SOLD
events even if closing fails. Reconcile the current state independently.
Never replay a click, round or invocation. No automated rollback.
Regenerate from Tools/stash_sale/build.py, workflow.star and multisale.star.

Use the shared stash-withdraw baseline checks for existing backpack
items. BAG_FOOTPRINT records a guarded hover and fresh copy, never a
transfer. Keep UNKNOWN unavailable and require exact raw grid stability.
Across tabs in one round carry the preceding 60 cells and verified
deliveries. Revalidate any obscured delivery against its exact footprint
and fingerprint before the next page. No evidence carries into another
round. Only the new vendor audit and per-item checks authorize sales.

## Continuous withdrawal

Preflight every page and the complete selection before dispatch. Recheck
sources together on a revisited page. Check a single target immediately before dispatch. Recheck any
guarded neighbour used during name search. Journal
QUICK_CLICK for each shortcut. Between shortcuts move to the next native
centre and use the pinned mapped Ctrl-click. No grid reads or parking.

After a multi-item burst, park once and wait 450 ms before the page
check. Both terminal grids must postdate that check. After the last
shortcut on a page compare one full stash sweep and one
backpack frame with the original boards. Require exactly the selected
source cells removed, previous backpack contents unchanged and matching
total area gained. In the final reconciliation pass use each first
unclaimed new cell in row-major order as a candidate origin. Match a fresh
copy to a remaining fingerprint and its source dimensions. Check uncertain
rectangles with an origin-guarded footprint. Identical copies with the same
dimensions are interchangeable. Reject holes and overlaps. Use measured
locations regardless of placement order. Require the same page still open.
Emit ITEM_VERIFIED in source order only after all matches. Each tab is
a separate boundary because changing tabs hides the source evidence.
On mismatch keep all unmatched intents pending. Never infer completion,
click again or sell based on partial delivery.

## Continuous direct sale

Use one parked shop arrival frame for explicit origins with known cells
on the standard route. Require all 60 cells to match the withdrawal result.
For requireFullBag, name lookup or uncertain cells perform a backpack audit.
Only the current round owns this baseline. Check all target names, sizes
and digests before the first sale. Emit one SELL stage per round. Journal
every SALE_PENDING and issue one mapped shortcut per target in order.
For direct sales, pin each audited or delivered rectangle to its top-left
cell centre for both fresh gear-copy and mapped Ctrl-click. Check bounds,
non-overlap, consistent dimensions per fingerprint and observed cursor.
Reject any EMPTY target cell. A fully OCCUPIED rectangle needs no second
highlight measurement. If any selected cell is UNKNOWN, require a fresh
guarded origin and matching dimensions for that item before copying.
Match all full fingerprints and any linked names before the first sale.
Park once and allow 750 ms for multiple sales or 180 ms for one.
Compare one fresh backpack frame against the entire expected removal.
Only a full match emits SOLD in order with one frame time. Closing is
a separate stage. On a difference report the affected cells, leave the
shop open and stop with pending intents. No second bag read, shop check,
gold check, OCR or compensating click. Buyback requires a separate player request.

For reviewed NORMAL and QUAD origins, require in-bounds, disjoint rectangles
with every cell OCCUPIED. Reject UNKNOWN or EMPTY within a requested area.
Use the whole-cell centre nearest the rectangle centre, breaking ties up
and left. Use this point for both fresh gear-copy and mapped Ctrl-click.
Match the complete fingerprint and any supplied name. Do not infer dimensions
from highlights or relocate a mismatch. A single immediate transfer copies
the source once at CHECK_SOURCE. Groups verify all sources before clicking.
Recheck after leaving a page. Keep independent destination verification.

The final vendor backpack comparison alone requests same-frame diagnostics.
VENDOR_BAG_DELTA retains its full diff and existing timing. An optional
samples suffix describes up to four mismatches as
RrCc@centreX,stripTopY:branch:dark/mid/lit/colour from inventory-grid.
This cannot change the result, authorize a retry or add a frame.
