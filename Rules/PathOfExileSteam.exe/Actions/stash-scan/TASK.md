# Inspect one open personal stash page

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
after any copying. This compares visual occupancy, not identity. Each sweep uses one fresh frame, or two for a quad page. Adjacent equipment cells might be the same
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

Bound execution to 576 hover/copy pairs and 210 seconds. Stop on an
inconsistent fraction. A stackSize is the numerator and stackLimit the
denominator. An uncut gem's name includes its level. No implicit total
across pages. Confirm material availability with a fresh scan before use.

ITEMS additionally requires expectedProcessId, a probe budget and a cursor
already parked outside the grid, with no hover tooltip. Use the first
complete sweep as the baseline. Wait 45 ms before the first independent
hover measurement, or 60 ms on the fixed gem grid before the guarded
copy. For ordinary items include both columns through the first confirmed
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

For NORMAL and QUAD use the same tab classifier as the snapshot navigator
before the first sweep and after the final sweep. Require matching type,
PID, selected row and tab count, strictly increasing sample times and
exact row-major coverage. A standalone page with the list closed must
stay unpinned throughout. The calibrated page type fixes the centre of
every cell independently of how its neighbours are filled.
For a pinned grid an optional expectedTab with index and count binds the
initial check to its caller. Return verifiedGrid with the current selection,
count and final panel time after the second sweep. Never accept a caller's
tab identity without comparing it to a fresh observation.

In ITEMS, only a zero hover extent permits one extra observation after
120 ms at the same position. Emit SETTLE and require a newer native frame
on the same PID. No second movement or key press. A second uncertain
extent stays unresolved. A failed child remains terminal.

Result schema 2 records actual frame times in times and verifiedTimes.
Each array has one timestamp for a normal, gem or currency view and two
ordered timestamps for the upper and lower quad halves. Never duplicate a
time per strip or reuse the initial frame for verification.
