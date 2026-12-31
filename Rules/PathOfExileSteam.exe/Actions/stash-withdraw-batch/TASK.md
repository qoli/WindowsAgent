# Withdraw a personal stash batch and leave the stash open

One interruptible stream, foreground Steam PID and reviewed Rule generation.
Require the approved selection, empty hand, exclusive keyboard control,
clipboard overwrite, Traditional Chinese 2560×1440 hideout HUD with the
personal stash label visible or the keyboard stash already open. Keep
the pinned list stable, filters clear and panels unobstructed.

Use WITHDRAW_TO_BACKPACK_ONLY, the configured modifier and 1–12 whole
objects total. Each entry adds one-based tabIndex to a stash-withdraw
selector (itemName and quantity with optional fingerprint, or row, column,
width, height and fingerprint with optional itemName). Also accept the
stash-sale nested origin form with name, quantity 1 and fingerprint.
Optional tabCount pins the reviewed list. NORMAL and QUAD only.

Open or reuse once. Preflight each distinct page in first occurrence order,
resolve named requests once per page, reject ambiguous matches, overlaps,
stale identity or insufficient space before transferring. On revisiting a
page verify the selected tab, layout, source grid and cumulative backpack
before any transfer. Each page retains its original 300 s withdrawal budget
including intervening pages. Require a guarded source and fresh copy per selection. Require the exact source removal, backpack rectangle, new
destination fingerprint and stable boards with the selected tab open.

Observe action.poe2.stash-withdraw events. processed and VERIFIED are
page-local. QUICK_CLICK is intent only. ITEM_VERIFIED adds the destination.
batch.transferIndex, itemIndex and unitIndex are one-based execution,
input and quantity indices. Only COMPLETED with VERIFIED and matching
receipts for all units proves the batch. On cancellation or failure keep
verified progress, treat unmatched intent as uncertain and inspect fresh
evidence before any new plan. No replay, sale, close or rollback.

Regenerate from Tools/stash_sale/batch.star and stash-withdraw via
Tools/stash_sale/build.py. Check both generated streams with --check.

Use the shared stash-withdraw baseline checks for existing backpack
items. BAG_FOOTPRINT records a guarded hover and fresh copy, never a
transfer. Keep UNKNOWN unavailable and require exact raw grid stability.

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

For reviewed NORMAL and QUAD origins, require in-bounds, disjoint rectangles
with every cell OCCUPIED. Reject UNKNOWN or EMPTY within a requested area.
Use the whole-cell centre nearest the rectangle centre, breaking ties up
and left. Use this point for both fresh gear-copy and mapped Ctrl-click.
Match the complete fingerprint and any supplied name. Do not infer dimensions
from highlights or relocate a mismatch. A single immediate transfer copies
the source once at CHECK_SOURCE. Groups verify all sources before clicking.
Recheck after leaving a page. Keep independent destination verification.
