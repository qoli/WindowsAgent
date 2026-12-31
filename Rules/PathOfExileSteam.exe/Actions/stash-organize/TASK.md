# Organize the visible backpack in one personal stash session

Use a matched PID, Traditional Chinese default 2560×1440 UI, released controls,
empty cursor, no overlays, exclusive input and the current personal tab order.
PLAN reads the backpack in memory without checking or changing input mode.
Supply occupancy masks for any destination needed during PLAN, since
memory alone cannot bind an arbitrary tab ordinal. Only APPLY can navigate. APPLY requires
STORE_NON_QUEST and authorization for every non-quest backpack item.
Start APPLY at the controller or keyboard hideout HUD near the stash, or
the open keyboard stash, or the controller stash with the side bag visible.
For the latter require memory side geometry and missing left-panel identity
supplied by five control patches, send Escape once and require a newer HUD.
Use ensure-keyboard-ui and open-stash before planning. Never dispatch keyboard cell coordinates on a
controller panel. Unsupported surfaces stop before transfer.

Supply a reviewed affinity profile for this stash including global enable,
auto-navigation and per-category destinations. Bind exceptions by exact
metadata key and optional rarity. Multiple enabled destinations stay in the direct batch, marked tab 0.
Only the game resolves the actual destination. Rebind the selected tab after
automatic navigation before selecting a preferred or overflow page.
Only at this batch boundary, observe up to six strictly newer personal stash
frames and emit SETTLING with each observed tab. Require two consecutive
matching supported tab/layout pairs for the predicted last destination.
If the actual destination differs or was ambiguous, require three matching
pairs and at least four observations. Loading resets stability. Identity,
page count and freshness failures stop immediately. Never replay input.
Bind the next selection to the latest observed tab and frame time.
Never infer settings from tab names, contents or a badge. History masks
are optional row-major occupancy forecasts for ordered NORMAL/QUAD overflow
pages. Without a mask read the visible candidate in memory before use.
Unknown cells are unavailable. Reserve a full rectangle even for a stack
since merging is not guaranteed. No capacity claim for affinity destinations.
Report noSpace separately and retain those items with quest items even
when other items can move. Continue to fit smaller items.
The game owns placement and may redirect unresolved items.

Read visible bag items by memory. If details are unavailable only a verified
60-cell empty 6×6 patch result can establish emptiness. Never reconstruct
identity from pixels. Plan before transfer. Deposit confirmed affinities
first, then infer preferences from complete standard-page history. Require at
least five family members and either two thirds of that page or four fifths
of that family across reviewed pages. Prefer a matching stack candidate,
then a page already used, then greater family count. Record evidence.
Reservations are shared with overflow. A matching stack is not proof of
merge capacity, so reserve space conservatively. A full preferred page returns the
item to overflow. Switch once per group using existing navigation.
Emit PENDING before each single Ctrl-click, SENT on release. Park and read
the final bag once for exact equality to retained quest and no-space items. BAG_VERIFIED
only proves removal, never the destination or stack merge. On failure keep
event history, report the difference, stop and never replay. No copy, drag,
trade, settings changes or per-item verification.
