---
name: poe2-merchant
description: List approved stash items one at a time or as a temporary sequence in Ange’s merchant shop, list a single backpack item, read an existing listing or close the shop in Path of Exile 2 Steam.
---

# Ange merchant listings

For offline advice use supplied evidence only. Market research and NPC
sales have separate Skills. Never infer a quote, approval or destination.
Use Python 3 and the [Harness](../../Tools/README.md#one-merchant-listing)
from the executable workspace. Keep receipts and single-use reservations
in private storage. Closing requires Pillow.

## Price

Use a whole-item integer from 1 to 9999 and the exact currency code.
1C means `{"amount":1,"currency":"chaos"}`, 150E means
`{"amount":150,"currency":"exalted"}` and 2D means
`{"amount":2,"currency":"divine"}`. Never convert between them.
The editor may switch currency once. If the option is absent, ambiguous
or outside the visible menu, stop. Every entered prefix must verify.
Only 1–3 exalted has live acceptance so far. Treat other quotes as
pending supervised acceptance. Never use a real listing as an unapproved test.

## From stash to verified HUD

Use [merchant-sell](../../Tools/README.md#list-from-the-stash) when the
player approved each exact source and whole-item price. Resolve each
item from a current [stash snapshot](../poe2-snapshot/SKILL.md) to its
tab index, tab count, layout, origin, dimensions and fingerprint. Stop
on ambiguity, protected items or missing consent. Confirm supported
rarity and category before withdrawal. Begin on idle keyboard HUD with
empty backpack, empty hand, no overlays, visible personal stash label
in the hideout and exclusive input. Require a fresh matched native capture
and installed catalog on the same generation. Keep tab 6 and filters clear.

Use one merchant-sell request with the approved ordered item and price
pairs. The Harness invokes poe2/merchant-sell once for one item or creates
one temporary Action Sequence for 2–20 items. No external loop. Each
step finds the personal stash, verifies empty bag, withdraws one exact
item, closes the stash, locates Ange, opens Manage Shop, audits, chooses
the first verified vacancy, lists, reads back identity and
price, checks empty bag and closes to HUD. The player authorizes automatic
vacancy selection within shop 6. No sale or proceeds are inferred.
The single stream uses the withdrawal baseline to prove all 60 cells
empty and runs APPLY directly after its own audit and vacancy check.
APPLY still verifies the live source fingerprint and footprint. Do not
issue an additional PREVIEW. Check child EMPTY_VERIFIED and CANDIDATES
and parent elapsedMs when diagnosing a stall.

On any interruption inspect the private journal and remote events before
any new input. Keep completed listings and the last attempted step
distinct. Never replay the batch. A LISTED phase survives a failed close.
If withdrawal succeeded but placement failed the item may be in the bag
or held. Use fresh evidence and obtain approval for a new plan. Do not
substitute a new capture merely to clear the reservation.

If the item was withdrawn and Ange’s dialogue is already visible, use
[MANAGE](../../Tools/README.md#enter-an-open-ange-dialogue) once with
fresh evidence and approval. Require shop 6, then audit the backpack
anew. Never restart the withdrawal or batch.

## Already in the shop

1. Require fresh matched Steam foreground, installed Action catalog and
   generation, 2560×1440 Traditional Chinese keyboard UI, tab 6 of the
   already open shop, clear filter, empty cursor and exclusive input.
2. Use the [backpack audit](../poe2-items/SKILL.md). Require COMPLETE,
   exactly one rare item, no unresolved cells and all other slots empty.
   Stop if anything else is present. Never move extra items implicitly.
3. Bind the audit invocation, exact fingerprint, inventory origin and
   dimensions, empty destination and player-approved whole-item quote.
   For 1×1 accept only rare rings, amulets and jewels (戒指, 項鍊, 珠寶).
   Supported sizes are 1×1, 2×2 and 2×3 at the approved price.
4. Run `Tools/harness.sh merchant-list` with PREVIEW. It moves the pointer
   and replaces the clipboard. Review PLANNED. With explicit approval,
   fresh capture and unchanged plan use APPLY once. This picks, places,
   enters a price and confirms. Require empty bag, same-frame icon match,
   correct currency and amount and fresh post-listing clipboard content.
   Match every field and section. Require one appended section with exactly
   `備註: ~b/o N C` or `Note: ~b/o N C` for the approved amount N and currency C.
   This changes the fingerprint. Never substitute tooltip text or glyphs.
   Ignore item name and base OCR. Only LISTED verifies the offer.
5. On failure freeze. Never replay. Only the [documented pre-key handoff](../../Tools/README.md#existing-price-editor-after-a-proven-pre-key-failure)
   allows CONFIRM_EDITOR once in the unchanged editor after approval.
   A historical LIST_OCR_ITEM requires a full PLACE_PENDING chain without
   DIGIT_PENDING. Recheck the empty backpack and current dialog.
6. To [read a listing](../../Tools/README.md#read-an-existing-merchant-listing)
   use ui with poe2/merchant-review. It moves the pointer and copies once.
   Report OBSERVED with identity and original `note`. Readback preserves
   ~price and ~b/o with the original currency token. Keep decimal, ratio
   and large integer strings exact. Readback can exceed editor limits. No sale inference.
7. To [close the idle shop](../../Tools/README.md#close-the-merchant-shop)
   use ui with poe2/close-merchant. Require the clear parked cursor.
   This can click once and dismiss a verified remaining backpack. Require HUD.
