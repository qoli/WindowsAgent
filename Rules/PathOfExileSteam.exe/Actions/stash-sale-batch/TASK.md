# Sell successive backpack loads to Doryani

One interruptible invocation executes 1–8 rounds of 1–12 explicitly
authorized whole objects. Start at the Traditional Chinese keyboard HUD
in a safe hideout near the personal stash and Doryani, with pinned list,
empty pointer, released controls, default bindings, 2560×1440, exclusive
input and permission to overwrite the clipboard. Require the Steam PID,
CTRL or WIN_AS_CTRL and SELL_SELECTED_FOR_GOLD. Never run for advice.

Each items array element is a backpack load. Each entry requires tabIndex,
exact itemName, quantity 1, fingerprint and origin (one-based row, column,
width, height). Use only personal NORMAL or QUAD pages. Before any child
call, reject overlapping cells on a tab across all rounds, invalid names
and origins outside the largest supported grid. Predict first-fit capacity
on a fresh 12×5 grid for every round in first-seen tab order, preserving
order within a tab. This conservative estimate can reject some packings.
The real page size, available backpack cells, fingerprints and dimensions
are verified again during each round. No assumed destination is sold.

Use the shared stash-sale stages to open the stash, preflight all pages
of this round, withdraw, close, open the shop, audit, sell by DIRECT
without price or balance OCR, then close and verify HUD. Require a newer
stash observation than the preceding verified HUD before withdrawing again.
Never proceed on stale evidence, failed verification, cancellation or error.

action.poe2.stash-sale emits stage, roundIndex and completed within that
round. QUICK_CLICK, ITEM_VERIFIED, SALE_PENDING and SOLD carry one-based
batch.roundIndex, saleIndex in execution order, itemIndex within the input
round, unitIndex 1 and source coordinates. Delivery adds backpack coordinates.
SOLD means the exact removal was verified in the shop. VERIFIED ends one
round at HUD. Successful rounds are returned in order as rounds with each
round's sold receipts and the final verifiedAt on the outer result.

Failure may leave transferred or sold items. Retain durable pending and SOLD
events even if closing fails. Reconcile the current state independently.
Never replay a click, round or invocation. No automated rollback.
Regenerate from Tools/stash_sale/build.py, workflow.star and multisale.star.
