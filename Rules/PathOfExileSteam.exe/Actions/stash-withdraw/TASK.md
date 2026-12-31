# Inspect or withdraw from one open stash tab

Withdrawal reads the keyboard rail and all 60 backpack cells in one
fresh KEYBOARD_FRAME per board check. Use one final observation of both grids after the last shortcut on a page. Preserve exact deltas and never replay clicks.

Use the pinned Traditional Chinese keyboard NORMAL or QUAD personal stash,
empty cursor, exclusive input, live PID, page and configured Ctrl binding.
REVIEW copies the descriptions and fingerprints and reports unresolved cells.
WITHDRAW accepts one to twelve whole objects by name and quantity or by
row, column, width, height and fingerprint. Names are limited to the 80 characters returned by gear-copy. Exact
origins may also bind itemName. Check every supplied name against the fresh
source copy before dispatch. A matching digest
does not override a name mismatch.
A duplicate requires a fingerprint or exact origin unless taking every match.
Partial identification cannot prove a unique name. Exact entries skip full-page review. A guarded origin may require
reading its immediate neighbor. No price, rarity, destination policy or vendor intent.
Check both grids, capacity and all requested sources before the first click.
Use one internal withdraw-item click per selected source. Verify exact source
removal, backpack delta and copied destination fingerprint. Preserve per-item
events on interruption. Never replay a pending click. No stack splitting.

At baseline only, for an existing UNKNOWN cell, examine at most 12 distinct
occupied candidate origins per page within the maximum 2×4 footprint.
For a known delivery in this sale round use only the receipt origin,
dimensions and fingerprint. Require a fresh origin-guarded BACKPACK
measurement of the entire rectangle, no EMPTY cells or overlaps, and
a fresh gear-copy. Emit BAG_FOOTPRINT at the verified origin. Park and
require an identical new 60-cell frame. Retain the raw UNKNOWN cells as
unavailable. Reject uncovered cells with BAG_PRECLICK. Empty-bag and
preserveBagAfter contracts still require a fully known initial grid.

The 300 second withdrawal deadline starts at page entry, including when linked.
Never count UNKNOWN as free. Preserve the raw grid for the next handoff.

REVIEW keeps reason FOOTPRINT and supplies footprintIssue from the last
guarded observation when available. WITHDRAW_SOURCE_CHANGED includes
phase PREFLIGHT or CHECK_SOURCE, tab, origin, frame time and a reason
(FOOTPRINT, NO_UPDATE, SIZE, NAME or FINGERPRINT). Observed 0x0 indicates no
verified copy with dimensions. Never publish copied text or fingerprints
in failure messages. Use check-item with probeFootprint for independent
read-only diagnosis. Its result cannot replace a source check.

For NORMAL review or name search only, a repeated identical single guard plus a positive
singletonHighlight on both frames may trigger CHECK_NEIGHBOR. Both slots
must be OCCUPIED. Only a 1x1 request or a review is eligible. At the
immediate guarded neighbor require a strict origin-checked 1x1 rectangle
and fresh copy. Return to the target, require the same
guard and singleton highlight on a newer frame, then copy once. Both
copies must be fresh with distinct fingerprints. This
does not use saved descriptions as proof. Ambiguity stays unresolved.

Each guarded preflight and pre-click source check obtains its own evidence.
A previously observed neighbor identity is used only to reject drift.
The target must still match the request, the 1500 ms check remains in
force for each fresh identity. Never click a
neighbor. Other layouts and ordinary multi-cell checks are unchanged.

For a guarded transfer require the same guard direction and fresh neighbor
fingerprint at preflight and immediately before transfer. Reject a guard
that appears or disappears between checks. The 1500 ms source window
starts before moving back to the final target and includes hover settling,
measurement and copying. All observations still count toward the original
300 second page deadline. No extension or replay after expiry.

The standalone and stash-sale paths share begin_withdrawal, preflight
and take_checked. A batch pins the first observation of each page to
the most recent selection or previous page result. Every new page owns
its own 300 second clock. Preflight never authorizes a later click alone.

When embedded in stash-sale, QUICK_CLICK carries the requested unit and
verified origin. ITEM_VERIFIED adds its observed backpack destination.
The standalone entry accepts no batch identity and emits no such extension.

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

Optional WITHDRAW requireEmptyAfter binds the first observation to a
newer frame than the supplied tab evidence. Require all 60 cells EMPTY
on the normal initial sweep and emit EMPTY_VERIFIED before preflight.
Keep the full unchanged-board check before transferring. Missing or
uncertain evidence never authorizes a click.

For review or name search, if the first centre observation is inconclusive, a valid second measurement
starts its window before the settle wait. A VERIFIED same-cell probe
uses the start of its successful landing, conservatively measured from
child dispatch plus its monotonic attemptStartMs offset. Keep the final
move, settle, measurement, centre restoration, fresh copy and validation
inside 1500 ms. For one item check its window again after QUICK_CLICK. For a group check identities at preflight and bound each move through journal emission to 1500 ms. QUICK_CLICK records intent only. Treat an interrupted operation
as uncertain and never replay. Earlier observations still consume the
300 second deadline. Neither failed probes nor stale frames authorize input.

WITHDRAW pins expectedTab and verifyLayout together for each panel check.
Measure selectors through the required bottom rail and the selected icon.
For a single item, after parking following the click count the fresh panel read toward the
100 ms settle interval before sweeping. Keep the preflight stability check. REVIEW retains the full unpinned panel.

WITHDRAW requests compact stash-grid observations and checks the exact
layout, both ordered native axes, cell count and time of every part.
Decode every cell including UNKNOWN. Use the initial board, unchanged preflight board and one terminal board.
Events include cumulative completed board sweeps, gridMs (all stash
parts), bagMs and panelMs (closing selector check per sweep). Counters
exclude initial and post-click standalone panel checks. REVIEW still
reads full cells.

For a single exact WITHDRAW, preserveBagAfter binds the initial observation
to the supplied timestamp and returns the original 60 known cells as
bagBaseline. Reject simultaneous requireEmptyAfter, named or multiple
requests, uncertain initial cells and insufficient space before transfer.
Keep all source, destination delta, fingerprint and final checks.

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
