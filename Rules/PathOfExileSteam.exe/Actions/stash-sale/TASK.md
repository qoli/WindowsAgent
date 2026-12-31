# Sell an authorized selection to Doryani in one stream

Withdrawal reads the keyboard rail and all 60 backpack cells in one
fresh KEYBOARD_FRAME per board check. Require a newer independent board
after the last copy on each page and on any uncertain backpack. Preserve exact deltas and never replay clicks.

Exclusive Traditional Chinese keyboard HUD near the personal stash in the
hideout. Empty pointer, pinned tabs, clipboard overwrite and explicit sale
scope. Bind the Steam PID, Ctrl mapping, numbered NORMAL or QUAD tabs and
1–12 whole objects by name and quantity. Supply fingerprints to disambiguate.
Bind the exact name (1–80 characters) even with an origin and fingerprint.
For multiple tabs preflight every page and check combined capacity before
any transfer. Pin the resulting origins, dimensions, fingerprints, names and
layouts for the return pass. Each page still requires fresh source checks.
This sells immediately at the NPC price without reading amounts. Never run for advice.

One foreground-bound invocation owns opening, tab selection and withdrawal,
closing the stash, opening Doryani, auditing the backpack, selling each verified
item via DIRECT and checking exact backpack changes, closing and checking HUD. The model chooses items.
Only matched withdrawal destinations can be sold. Preserve stage events
and QUICK_CLICK, ITEM_VERIFIED, SALE_PENDING and SOLD. A lost or cancelled
stream may have transferred or sold some items. Inspect current evidence,
never replay a click or batch. Close failure cannot undo prior sales.

Open the stash, switch tabs, close the panel and open or close the shop
through their own linear Actions. Follow action.child events for navigation.
The parent pins each handoff to the last observation. It uses the same
withdrawal, audit and sale functions as the standalone entries. Keep raw
inspection results, coverage and page plans local to this invocation.
The parent owns the batch receipt. The audit clock starts at audit.

Rebuild with python3 Tools/stash_sale/build.py from this Rule workspace
when changing those three shared stages, schemas or workflow.star. The
builder copies the shared definitions verbatim and rejects collisions.

Verify uncertain destination cells by origin, hover extent and fresh fingerprint, never by icon appearance alone.

Read-only settling is bounded by each linked stage. No retry of commands. Use the difference between backpack-audit cells and occupancy to identify resolved samples. Only unchanged UNKNOWN cells inside successfully audited rectangles can be preserved alongside the sale target. An unresolved cell outside these rectangles still blocks sale.

For one full backpack set requireFullBag to true. Supply up to 12 items
from one tab, each with quantity 1, fingerprint and an origin object with
row, column, width and height. Use reviewed origins and pack in input
order. Require 60 selected cells before withdrawal and a complete audit
matching every target and covering all 60 cells before FULL_BAG and SELL.
A failure can leave items in the backpack. Never replay the stream.

The linked withdrawal stage reports WITHDRAW_SOURCE_CHANGED with the
failing tab, origin, phase and evidence type. A PREFLIGHT failure blocks
all clicks for that stage. Preserve earlier ITEM_VERIFIED receipts from
other pages. Never repeat an earlier transfer to diagnose a later failure.

The linked normal-tab name search can emit CHECK_NEIGHBOR during
source verification. This is a hover and fresh copy only. It never adds
that neighbor to the requested items or authorizes a sale on its own.

For a guarded transfer require the same guard direction and fresh neighbor
fingerprint at preflight and immediately before transfer. Reject a guard
that appears or disappears between checks. The 1500 ms source window
starts before moving back to the final target and includes hover settling,
measurement and copying. All observations still count toward the original
300 second page deadline. No extension or replay after expiry.

## Per-item evidence

The Harness sets requireBatchEvidence to true. An older package that
does not support this field must reject the request before input. The
current package always emits batch metadata, including for older callers
that omit the field. False is invalid.

All indices are one-based. batch.itemIndex identifies the input entry.
unitIndex counts copies within that entry. saleIndex follows actual
execution after grouping by first appearance of each tab. QUICK_CLICK
includes these indices, tabIndex, sourceRow and sourceColumn. It records
intent only. ITEM_VERIFIED adds the observed inventoryRow and
inventoryColumn. SALE_PENDING, SOLD and the corresponding sold receipt
carry that same complete batch object. Never put item text, fingerprints,
clipboard contents or unobserved prices into progress events.

A verified withdrawal proves transfer only. SALE_PENDING without SOLD is
unresolved. Keep prior verified items on any later failure. Only a complete,
causally linked history with a matching failed or cancelled terminal can
prove a later step was never attempted. Loss of contact alone leaves that
step unknown. No history read authorizes another input.

For reviewed NORMAL and QUAD origins, require in-bounds, disjoint rectangles
with every cell OCCUPIED. Reject UNKNOWN or EMPTY within a requested area.
Use the whole-cell centre nearest the rectangle centre, breaking ties up
and left. Use this point for both fresh gear-copy and mapped Ctrl-click.
Match the complete fingerprint and any supplied name. Do not infer dimensions
from highlights or relocate a mismatch. A single immediate transfer copies
the source once at CHECK_SOURCE. Groups verify all sources before clicking.
Recheck after leaving a page. Keep independent destination verification.

For review or name search on NORMAL and QUAD only, after both centre measurements
report insufficient highlight (NO_HIGHLIGHT or NON_RECTANGULAR), call
probe-item-footprint for up to two same-cell offsets. Require a fresh
guarded rectangle with diagonal support. Return to the centre before
copying. On exhaustion keep the original rejection. Never bypass a guard,
extend a deadline, retry a copy or change a click position.

The embedded stash-withdraw stage uses the successful source measurement
window, including centre restoration and copy, with a 1500 ms source window and separate bounded landing for each grouped click. No retry after expiry.

SALE_TARGET_CHANGED reports the expected backpack origin, dimensions
and failed check without the item description. A SHAPE gap is unresolved.
Stop before sale and obtain a separate audit. Never repeat the withdrawal.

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

The final vendor backpack comparison alone requests same-frame diagnostics.
VENDOR_BAG_DELTA retains its full diff and existing timing. An optional
samples suffix describes up to four mismatches as
RrCc@centreX,stripTopY:branch:dark/mid/lit/colour from inventory-grid.
This cannot change the result, authorize a retry or add a frame.
