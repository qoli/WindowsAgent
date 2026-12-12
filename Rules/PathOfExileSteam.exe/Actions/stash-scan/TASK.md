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
PID. No retry. Stop on a child failure, stale capture, changed PID or page
evidence, or deadline. Record phase, position, copy progress and elapsed
time without item text in progress events.

Require a second matching sweep on the same PID after the baseline and
after any copying. This compares visual occupancy, not identity. Each slot
is a separate observation. Adjacent equipment cells might be the same
item. Report only explicit stack counts, never count equipment cells as
items or infer missing quantities. UNKNOWN, NO_UPDATE or an unreadable
stack for stackable currency makes the result PARTIAL. Never reuse old text.

Use {"mode":"GRID","layout":"NORMAL"} or e.g.
{"mode":"COPY","layout":"CURRENCY","modifier":"CTRL"} on the keyboard UI.
Choose WIN_AS_CTRL only on hosts with that mapping. NORMAL covers 12x12,
QUAD covers 24x24 in two 12-row sweeps, CURRENCY covers 37 dedicated
positions and 14 flexible slots (not the crafting well), GEMS_FIRST_ROW
covers only the first visible 12 slots of the top group with the list
scrolled to the start. Rows and columns are one-based in visual order,
including irregular currency rows. COMPLETE applies only to that scope.
No controller HUD, scrolling, tab selection, quantity inference or trading.

Bound execution to 576 hover/copy pairs and 210 seconds. Stop on an
inconsistent fraction. A stackSize is the numerator and stackLimit the
denominator. An uncut gem's name includes its level. No implicit total
across pages. Confirm material availability with a fresh scan before use.
