# Withdraw uncut or named support gems from the selected personal gem tab

Use at a safe town or hideout on the Traditional Chinese Steam client with
the keyboard HUD at 2560×1440, default scale. Require an empty cursor, no
overlay or pressed controls, and exclusive input and clipboard access. Open
the personal gem tab sorted by level at the top with no filters.
Use [paged withdrawals](#paged-withdrawals) for scrolling or continuation
rows. Without scope the single-view path permits up to seven fully visible
rows with one group spanning two rows. Pin the tab list. Leave the pointer on
the stash footer. Read the selected tab index, used count and current PID.

Pass mode PREVIEW or APPLY, expectedProcessId, tabIndex (one-based),
expectedCount (used count), modifier (CTRL or the explicit WIN_AS_CTRL
mapping), method and a list of gems. Each uncut entry identifies one SKILL,
SUPPORT or SPIRIT gem by kind and level. Repeat entries for duplicates.
Request 1–12 gems, leaving at least one gem on the tab. PREVIEW scans and
copies without clicking. APPLY requires explicit permission and repeats all
checks. Both overwrite the shared clipboard.

## Choose one method

- QUICK uses one guarded Ctrl + left click per item. Supply kind and level
  only. PREVIEW cannot predict the game's placement and omits both target
  fields. APPLY finds exactly one newly occupied cell across the 60 inventory
  cells and copies its header to verify the actual destination.
- POSITIONED requires inventoryRow (1–5, top to bottom) and inventoryColumn
  (1–12, left to right) on every item. Reserve all cells before pickup. Reject
  duplicates or occupied targets. Pick once, require a bright held icon and
  matching green placement previews surrounding a fresh vacancy check, then
  place once via poe2/place-held-gem. No swaps or alternate destinations.
- For existing callers only, omitting method and all destination fields
  reserves empty bottom-row cells from left to right and uses POSITIONED.
  No route switches on error.

Example gem lists for the two methods follow.

```json
{"method":"QUICK","gems":[{"kind":"SUPPORT","level":1}]}
```

```json
{"method":"POSITIONED","gems":[{"kind":"SUPPORT","level":1,"inventoryRow":2,"inventoryColumn":8}]}
```

## Single-view verification and interruption

1. Verify the selected page and inventory. Run a fresh ITEMS scan. Require
   complete occupancy and matching count, class, rarity and full localised
   level names. Reserve distinct sources and check capacity. PREVIEW returns
   PLANNED with unchanged counts.
2. Process sources bottom right first to tolerate closing gaps or removal of
   an empty level group. Bind the scan's optional gemContinuationRow to each
   new grid. Verify every native centre, including the 64-pixel continuation
   and the 107-pixel increments between groups. Recheck both grids and tab, then copy the exact
   source again. Reject stale or changed evidence before the single transfer.
3. Require exactly one new inventory cell, an identical destination header
   and one fewer gem in the selected group. Allow compaction across that
   group's row boundary, including collapse from 13 to 12, only when the
   resulting row geometry and the entire grid agree. Verify the other cells, selected
   tab and final board. Report VERIFIED and observed positions in request
   order only after all checks. The caller independently checks the footer,
   inventory and released controls.

Use resident WGC and fresh foreground copy projections. Progress events
exclude clipboard contents and pixels. Stop on unknown evidence, lost
foreground, inconsistent deltas, cancellation, input error or a 180 second
deadline. Only ordinary hovers register failure parking. The host releases
injected controls. No retries or compensating clicks. A failed placement
can leave an item on the cursor. Completed transfers remain in place.
Inspect the last event, cursor and both panels before any further action.
Never replay ambiguous clicks. No deposits, cutting, trading, currency,
tab changes, scrolling or filtering.

## Paged withdrawals

For any 2–500 occupied gems across up to 64 measured rows set scope to
PAGED and include tabCount and an explicit method. This path requires
a readable footer and starts at the top. The original single-view contract
and its 180 second limit remain available when scope is absent.

A PAGED request can include `{"kind":"CUT_SUPPORT","name":"元素武裝 II"}`
without level. Use a Traditional Chinese name followed by one space and
I, II or III. Each entry reserves one interchangeable copy by full header.
QUICK and POSITIONED must both verify the exact class 輔助寶石, rarity 寶石
and name including tier at the source and destination. Never infer quality
or select by a stored coordinate.

PREVIEW reserves capacity and calls locate-gems SEARCH without item clicks.
APPLY requires WITHDRAW_GEMS_ONLY, the exact preview groups as expectedGroups
and verifiedAt as reviewedAt. The Harness re-fetches the completed preview,
binds the exact requests, method, modifier, PID, pinned page and Rule
generation and rejects previews older than ten minutes. Require newer frames.
Re-locate all remaining requests before every pickup, then check the
backpack, tab, visible centre and header again. Only use the measured
window click for QUICK or measured gem-pick and place-held-gem for POSITIONED.
After one click sequence require destination identity, the exact backpack
delta, a one-count footer decrement and a complete AUDIT matching every
group count after compaction or group removal. Return to top before
ITEM_VERIFIED. Stop at the first failure, cancellation or 30 minute bound.
Use durable ITEM_VERIFIED events for partial successes. PICK or QUICK_CLICK
without ITEM_VERIFIED is pending inspection. Never replay a click or batch.

## Backpack evidence

QUICK must discover the actual destination. POSITIONED and automatic
bottom-row reservations must also exclude swaps and extra changes.
With the cursor stationary, poe2/settled-backpack can recheck transient
UNKNOWN cells twice at 120 ms intervals. All known cells must stay fixed.
Require all 60 cells resolved in one sweep before using the result.
No item input is repeated.
