---
name: poe2-items
description: Organize a backpack into the personal stash, inspect a PoE2 stash tab, withdraw or return items, audit backpack contents, or sell selected items to Doryani for gold in one or multiple trips.
---

# Item operations

Read the [decision record](references/decisions.md) before choosing items
or starting a transfer. Reconcile interrupted batches against fresh evidence.
Record verified outcomes and any pending clicks before ending the task.

The supervising model chooses items and evaluates their worth. Use supplied
evidence offline for advice. For saved item descriptions and coverage
follow [snapshot](../poe2-snapshot/SKILL.md). For live operations use the Python 3
[Harness](../../Tools/README.md#verify-or-transfer-items) and follow
[foreground and input checks](../../AGENTS.md#live-operations). Use a fresh
capture per call. Check for exclusive control, an empty cursor and keyboard UI
from live evidence. Stop on interference. Never repeat a pending click.

The player's operation request covers necessary panel changes, exclusive
input, pointer movement and clipboard overwrites. Proceed without asking for
readiness, a checklist approval or confirmation between batches. When the
player delegates selection, choose items within the stated scope. A request
to sell to Doryani covers withdrawal and sale at the offered price unless
the player sets conditions. Respect exclusions and any request to preview.
Supply the required Action `confirmation` values internally. After an
interruption reconcile the evidence below and continue only verified
outstanding work within the same request, without asking again.

## Organize a backpack into the personal stash

Use one `poe2/stash-organize` stream for a request to store every non-quest
item. No value, rarity or name exclusion is implied. Never issue this for
a partial selection. It uses the live bag and needs no clipboard permission.
Start APPLY at the hideout HUD near the stash or at an open personal stash
with exclusive control, released buttons, empty cursor and no other modal.
The controller side view is closed once and reopened in keyboard mode.
If that transition is uncertain stop. PLAN requires an open keyboard stash
and does not navigate or deposit.

From the checkout root run
`Rules/PathOfExileSteam.exe/Tools/harness.sh stash-organize < request.json`.
Pass the fresh capture object in `capture`, the absolute private profile
path in `profile` and `mode` PLAN or APPLY. Only for an authorized deposit
use APPLY with `confirmation` STORE_NON_QUEST. Never retry a pending or
interrupted batch. SENT means only a released gesture. BAG_VERIFIED
confirms the final retained backpack, not the destination or stack size.

The profile has `settings` (absolute private settings path), `modifier`
(CTRL or WIN_AS_CTRL), ordered `pages` such as
`[{"tab":1,"layout":"QUAD"},{"tab":2,"layout":"NORMAL"}]` and optional
`history` (absolute personal visible stash JSON). Supply history to PLAN
for pages other than the current one. The Action derives PREFERRED destinations from
family concentration on complete history pages. Check evidence.count,
pageItems, total and sameKey. A single incidental base is insufficient.
Full preferred pages fall through to other eligible pages then overflow.
Multiple enabled targets use tab 0 for game routing. Report noSpace separately.
Those items must remain in the final bag. Predictions reserve full rectangles
even if stacks could merge. The game can redirect items on Ctrl-click.

Collect once with `harness.sh stash-organize collect < reviewed.json`.
Use a new absolute `output` outside the repo. Supply `settings` containing
`enabled`, `autoNavigate`, `tabs` (one array of active category IDs per
tab in order, including empty arrays) and `matches` (reviewed exceptions
such as `{"metadataKey":"Currency/CurrencyWeaponQuality","rarity":"ANY","category":"Currency"}`).
Alternatively supply `observations` with `global` pointing to the open options
capture JSON, `tabCount`, `matches` and `pages`. Each page needs the reviewed
capture JSON path in `capture`, its 1-based `tab`, native first checkbox
centre `x`, `y` and `grid` ALL for a full 14-option sheet or a single
category ID for a dedicated sheet. Include a full sheet and every owner.
Use only visible matched settings captures. Right-clicking the sidebar changes
tab order. Use only the upper tab name to inspect settings. Bright ticks
mark the owner, dim ticks indicate another tab. Recollect after changes.
No settings are mutated. Do not infer ownership from a tab name or contents.


## Batch withdrawal to backpack

For withdrawal alone, first identify the authorized targets. Reuse reviewed
evidence. If needed, obtain only the missing page or item evidence through
[Item calls](#item-calls) or [snapshot evidence](../poe2-snapshot/references/evidence.md).
Stop if the intended selection remains ambiguous.

For one or more whole stash items in a standalone transfer to the backpack, use
[stash-withdraw-batch](../../Actions/stash-withdraw-batch/TASK.md).
Submit one request through `Tools/harness.sh items` with mode BATCH.
Start on hideout HUD near the visible personal stash or with the keyboard
stash already open. Require a current matched capture and installed catalog,
clear filters, pinned tabs and the configured modifier. Resolve tabIndex
from the visible list. Include tabCount when known. Do not open, select
or close pages separately. This invocation never prompts per item, sells or operates a shop.

For a current VISIBLE_CONTENT personal stash, use the memory batch.
Supply the absolute local stash.json path and the exact top-left
coordinates of authorized items on COMPLETE process-memory NORMAL or
QUAD pages. The snapshot identifies the selection only. Require the same
game PID, fresh matched capture and current installed Rule. Each transfer
uses the live item record and dimensions. A partial overall scan may
supply complete pages. Do not mix names, fingerprints or quantities into
these selectors. No clipboard, per-item verification or automatic fallback
to copying. Reject stackable or ambiguous selections. Use 1–12 items.

Example inputs for two memory selections

```json
{"modifier":"WIN_AS_CTRL","confirmation":"WITHDRAW_TO_BACKPACK_ONLY","stash":"/absolute/path/to/stash.json","items":[{"tabIndex":1,"row":3,"column":4},{"tabIndex":2,"row":1,"column":1}]}
```

For explicit legacy clipboard selections only, example inputs for two pages

```json
{"modifier":"WIN_AS_CTRL","confirmation":"WITHDRAW_TO_BACKPACK_ONLY","tabCount":18,"items":[{"tabIndex":2,"itemName":"宿敵 利眼","quantity":1},{"tabIndex":3,"row":12,"column":1,"width":2,"height":1,"fingerprint":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}]}
```

Replace the example values with reviewed evidence. Use 1–12 objects total
on NORMAL or QUAD tabs. A single entry is valid. Names require quantity
and may include a fingerprint. Prefer the exact origin form above to skip
page-wide copying. An optional name must match too. The nested origin
format from stash-sale also works with quantity 1, name and fingerprint.
Never use a sale confirmation to withdraw.

The PC preflights all pages and capacity, then transfers in first-seen
page order. Within each page preserve input order. Only COMPLETED with
VERIFIED, panel STASH and one matching receipt per unit proves completion.
Leave the last page open. Read batch.itemIndex and batch.unitIndex as
one-based input and quantity positions, transferIndex as execution order.

### Interrupted withdrawal batches

Stop and preserve the original selection, error, invocation ID, Rule
version and cursors. Match `progress.verified` to the original itemIndex
and unitIndex. ITEM_VERIFIED confirms that unit's transfer to the
recorded backpack destination. It does not prove the whole batch.
Several QUICK_CLICK events can precede the first ITEM_VERIFIED. All
shortcuts share one source comparison per page. Memory batches compare
the backpack once at the end of the entire stream. Match source=process-memory
receipts by original item index and coordinates. progress.withoutIntent
lists indices with no observed intent, which may reflect missing events.
Clipboard batches compare the backpack once per page.
Keep all `progress.pendingItems` separate from `progress.uncertain`.
The compatibility field `progress.pending` shows the first pending entry.
QUICK_CLICK may have moved an item. Missing events or a lost watch do
not prove that execution stopped or that a unit was never attempted.

Before new input establish the original terminal state and reconcile
the recorded events with fresh source, backpack and cursor evidence.
Verify each target's identity and location. Exclude completed units.
Stop on any unresolved intent, location or execution status. Update the
[decision record](references/decisions.md). Within the same authorization
plan a new BATCH only for verified outstanding, unattempted units. Never
replay a click or the original batch. Never sell from a partial withdrawal.

## Return one backpack item to the stash

For an authorized return to the selected personal NORMAL or QUAD page
without a requested cell, use the public [poe2/return-item](../../Actions/return-item/TASK.md)
stream via the live Action catalog. Use mode QUICK and confirmation
RETURN_ONE_TO_STASH. Provide expectedProcessId, modifier, layout, tabIndex,
tabCount, inventoryRow, inventoryColumn, width, height and the reviewed
fingerprint. Omit row, column and reviewedAt. Require one non-stacking
item without affinity routing, a clear cursor and the matching open page.
One mapped Ctrl-click lets the game choose the destination.

QUICK_PENDING records intent. QUICK_MOVED records the observed rectangle.
Require COMPLETED with VERIFIED and the actual row and column after fresh
destination identity verification. On interruption reconcile both panels
and the original invocation. Never repeat the click or change modes to
recover. Use PREVIEW then authorized APPLY only when the player explicitly
requests a particular destination rectangle.

## Stash to Doryani

For an authorized stash sale at the offered NPC price, submit
`harness.sh stash-sale` once. Use a [flat list](#authorized-batch) for
one trip even across tabs, or [nested lists](#sell-multiple-backpacks-in-one-stream)
for planned trips. The PC owns navigation, withdrawal, audit, sale
and verified closure per trip. Never withdraw separately for this route.

### Independent Doryani operations

Use separate calls for a quote or conditional sale, or start at step 4
for items already in the backpack. For a stash quote or conditional sale,
verify that the request covers withdrawal before moving anything. Never use the
immediate sale stream for a quote.

1. Resolve the approved stash selection against the pinned tab list.
2. Use [one withdrawal batch](#batch-withdrawal-to-backpack) for the
   transfer stage only. Keep the sale authorization separate. Record each
   VERIFIED destination, dimensions and fingerprint. Never sell from a
   partial or interrupted withdrawal.
3. Use `poe2/close-panel` with panel STASH. Verify HUD.
4. Open [Doryani](../../Actions/vendor-trade/TASK.md) with `poe2/vendor-trade`
   OPEN. Require SHOP. Store the opening invocation ID.
5. Run [backpack-audit](../../Actions/backpack-audit/TASK.md) with
   `harness.sh items`, mode AUDIT and inputs `{"modifier":"WIN_AS_CTRL"}`
   or the configured CTRL binding. Match the five fields from step 2 to
   the fresh audit for stash transfers. For backpack-only items use the
   reviewed backpack identity. Ignore unrelated items. Never infer identity from a name
   or from adjacent occupied cells. Stop on a mismatch.
6. Use `harness.sh vendor` for [vendor-sale](../../Tools/README.md#doryani-and-a-single-approved-gold-sale).
   Use DIRECT for an authorized sale at the NPC price. Verify the fresh item
   fingerprint and stock panel before a single mapped Ctrl+left-click.
   Require SOLD and exact footprint removal with other cells unchanged.
   For several independently approved backpack items call the vendor
   client once with mode DIRECT_BATCH, the two invocation IDs,
   confirmation SELL_SELECTED_FOR_GOLD and items containing 1–12
   distinct audited rectangles with fingerprints. Check the returned
   sold entries in order. Use only the single final backpack comparison
   for DIRECT and DIRECT_BATCH. On mismatch report the cells and stop. Never retry. Use PREVIEW for a price condition.
   A quote alone ends before any sale. Use APPLY only within the approved
   conditions and with a valid quote. Require SOLD and the verified
   backpack and balance changes.
7. After the last verified sale run [vendor-trade](../../Actions/vendor-trade/TASK.md)
   with mode CLOSE. HTTP 202 starts the stream. Wait for COMPLETED with
   verified HUD. A failed close never justifies another sale.
   The older close-vendor alias delegates to the same operation. Never try
   the alias after a failed or uncertain close. If a fresh capture shows
   stock already closed and the unobstructed 多里亞尼 dialogue with 再會,
   use the independent [GOODBYE entry](../poe2-ui/SKILL.md) once only
   when authorized to exit. Never replay the sale or CLOSE. If a farewell
   click may already have been issued, stop and reconcile first.

For withdrawal alone use only
[Batch withdrawal to backpack](#batch-withdrawal-to-backpack).
A request to inspect or transfer does not authorize sale.

## Sell multiple backpacks in one stream

For an authorized multi-trip sale use `Tools/harness.sh stash-sale` once.
Pass one fresh capture from the keyboard hideout HUD near the personal stash.
Use nested `items` to select [stash-sale-batch](../../Actions/stash-sale-batch/TASK.md).
Supply 1–8 arrays in trip order, each with 1–12 whole items. Every item
requires quantity 1, tabIndex, itemName, fingerprint and an exact origin
(row, column, width, height) from a reviewed personal stash. Do not include
`requireFullBag`. The outer request has the same capture, confirmation and
modifier as the single-trip example below. Replace all fixture fields.

```json
{"capture":{},"modifier":"WIN_AS_CTRL","confirmation":"SELL_SELECTED_FOR_GOLD","items":[
  [{"tabIndex":1,"itemName":"Example A","quantity":1,"fingerprint":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","origin":{"row":1,"column":1,"width":2,"height":4}}],
  [{"tabIndex":2,"itemName":"Example B","quantity":1,"fingerprint":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","origin":{"row":2,"column":3,"width":1,"height":3}}]
]}
```

The PC checks all source rectangles for overlap and predicts a 12×5 empty
backpack for each trip before input. Within a trip the first occurrence of
each tab determines tab order. The game chooses actual destinations. The
stream checks capacity against the real backpack and verifies each item.
It closes the shop and verifies HUD before beginning the next trip.
No per-trip prompt, price OCR or Mac-side loop is needed.

Read `output.rounds[].sold` on success. Match `batch.roundIndex` (one-based)
as well as the within-trip indices below. On interruption check
`progress.verifiedRounds` and every unit including the unfinished trip.
Sales before a failed close still count. Never resubmit the nested list.

## Authorized batch

For an explicit instruction to sell the selected items at the offered gold
price, the [client](scripts/stash_sale.py) submits one
[poe2/stash-sale](../../Actions/stash-sale/TASK.md) Streaming Action.
All stages execute on the PC under one PID, Rule generation and
invocation ID. Follow JSON stage events on stderr and the terminal receipt on
stdout. On interruption inspect the last durable event before acting.
Use `harness.sh stash-sale` with a fresh capture and verified pinned tab
indices. For example, after resolving Any 1 to tab 2:

```json
{"capture":{},"modifier":"WIN_AS_CTRL","confirmation":"SELL_SELECTED_FOR_GOLD","items":[{"itemName":"宿敵 利眼","tabIndex":2,"quantity":1}]}
```

Replace the capture placeholder. Use names of 1–80 characters and supply
fingerprint for ambiguous names. For an exact origin the name and fingerprint
must both match. The Harness automatically requests per-unit batch evidence.
The command sells immediately after verification. For a price inquiry or
conditional authorization use the separate calls instead. Completed sales
remain committed on later failure. Never rerun a partially completed batch.

For a single-trip sale that specifically requires a full backpack, set
`requireFullBag` to true on the flat `stash-sale` request only. Supply up to 12 items
from one tab, each with itemName, quantity 1, fingerprint and an origin object with
row, column, width and height. Use reviewed origins and pack in input
order. Require 60 selected cells before withdrawal and a complete audit
matching every target and covering all 60 cells before FULL_BAG and SELL.
A failure can leave items in the backpack. Never replay the stream.

### Interrupted Doryani sale batches

For flat and nested `stash-sale` requests use `progress.units` from the
error report. Each batch object identifies the
original itemIndex, unitIndex within its quantity and saleIndex after tab
grouping. Keep tabIndex and sourceRow/sourceColumn with the observed
inventoryRow/inventoryColumn. Read withdrawal and sale independently.
VERIFIED means the withdrawal was checked. Only SOLD confirms the sale.
Several SALE_PENDING events can precede the first SOLD. One final
backpack comparison covers the whole selection, including DIRECT_BATCH.
On failure report the affected rows and columns with expected and observed
states, retain pending entries and stop. Never repeat the backpack check,
inspect the shop, run OCR, check gold or send more clicks to resolve a
direct sale. Inspect buyback or buy items back only on a separate explicit
player request for that operation. Never act on PENDING or UNKNOWN.

The client retains the invocation ID, Rule generation and cursors. After a
watch failure it can read the original terminal record and history once.
A matching failed or cancelled terminal and complete history allow
NOT_ATTEMPTED for steps with no intent. Without them the remaining steps
stay UNKNOWN. A review of history preserves the original error. For interrupted
withdrawals reconcile the source, destination and cursor before new input. Never retry or sell again because a close failed.

## Item calls

Use the [item client](scripts/poe2_items.py) via `harness.sh items` with a
fresh capture. For ordinary withdrawals always choose [BATCH](#batch-withdrawal-to-backpack),
even for one item on the currently selected page. Reserve WITHDRAW for
an explicit request for the low-level single-page WITHDRAW mode. Never switch
to WITHDRAW after a missing, failed or interrupted BATCH.

For an open NORMAL or QUAD tab, REVIEW takes layout, tabIndex and
modifier and returns copied descriptions
and unresolved cells. Mode WITHDRAW takes inputs like these:

```json
{"layout":"NORMAL","tabIndex":2,"tabCount":18,"modifier":"WIN_AS_CTRL","confirmation":"WITHDRAW_TO_BACKPACK_ONLY","items":[{"itemName":"宿敵 利眼","quantity":1}]}
```

Use one to twelve whole objects. Add a fingerprint to resolve duplicate names
or use the exact row, column, width, height and fingerprint without quantity.
An optional itemName at that origin is an additional required match. Exact origins bypass full-page review. No partial stack splitting.
For a single [CHECK](../../Actions/check-item/TASK.md) provide side STASH or
BACKPACK, tabIndex, tabCount, layout, modifier, row, column and fingerprint.
On interruption preserve ITEM_VERIFIED, QUICK_CLICK and uncertain cell events.
Inspect both panels before further input. Never treat UNKNOWN as free space.

## Withdraw selected Waystones

For an authorized transfer only, begin on the open personal Maps tab in Traditional Chinese keyboard mode. From the repository root run `Rules/PathOfExileSteam.exe/Tools/harness.sh withdraw-waystones < request.json`. The JSON object takes `capture` (fresh native PNG metadata), `snapshot` (private absolute stash.json path) and `maps` (1–24 selected snapshot entries projected to tier, page, row, column and fingerprint). For example, project each chosen item with jq `{tier,page,row,column,fingerprint}`. Keep distinct slots with identical fingerprints. The Harness supplies the tab, count, PID, configured Control mapping and generation. Existing backpack items may remain if occupancy is clear and space suffices.

The stream verifies all origins before transferring in descending tier/page/column/row order. Match VERIFIED events by one-based input index. It leaves the stash open. On any interruption inspect the invocation journal, CLICK_PENDING or CLICK_RELEASED and both inventories. Never replay a request or infer success from a click. Reconcile changed positions before a new plan. This command does not choose, open or use maps.
