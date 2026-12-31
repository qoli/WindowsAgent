# Observe the currently visible stash page

Finite read-only observation. Supply expectedProcessId and optionally mode
MEMORY_FIRST (default), MEMORY_ONLY or SCREEN_ONLY. The host binds the
foreground Steam executable and Rule. No navigation, user input, clipboard,
OCR, polling or file access. Read-only use within snapshot. No transfer authority.

In either memory mode call only stash-page-memory first. PARTIAL_ITEMS means
stable visible item rectangles on the reviewed personal stash UI path with
the requested geometry. No WGC or pixel check. No page name, ordinal, tab count,
ownership or complete inventory is inferred from that path. Inventory metadata
keys are untranslated. See missing for unavailable details. Missing fields
never select another source. Stable endpoints do not exclude a switch away and
back between reads. This diagnostic must not authorize a transfer.

MEMORY_ONLY reports a domain miss directly. MEMORY_FIRST can advance only on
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

Fixed and grouped special layouts require MEMORY_ONLY and details=true.
Return special slot or page evidence. Gems require a validated scroll sequence
owned by snapshot and are not a public standalone layout.

visibleBag selects the read-only visible backpack contract. A successful memory result is final. A side container with no visible items can supply only occupancy through the corresponding 6x6 patches, bracketed by source checks. Absence of a verified surface is never proof of an empty bag. Operation-bound requests retain their original profile.
