# Withdraw a personal stash batch and leave the stash open

One interruptible stream, foreground Steam PID and reviewed Rule generation.
Require the approved selection, empty hand, exclusive keyboard control,
clipboard overwrite, Traditional Chinese 2560×1440 hideout HUD with the
personal stash label visible or the keyboard stash already open. Keep
the pinned list stable, filters clear and panels unobstructed.

Use WITHDRAW_TO_BACKPACK_ONLY, the configured modifier and 1–12 whole
objects total. Each entry adds one-based tabIndex to a stash-withdraw
selector (itemName and quantity with optional fingerprint, or row, column,
width, height and fingerprint with optional itemName). Also accept the
stash-sale nested origin form with name, quantity 1 and fingerprint.
Optional tabCount pins the reviewed list. NORMAL and QUAD only.

Open or reuse once. Preflight each distinct page in first occurrence order,
resolve named requests once per page, reject ambiguous matches, overlaps,
stale identity or insufficient space before transferring. On revisiting a
page verify the selected tab, layout, source grid and cumulative backpack
before any transfer. Each page retains its original 300 s withdrawal budget
including intervening pages. Each click requires a new guarded source
and copy. Require the exact source removal, backpack rectangle, new
destination fingerprint and stable boards with the selected tab open.

Observe action.poe2.stash-withdraw events. processed and VERIFIED are
page-local. QUICK_CLICK is intent only. ITEM_VERIFIED adds the destination.
batch.transferIndex, itemIndex and unitIndex are one-based execution,
input and quantity indices. Only COMPLETED with VERIFIED and matching
receipts for all units proves the batch. On cancellation or failure keep
verified progress, treat unmatched intent as uncertain and inspect fresh
evidence before any new plan. No replay, sale, close or rollback.

Regenerate from Tools/stash_sale/batch.star and stash-withdraw via
Tools/stash_sale/build.py. Check both generated streams with --check.
