# Withdraw uncut gems from the selected personal gem tab

Use at a safe town or hideout on the Traditional Chinese Steam client with
the keyboard HUD at 2560×1440, default scale. Require an empty cursor, no
overlay or pressed controls, and exclusive input and clipboard access. Open
the personal gem tab sorted by level at the top with no filters and up to
seven fully visible rows. One group may occupy two rows. Pin the tab list. Leave the pointer on
the stash footer. Read the selected tab index, used count and current PID.

Pass mode PREVIEW or APPLY, expectedProcessId, tabIndex (one-based),
expectedCount (used count), modifier (CTRL or the explicit WIN_AS_CTRL
mapping), method and a list of gems. Each entry identifies one SKILL,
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

## Verification and interruption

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
