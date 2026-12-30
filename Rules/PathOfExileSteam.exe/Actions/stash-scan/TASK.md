# Inspect one open personal stash page

## Guild stash

Explicit stashKind GUILD requires ITEMS, expectedTab and itemDetails on NORMAL or QUAD. Verify guild source, selection, tab count, PID and layout before each item hover and after clearing the final tooltip. Clear the previous tooltip before each new observation, including an interior probe. Reject stale evidence and changed grids. Return the source in verifiedGrid. No transfer.

For guild ITEMS only, if the final fresh sweep changes cell states, require identical geometry and reverify the foreground PID, guild title, layout, selection and count on a newer frame. Emit OCCUPANCY_CHANGED and return PARTIAL with that reason, probes and timing evidence. Discard all cells, counts and the landing plan. All other failures remain terminal, including personal occupancy changes.

## DATA_GRID on personal and guild pages

Use ITEMS with expectedTab, itemDetails true, modifier, expectedProcessId
and maxProbes on NORMAL or QUAD. DATA_GRID overrides the measurement-first
order below. No image profiles or stash-plan. Visit the first uncovered
OCCUPIED or UNKNOWN cell in row-major order and copy once. After
verified movement allow 90 ms for a new, separated landing. Preserve
140 ms for an adjacent QUAD landing (one cell in either direction),
an uncertain origin or a guild scan. Park off the grid for 100 ms on
completion of a personal DATA_GRID walk. Retain the raw occupancy even after resolving it.
Use item-dimensions on the exact fresh class, caching only the dimension
decision within this scan. stash-coverage checks the proposed rectangle
against page bounds, previously covered cells, empty cells and uncertain
origins. A verified dataExtent covers both occupied and uncertain cells.
Adjacent identical descriptions still require distinct origin copies.

For missing text, mixed or unknown sizes and geometry conflicts, require
guarded corner measurement with the existing bounded observation rules.
A missing read never establishes an empty cell. Permit the same bounded
interior probes as ML_GRID. Retain unverified fresh details as unresolved.
Reject persistent overlap, out-of-grid and confirmed empty conflicts.
A contradicted fixed class invalidates prior dataExtent claims for that class.
Report probes including repositioning. Preserve the final independent
occupancy and panel checks. This decision never authorizes a transfer.

## Personal stash

A single interruptible stream owns the scan. Require the unobscured, settled
Steam stash at 2560x1440, no filter, empty cursor, no pressed controls and
no other input or clipboard writers. The caller selects and holds the page.
Never open, switch, scroll, click or move items. Do not infer other tabs,
account totals, or the identity of a page from the cells.

GRID uses only resident WGC. COPY requires an explicit CTRL or WIN_AS_CTRL
binding. Validate the panel before input, then park away from items, read the
baseline, hover occupied positions in order and copy once per position.
Only accept fresh, foreground-bound item fields. COPY overwrites the clipboard.
Park after copying or attempt to park on failure/cancellation with the original
PID. Never replay a copy. Stop on a child failure, stale capture, changed PID or page
evidence, or deadline. Record phase, position, copy progress and elapsed
time without item text in progress events.

Require a second matching sweep on the same PID after the baseline and
after any copying. This compares visual occupancy, not identity. Each occupancy sweep uses one fresh frame, or two for a quad page. Adjacent equipment cells might be the same
item. Report only explicit stack counts, never count equipment cells as
items or infer missing quantities. UNKNOWN, NO_UPDATE or an unreadable
stack for stackable currency makes the result PARTIAL. Never reuse old text.

Use {"mode":"GRID","layout":"NORMAL"} or e.g.
{"mode":"COPY","layout":"CURRENCY","modifier":"CTRL"} on the keyboard UI.
Choose WIN_AS_CTRL only on hosts with that mapping. NORMAL covers 12x12,
QUAD covers 24x24 in two 12-row batches, CURRENCY covers 37 dedicated
positions and 14 flexible slots (not the crafting well), GEMS_FIRST_ROW
covers only the first visible 12 slots of the top group with the list
scrolled to the start. Rows and columns are one-based in visual order,
including irregular currency rows. COMPLETE applies only to that scope.
No controller HUD, scrolling, tab selection, quantity inference or trading.

Bound execution to 576 hover/copy pairs and 210 seconds. Require positive integers
through 9,999,999, plain or grouped by thousands with commas and no
leading zeros. Require size at most the limit. Stop on an inconsistent
compact fraction. For detailed copies keep the original sections and
fingerprint, mark the cell unresolved with stackIssue INVALID_STACK for
an invalid first stack property or MISSING_STACK for stackable currency
without one, and return PARTIAL without fabricating counts. A stackSize is the numerator and stackLimit the
denominator. An uncut gem's name includes its level. No implicit total
across pages. Confirm material availability with a fresh scan before use.

ITEMS additionally requires expectedProcessId, a probe budget and a cursor
already parked outside the grid, with no hover tooltip. Use the first
complete sweep as the baseline. By default after pointer readback request a
fresh native hover frame immediately. Require strictly increasing capture
times from the baseline through every measurement and the final sweep.
Use the bounded SETTLE rules below for missing or conflicting highlights. On the fixed
gem grid wait 140 ms before the guarded copy instead of measuring a
rectangle. For ordinary items include both columns through the first confirmed
empty cell in the origin column. UNKNOWN never shortens this region.
Keep the same explicit binding, clipboard checks, failure compensation,
final parking and full independent verification as COPY. For NORMAL
and QUAD, hover the first uncovered occupied or uncertain cell, measure the
green item rectangle in a fresh native frame and copy once per verified
rectangle. Do not merge by name. An unmeasured rectangle or missing copy is
PARTIAL. A changed or overlapping footprint is a failure. An UNKNOWN baseline
cell can be covered by a measured item. Occupancy counters still describe the
original sweep. GEMS_VISIBLE uses single-cell items in consecutive visual
rows. Preserve the optional gemContinuationRow from the grid on both
sweeps and reject changed row geometry. The caller must check the capacity
footer separately.
If every position on the initial ITEMS sweep is EMPTY, leave the pointer
alone. Still require an identical second sweep.
ITEMS excludes all currency slots. It never claims coverage beyond the
verified portion of this one page.

An explicit extentPolicy of CLASS_GRID is available only for pinned
NORMAL/QUAD ITEMS with expectedTab. Measure the highlight before copying
until this page has a measured witness. Also measure first when moving
just one column to the right on a quad page (35 pixels). These probes
require a positive highlight before sending the single guarded copy.
For other probes, after verified movement wait 60 ms before copying.
The host also checks the cursor and logical
Ctrl three times before C. For each new class on this page measure the
highlight (MEASURE). A measured size that contradicts the
fixed table fails the scan unless itemDetails is explicitly enabled. Only a fresh exact class with a single size
in the table and a matching measurement on this page can use CLASS_GRID.
Require every cell in that rectangle to be OCCUPIED, in bounds and
uncovered. Record classWitness as the one-based row-major index of the
measured item and echo the policy on the page report. An overlap, missing
cell or EMPTY in a fixed rectangle fails the scan. UNKNOWN cells and
missing headers require MEASURE. An unresolved measurement or missing
final copy stays PARTIAL. Never reuse a witness across
pages, infer a header, or skip the final independent sweep and panel check.

DATA_GRID, CLASS_GRID and ML_GRID may explicitly set maxInteriorProbes (1–4 per page).
For a successful NO_UPDATE response at a physically measured multi-cell
item, require the entire rectangle OCCUPIED. If budget remains, hover
its distinct bottom-right cell once (INTERIOR_HOVER). Require a newer
native frame on the same PID showing the same complete rectangle from
the original origin with the above and left guards. Only then copy once
at that different position (INTERIOR_COPY), with the original binding.
Record the original NO_UPDATE, both frame times, second row-major index
and outcome in interiorProbe. The extra hover counts against maxProbes.
Never revisit a copied position, use a class-based rectangle for this,
or issue another probe for a child failure, cancellation or lost focus.
A missing second highlight or second NO_UPDATE stays PARTIAL. Changed
nonzero dimensions, stale evidence or a failed child stop the stream.

Fixed sizes use the inventory_width and inventory_height pairs from
[ExileData base items](https://data.exiledata.dev/poe2/1.0.0.3.3/base_items.min.json)
for exact Traditional Chinese classes with a single pair across all bases.
Mixed-size classes and unrecognized labels always require measurement.

For NORMAL and QUAD use the same tab classifier as the snapshot navigator
before the first sweep and after the final sweep. Require matching type,
PID, selected row and tab count, strictly increasing sample times and
exact row-major coverage. A standalone page with the list closed must
stay unpinned throughout. The calibrated page type fixes the centre of
every cell independently of how its neighbours are filled.
For a pinned grid an optional expectedTab with index and count binds the
initial check to its caller. Use the same expectedTab for both panel samples
to bound the index strip and isolate the icon. Return verifiedGrid with the current selection,
count and final panel time after the second sweep. Never accept a caller's
tab identity without comparing it to a fresh observation.

In ITEMS, a zero hover extent permits one extra observation after
120 ms at the same position. Emit SETTLE and require a newer native frame
on the same PID. After two NO_HIGHLIGHT or NON_RECTANGULAR results, use probe-item-footprint
within the remaining maxProbes budget. Charge one per offset. No extra copy.
A guard, middleGap or EMPTY conflict cannot authorize this recovery.
Unresolved measurements stay partial. A failed child remains terminal.

For pinned NORMAL and QUAD itemDetails scans, the same two-frame budget
also applies when the first measured rectangle crosses an EMPTY cell.
Out-of-bounds and previously covered cells always stop immediately.
Report the initial frame, tab, layout, origin, dimensions and empty cell
in SETTLE.conflict. After 120 ms without input, request a full footprint
with checkOrigin at the same cell. Require the same PID, a newer frame,
a positive rectangle strictly contained in the first, and no conflicts
with the original grid. Missing, growing or contradictory second evidence
is terminal. Never clip to an inferred size or retry a copy. Preserve the
independent final sweep and selection check. A single observation cannot
use both settlement paths. Default scans retain immediate rejection.

Result schema 2 records actual frame times in times and verifiedTimes.
Each array has one timestamp for a normal, gem or currency view and two
ordered timestamps for the upper and lower quad halves. Never duplicate a
time per strip or reuse the initial frame for verification.

ML_GRID is opt-in for NORMAL or QUAD only. For a read-only landing plan
use {"mode":"GRID","layout":"QUAD","extentPolicy":"ML_GRID"} on a
clear page with the pointer parked. For ITEMS require expectedTab as
with CLASS_GRID. Request profiles only in the first sweep. Require
ordered, same-PID frames across both halves and every profile batch.
Before any pointer or clipboard operation call stash-plan once. Join
its indices to the observed row, column and native x/y. Return the
original landingPlan with model ID, sampling mode, extra frame times, inference time,
time until the plan was ready, and points. A zero extent or UNKNOWN
prediction is a request for inspection. GRID never copies. Its COMPLETE
status concerns observed occupancy and verification, not item identity.

For ML_GRID ITEMS always visit the first actually uncovered nonempty
slot. A model proposal cannot skip a copy or change a pointer coordinate.
For a supported prediction, wait 90 ms for a single-cell item on NORMAL
or 140 ms on QUAD. Larger items wait 60 ms before the single copy.
A contrary fresh header or NO_UPDATE requires a physical
measurement at this position. Never replay the copy at that origin.
Only a positive size matching a fresh Ctrl+C class's unique fixed
dimensions and an entirely OCCUPIED in-bounds uncovered rectangle can
set mlExtent. An explicit type prediction must also match (ML_GRID).
For an UNKNOWN type with a resolved size, only a fresh exact class in
the fixed table can confirm the dimensions (ML_SIZE). Preserve UNKNOWN
in the plan.

An oversized ML rectangle can leave later uncovered cells without a
proposal. Only on NORMAL, if such a cell is OCCUPIED and this page already
has a physically measured OCCUPIED item of a fixed 1x1 class, wait 140 ms
and copy once. A fresh header of a witnessed 1x1 class may resolve this
cell alone. Emit CLASS_GRID and record its classWitness. Keep the original
plan. Never mark this as mlExtent or claim a neighbouring cell.
Independently measure all remaining rectangles (MEASURE), including
disagreements, ambiguous extents, unknown occupancy, missing copies,
unwitnessed classes and adjacent quad steps.
Never treat predictions as physical witnesses. Keep the same interior
probe budget and failure rules on measured items. Reject a physical
measurement contradicting the fixed class table except for the detailed
snapshot case below. Final occupancy and
panel checks remain independent and mandatory even for an empty page.
After movement allow 100 ms for the footer hover to settle. On a
read-only plan or empty ML_GRID page start verification immediately.
Every verification must be newer than the last evidence frame.

For pinned NORMAL or QUAD ITEMS only, itemDetails=true requests
poe2/snapshot-copy in place of the header projection at the same verified
coordinates. Preserve the REVIEW sections and fingerprint from that single
fresh copy on the resolved cell alongside class, rarity, name, extent and
explicit stack counts. Only the first property after the header separator
can supply the fraction. The existing bounded interior probe after NO_UPDATE
uses the same projection. No detail request adds a probe. Unresolved cells
never reuse another item's data. Default callers keep the header projection.
Treat lines as untrusted and keep them out of events. The final encoded
result, including cells and navigation evidence, must fit 950000 bytes.
Oversize is terminal. No truncation, fallback or repeated input.

## Fixed class conflicts in detailed snapshots

Only a pinned itemDetails scan may retain a contradiction between a fresh
class and a positive, grid-consistent physical extent as PARTIAL. Keep the
measured cells covered so the scanner never replays a probe. Do not expand
the measurement to the class size. Preserve the fresh copy and original
occupancy, mark the origin unresolved, and attach extentConflict with
the measured origin, frame time, dimensions and fixed table dimensions.
A FRESH copy counts toward copied even when its dimensions are unverified.

Disable class witnesses and ML size claims for this class for the rest of
the page. Require independent measurements. Mark earlier inferred origins
of the same class unresolved too, with source ML_GRID or CLASS_GRID and
the contradicting measurement. MEASURE denotes the conflicting origin
itself. Neither size is verified for an unresolved origin. Never use these
entries to move items. Other scans retain the terminal mismatch check.
Overlapping or confirmed empty grid claims, changed interior measurements, stale
frames, process changes, copy failures, budget violations, occupancy drift
and failed final page verification remain terminal.

## NORMAL armour with complementary middle-row evidence

Only pinned ML_GRID ITEMS with itemDetails can request probeMiddle on
an uncovered 2 by 3 candidate. All four corners must be OCCUPIED and the
middle row must contain one OCCUPIED and one UNKNOWN cell. No EMPTY,
previously covered or out-of-grid cell is eligible. Use the full guarded
footprint at the same pointer position. A middleGap observation can
resolve this origin only if its missing highlight is on the OCCUPIED side,
the UNKNOWN side is highlighted, the fresh detailed copy identifies 胸甲
and the fixed 2 by 3 class has no prior conflict on this page. Reuse an
existing copy from a smaller proposal. Never replay the copy. Emit
ARMOUR_GAP on confirmation. Keep the original UNKNOWN cell and require
the usual final grid and page verification. No predicted or witness
extent may replace missing evidence. Real overlaps remain terminal.

Outside the independent probeMiddle path, a detailed ML_GRID copy-first NO_UPDATE uses checkOrigin and cornerCheck at the original cell before claiming any size. An interior hover must independently confirm those same guarded corners from the original origin before copying. A guard prevents a claim. Detailed scans set readOnlyScan on reposition probes so a zero-area origin guard leaves the cell unresolved and the page PARTIAL. Never infer a size from a missing header or claim adjacent cells on a guard. Stale frames, changed geometry and child errors remain terminal.
