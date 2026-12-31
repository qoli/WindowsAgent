# Observe the item container or tooltip from memory

Finite read-only observation. Supply expectedProcessId and optionally mode
MEMORY_FIRST (default), MEMORY_ONLY, MEMORY_THEN_GRID or SCREEN_ONLY. The host binds the
foreground Steam executable and Rule. No navigation, user input, clipboard,
OCR, polling or file access. Read-only use within snapshot. No transfer authority.

In every memory mode call only stash-page-memory first. PARTIAL_ITEMS means
stable bound item rectangles on the reviewed personal stash UI path with
the requested geometry. No WGC or pixel check. No page name, ordinal, tab count,
ownership or complete inventory is inferred from that path. Inventory metadata
keys are untranslated. See missing for unavailable details. Missing fields
never select another source. Stable endpoints do not exclude a switch away and
back between reads. This diagnostic must not authorize a transfer.

MEMORY_FIRST and MEMORY_ONLY report a domain miss directly. No mode switch,
pixel check or input is required. Memory may retain inactive containers.
For the focused item use inspectFocused=true, details=true and surface
BACKPACK or STASH. Use NORMAL or QUAD for a known STASH layout. Automatic scale can return AMBIGUOUS_SCALE. For example, use
`{"expectedProcessId":42,"surface":"STASH","layout":"QUAD","details":true,"inspectFocused":true}`
with the current foreground PID. The result can include focusedAt and lines.
An absent match returns no focusedAt and an empty lines array on an item
result. Focus is measured from the grid, never inferred from the number of
attached tooltips. Raw lines can include alternate or inactive labels.

Use inspectAt with a one-based item origin, details=true and surface BACKPACK
or STASH (NORMAL, QUAD or FRAGMENTS section 2). The returned lines belong
to that owner. They do not establish which tooltip is currently displayed.
Use quoteAt on SHOP for price evidence. Neither accepts a screen mode.

Only operations needing occupancy verification opt into MEMORY_THEN_GRID.
It can advance only on
NO_SIGNATURE, NO_VISIBLE_ITEMS or AMBIGUOUS_SCALE (no unit distinguishing
12-column from 24-column coordinates). No catching child errors. Permission,
protocol, budget, process and structural failures always terminate. Attempts
are ordered and source-specific. Screen results never incorporate memory data.

Only for that fallback or SCREEN_ONLY use snapshot-panel for a selected
personal stash tab in the 2560×1440 keyboard UI. Check PID, panel, selection,
count, layout and increasing WGC timestamps around stash-grid compact NORMAL
or QUAD_TOP and QUAD_BOTTOM, including between halves. OCCUPANCY_ONLY returns
row-major E/O/U (empty evidence, occupied evidence, unknown) and frame times,
never an item list or a claim of zero items. Other layouts fail explicitly.

## Visible content

Use surface STASH, SHOP or BACKPACK with details=true. For STASH only, layout may be supplied by the existing navigation owner. A successful memory result has no visual dependencies. Read missing per item. A screen fallback on this interface uses guarded native 6×6 centres and reports states and vote counts only. SHOP requires the open merchant panel, BACKPACK the keyboard inventory rail. The original compact screen interface remains available when surface and details are omitted.

Fixed and grouped special layouts require MEMORY_ONLY or MEMORY_FIRST with details=true.
Return special slot or page evidence. Gems require a validated scroll sequence
owned by snapshot and are not a public standalone layout.

Backpack reads automatically consider both layouts. visibleBag remains
accepted for compatibility. A missing surface never proves an empty bag.
