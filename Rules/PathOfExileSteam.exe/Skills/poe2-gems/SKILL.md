---
name: poe2-gems
description: Locate uncut skill, spirit or support gems by level across scrolling PoE2 stash rows, audit occupancy or preview and confirm withdrawals.
---

# Find or withdraw uncut gems

Follow [live operations](../../AGENTS.md#live-operations) and the
[Harness envelope](../../Tools/README.md#verify-or-transfer-items).
Require a safe town or hideout, default Traditional Chinese keyboard UI,
released controls, empty cursor, permission for exclusive input, scrolling
and clipboard overwrite. Pin the unfiltered personal gem tab sorted by
level at the top. Read its index, tab count and occupied footer count.
Use the configured modifier. Stop on interference or changed evidence.

Run `harness.sh gems` once per authorized step. For SEARCH use inputs like

```json
{"tabIndex":8,"tabCount":10,"expectedCount":85,"modifier":"WIN_AS_CTRL","gems":[{"kind":"SKILL","level":14},{"kind":"SUPPORT","level":2}]}
```

- [SEARCH](../../Actions/locate-gems/TASK.md) matches distinct fresh copies
  across continuations, then returns to the top. FOCUS leaves the first
  match visible. Neither moves items. Report unread copies separately.
  Locations alone grant no permission to click. AUDIT takes only tabIndex,
  tabCount and expectedCount, checks group counts and returns to the top
  even from a scrolled view. It cannot establish destination identity.
- [PREVIEW](../../Actions/withdraw-gems/TASK.md) adds method QUICK for
  automatic placement or POSITIONED with inventoryRow and inventoryColumn
  per gem. Use SKILL, SUPPORT or SPIRIT and level 1–20. Leave at least
  one gem on the page. Require PLANNED and show the exact order, method,
  destinations if reserved, count, tab and invocation ID. No item clicks.
- Only after explicit approval send APPLY with just previewInvocationId,
  confirmation `WITHDRAW_GEMS_ONLY` and the identical ordered gems list.
  Use a new capture. The Harness re-fetches a preview up to ten minutes old.
  Require VERIFIED, every requested item verified and the expected final
  count. Each removal rechecks the header, bag delta, destination, footer
  and compacted groups before the next search.
- On interruption report verified entries and any pending PICK or QUICK_CLICK.
  Stop. Never repeat an uncertain pickup, placement or batch. Preserve the
  invocation ID and inspect the actual cursor, source and destination.
  [Held placement](../../Actions/place-held-gem/TASK.md) requires separate
  authorization, proven pickup, reserved empty destination and no prior
  placement attempt. Never cut or consume a gem through this workflow.
