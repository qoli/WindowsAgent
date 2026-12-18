# Sell an authorized selection to Doryani in one stream

Withdrawal reads the keyboard rail and all 60 backpack cells in one
fresh KEYBOARD_FRAME per board check. Require a newer independent board
after the destination copy. Preserve exact deltas and never replay clicks.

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

The linked normal-tab jewelry check can emit CHECK_NEIGHBOR during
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

For NORMAL and QUAD stash origins only, after both centre measurements
report insufficient highlight (NO_HIGHLIGHT or NON_RECTANGULAR), call
probe-item-footprint for up to two same-cell offsets. Require a fresh
guarded rectangle with diagonal support. Return to the centre before
copying. On exhaustion keep the original rejection. Never bypass a guard,
extend a deadline, retry a copy or change a click position.

The embedded stash-withdraw stage uses the successful source measurement
window, including centre restoration and copy, with a final 1500 ms
guard immediately before input. No retry after expiry.

SALE_TARGET_CHANGED reports the expected backpack origin, dimensions
and failed check without the item description. A SHAPE gap is unresolved.
Stop before sale and obtain a separate audit. Never repeat the withdrawal.
