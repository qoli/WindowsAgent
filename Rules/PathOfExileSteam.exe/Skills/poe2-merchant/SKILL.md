---
name: poe2-merchant
description: List stash items one at a time or as a temporary sequence in Ange’s merchant shop, list a single backpack item, read an existing listing or close the shop in Path of Exile 2 Steam.
---

# Ange merchant listings

For offline advice use supplied evidence only. Market research and NPC
sales have separate Skills. A live listing request covers the batch, transfers, exclusive input,
submission and, only for clipboard orders, clipboard use. When delegated, select suitable items and
set prices from the available evidence within the player's constraints.
Do not ask for separate readiness, item, price, batch or submission
confirmation. Check control availability directly and stop on interference.
Advice, price checks and offline tests do not initiate live listings.
Harness confirmation fields are programmatic constants.
Use Python 3 and the [stash listing Harness](../../Tools/README.md#list-from-the-stash)
from the executable workspace. Keep receipts and single-use reservations
in private storage. Closing requires Pillow.

SHOP and MANAGE must report selected=1 and tabCount=1. These are the
position and count of the sole selected page. Its name and colour may
change. Stop on ambiguity. Manual placement and review still require
the verified orange page labelled 6.

QUICK accepts measured rectangles one or two cells wide and one to four
cells high. For clipboard orders use the full fresh Ctrl+C fingerprint and exact origin and
dimensions. Class, rarity, name and the presence or number of base lines
do not determine eligibility. An empty first section is valid. Stop on
an existing trade note, uncertain identity or a conflicting footprint.

For a verified withdrawal with the item still in the bag, use
[QUICK continuation](../../Tools/README.md#continue-from-one-audited-item-in-the-open-shop).
Require the single-page shop, COMPLETE soleItem with no unresolved cells, exact dimensions
and fingerprint, then a fresh capture. Submit once. Require SUBMITTED,
empty backpack and return to shop. Do not choose a target, replay the
withdrawal or place the item manually during QUICK continuation.

## Price

Use a whole-item integer from 1 to 9999 and the exact currency code.
1C means `{"amount":1,"currency":"chaos"}`, 150E means
`{"amount":150,"currency":"exalted"}` and 2D means
`{"amount":2,"currency":"divine"}`. Never convert between them.
The editor may switch currency once. If the option is absent, ambiguous
or outside the visible menu, stop. Every entered prefix must verify.
Keep each resolved price fixed throughout the operation.

## F9 task selection

The original controller dialogue showing 安潔 and 管理商店 selects the
authorized listing task even after dismissal. Follow the [UI handoff](../poe2-ui/SKILL.md#f9-from-anges-controller-dialogue)
for one initial close, fresh HUD evidence and keyboard mode. This uses
existing controls. No controller listing flow or deployment is needed.
For inspection, enter via SHOP and verify the shop before reading listings.
Missing data before entry never authorizes another Escape. Stop on a
different NPC, pending input or player interference. Keep the original
price and item authorization boundaries.

## From stash to verified HUD

Start merchant-sell directly from idle keyboard HUD. Never pre-open the
shop with SHOP or MANAGE for this sequence. Each step opens its own
shop after withdrawal and returns to HUD after submission.

For one listing, pass just the reviewed item at its page and the price.
Use an absolute private stash.json path and one-based top-left coordinates.
The example uses synthetic coordinates and a price of one divine.

```sh
jq -n --arg stash "$STASH" '{item:{stash:$stash,tabIndex:4,row:2,column:3},price:{amount:1,currency:"divine"}}' |
  Tools/harness.sh merchant-sell
```

For VISIBLE_CONTENT use the same command with a COMPLETE personal NORMAL
or QUAD memory page from the same PID and Rule generation. Do not provide
a fingerprint. The Harness derives memoryIdentity from the exact origin.
Bind the metadata key, base, dimensions and every decoded field at the
reviewed origin. No specific rarity, name, explicit modifier or roll is
required. Equal records at distinct origins are separate items. Require
only the selected origin to disappear and exactly one matching rectangle
to appear in the backpack. Stop on unknown identification for a modifier
record, potential stack merging, overlap or ambiguous delivery. Keep the
approved price and currency.
The Action rechecks delivery and bag contents without Ctrl+C, uses the
existing QUICK shortcut and restores the original backpack. Stop on missing
identity, conflicting evidence or uncertain input. Never retry or switch
to a clipboard order. A visible snapshot alone grants no listing authority.

For a clipboard snapshot, optionally pin item.fingerprint. Only a unique resolved origin in a personal
NORMAL or QUAD page qualifies. A PARTIAL page may have unrelated gaps.
The Harness reads the dimensions and fingerprint, uses the configured
copy modifier, takes a fresh native capture, checks the same PID and
current catalog, and sets preserveBag=true. The old snapshot supplies
item evidence only. Never repeat an attempted submission. A new capture
alone cannot reuse this source and page timestamp. Check the receipt
and use the appropriate continuation after interruption.


Use [merchant-sell](../../Tools/README.md#list-from-the-stash) for stash listings. Resolve each
item from a current [stash snapshot](../poe2-snapshot/SKILL.md) to its
tab index, tab count, layout, origin, dimensions and either memoryIdentity or fingerprint. Stop
on ambiguity, protected items or unresolved prices. Begin on idle keyboard HUD with
empty hand, no overlays, visible personal stash label
in the hideout and exclusive input. Require a fresh matched native capture
and installed catalog on the same generation. Keep the selected page visible and filters clear.

For the legacy listings array with an existing backpack, set top-level `"preserveBag":true` on the
`Tools/harness.sh merchant-sell` request beside capture, modifier,
confirmation and listings. Omit it to require an empty backpack.
Never supply a grid yourself. Every step measures a fresh 60-cell
baseline, checks space and accepts just one newly occupied rectangle.
Require COMPLETE audit, exactly one matching fingerprint at the delivered
origin and dimensions, and unchanged occupancy elsewhere. A duplicate
fingerprint, UNKNOWN baseline, missing evidence or changed grid stops
the run. Leave other items in place. For an interrupted preserveBag listing, never repeat the batch or withdrawal.
Only after VERIFIED withdrawal, WITHDRAWN and STASH_CLOSED followed by a
failed merchant-route before APPLY_PENDING, use the
[verified delivery continuation](../../Tools/README.md#verified-delivery-continuation).
Confirm the single-page shop open, no editor, empty hand and unchanged original items.
Get a new COMPLETE backpack-audit and then a fresh native capture.
Use Tools/harness.sh merchant-list QUICK with failedSequenceId (parent
invocation) or failedSellId (single), auditInvocationId, exact delivered
item, original price and confirmation QUICK_LIST_AT_PRICE inside inputs.
No caller-supplied grid or soleItem override. Require the verified baseline
restored and shop open after SUBMITTED. Stop on ambiguity or lost receipt.
Never resubmit with another audit.

If a sequence reached APPLY_PENDING and opened the editor, stop the batch.
Only with unchanged exclusive control, the same editor, no digit intent
and a fresh same-PID capture, use [open QUICK editor](../../Tools/README.md#open-quick-editor)
once. Pass failedSequenceId, the delivered item and original price from
QUICK_CLICK_PENDING, and CONFIRM_QUICK_EDITOR under inputs in QUICK mode.
The parent supplies the inline audit. Do not supply auditInvocationId,
withdraw or Ctrl-click again. Verify SUBMITTED and restored bag occupancy.
The shop stays open. Do not replay the sequence.

If standalone QUICK already opened the price editor and stopped before
typing, **never repeat QUICK placement**. Only on continuous exclusive
control and an unchanged focused editor, follow
[open QUICK editor](../../Tools/README.md#open-quick-editor).
Reuse the original merchant-list request including any failedSequenceId
or failedSellId, original audit, item and price. Replace capture with a
fresh matched capture, add inputs.failedInvocationId (the failed QUICK)
and change inputs.confirmation to CONFIRM_QUICK_EDITOR. Keep mode QUICK.
Do not obtain another audit through the modal. Require original delivery,
pre-key history, target icon, baseline, focus, currency and amount.
Never use that typing branch after any digit intent. If the entire
amount is already entered, use only the explicit
[filled editor continuation](../../Tools/README.md#filled-quick-editor).
Keep the original failedInvocationId for the initial QUICK. If a
pre-key continuation subsequently typed the amount, also supply its
filledInvocationId. Set confirmation to CONFIRM_FILLED_QUICK_EDITOR.
Require exact complete digit history and live native digits. No digit
is sent. Change currency only if necessary and recheck the quote.
Stop on partial typing, any menu or confirm intent, ambiguity or lost
receipt. Verify SUBMITTED, the single-page shop and restored baseline.

Use one merchant-sell request with the planned ordered item and price
pairs. The Harness invokes poe2/merchant-sell once for one item or creates
one temporary Action Sequence for 2–20 items. No external loop. Each
step finds the personal stash, checks the bag, withdraws one exact
item, closes the stash, opens Ange’s shop and audits the backpack.
QUICK rechecks source dimensions and fingerprint, then Ctrl-clicks once.
The item stays in the backpack while the price window is open. Verify
the planned amount and currency before confirming once. The game
chooses the slot. Require the shop page again, the original backpack occupancy and a
verified close to HUD. Expect bag RESTORED in preserve mode or EMPTY for the empty-bag policy. SUBMITTED reports submission only. No destination,
post-listing price or sale is inferred. Do not issue an extra PREVIEW.
On any interruption inspect the private journal and remote events before
any new input. Keep completed submissions and the last attempted step
distinct. Never replay the batch. A SUBMITTED phase survives a failed close.
If withdrawal succeeded but placement failed the item may be in the bag
or held. Use fresh evidence to plan only remaining unattempted work within scope. Do not
substitute a new capture merely to clear the reservation.

If the item was withdrawn and Ange’s dialogue is already visible, use
[MANAGE](../../Tools/README.md#enter-an-open-ange-dialogue) once with
fresh evidence within the same request. Require the single-page shop, then audit the backpack
anew. Never restart the withdrawal or batch.

## Manual placement in the open shop

1. Require fresh matched Steam foreground, installed Action catalog and
   generation, 2560×1440 Traditional Chinese keyboard UI, tab 6 of the
   already open shop, clear filter, empty cursor and exclusive input.
2. Use the [backpack audit](../poe2-items/SKILL.md). Require COMPLETE,
   soleItem=true, one matching item and no unresolved cells.
   Use the audit’s verified occupancy. A raw UNKNOWN may be covered only
   by the guarded footprint and fresh fingerprint. Require explicit EMPTY
   elsewhere, at the shop destination before placement and in all backpack
   cells after pickup.
   Stop if anything else is present. Never move extra items implicitly.
3. Bind the audit invocation, exact fingerprint, inventory origin and
   dimensions, empty destination and planned whole-item quote.
   Supported sizes are 1×1, 2×2 and 2×3 at the planned price.
4. Run `Tools/harness.sh merchant-list` with PREVIEW. It moves the pointer
   and replaces the clipboard. Review PLANNED. With a fresh capture and unchanged plan use APPLY once. This picks, places,
   enters a price and confirms. Require empty bag, same-frame icon match,
   correct currency and amount and fresh post-listing clipboard content.
   Match every field and section. Require one appended section with exactly
   `備註: ~b/o N C` or `Note: ~b/o N C` for the planned amount N and currency C.
   This changes the fingerprint. Never substitute tooltip text or glyphs.
   Ignore item name and base OCR. Only LISTED verifies the offer.
5. On failure freeze. Never replay. Only the [documented pre-key handoff](../../Tools/README.md#existing-price-editor-after-a-proven-pre-key-failure)
   allows CONFIRM_EDITOR once in the unchanged editor within the original scope.
   A historical LIST_OCR_ITEM requires a full PLACE_PENDING chain without
   DIGIT_PENDING. Recheck the empty backpack and current dialog.
6. To [read a listing](../../Tools/README.md#read-an-existing-merchant-listing)
   use ui with poe2/merchant-review. Supply a known cell on tab 6 and
   the copy modifier. No size is needed. It verifies the page before and
   after moving to the specified cell and copying once. Cell colours do
   not establish identity or price.
   Report OBSERVED with identity and original `note`. Readback preserves
   ~price and ~b/o with the original currency token. Keep decimal, ratio
   and large integer strings exact. Readback can exceed editor limits. No sale inference.

## Close the idle shop independently

On the sole selected page, with the editor closed, an empty hand and
the cursor parked at (2170,1170), obtain a fresh cursor-inclusive capture.
To [close the idle shop](../../Tools/README.md#close-the-merchant-shop)
use ui with poe2/close-merchant. Require the clear parked cursor.
This can click once and dismiss a verified remaining backpack. Require HUD.
