# Open personal stash or Ange shop
Start on idle keyboard HUD at 2560×1440 in the hideout with exclusive
input, empty hand and visible labels. STASH and SHOP check keyboard HUD before scanning. Use two native
strip batches across 14 overlapping stash or 16 Ange bands. The panel reader supplies no world label positions, so use the native label detector only for that missing location. Before scanning, check HUD title, orb and both inventory rails. Scanning
is read-only. Repeat these checks and require merchant overlay exclusion
and full dialogue exclusion immediately before final label verification. Emit CANDIDATES with band indices and elapsedMs.
Run full native profile checks on every possible band for the isolated
personal stash or Ange glyphs. A scan failure is terminal. Merge only
identical positions. Require one target and unchanged position on a new
frame after a second HUD check. For either world label emit HOVER_PENDING at the
planned native pixel, move once and require exact cursor readback.
Wait 120 ms and require the full sign again on a newer cursor-free
resident frame, with the same PID, band and centre. HOVER_VERIFIED
means the sign stayed in place after landing, not that the game
acknowledged hover. Bound each final measurement to 1500 ms through
dispatch. INTERACT_PENDING uses the measured centre. INTERACT_SENT
records the acknowledged reference click mapped to its native pixel,
which may differ by one from the centre. Neither event proves arrival.
The Manage Shop menu command is unchanged.
Click the label once and allow the game
to approach. Never click guessed ground. For SHOP verify the NPC name
and two dialogue entries together twice before clicking Manage Shop once.
Require keyboard stash and measured selection or a keyboard inventory rail with a single
selected Ange shop page. SHOP and MANAGE report selected=1, tabCount=1
as an ordinal and count regardless of the page name or colour. No input retries, alternate target or cleanup on ambiguity.

HUD_PROBE records the bound CONTEXT timestamp, panel, inputMode, state
and life summary before the ENTRY and GUARD decisions. Compare the GUARD
sample with the following DIALOGUE_SCAN under the same invocation ID.
They have distinct frame timestamps. A failed guard cannot authorize input.

CHECK_HUD only observes CONTEXT once then both DIALOGUE bands. The dialogue timestamp marks completion of the pair.
Return context (stage CHECK) and dialogue with separate timestamps.
Completion means observations were recorded, even on UNKNOWN or a visible
overlay. No world search, input, selected tab or OPEN event. Never reuse
a diagnostic result as permission for SHOP or STASH.

MANAGE starts at an existing Ange dialogue with keyboard HUD and an empty
hand. Skip all world labels and walking. For SHOP and MANAGE, search the usual
DIALOGUE band first, then the adjacent upper band. These two full bands
replace the near-only shortcut. Record each DIALOGUE_SCAN rectangle,
timestamp, count, reason and point. Reject ambiguity in either band or
a verified triple in both. Require the three captions together in one
frame. Repeat both bands before one Manage Shop click, measuring the
winning band last and requiring the same band and centre. MANAGE makes one search pass.
Only SHOP may wait for dialogue appearance. No input after any failure.

Elapsed milliseconds from route entry distinguish initial HUD, CANDIDATES,
LOCATED, GUARDED, final verification and OPEN. Return the observed stash
layout or NONE for shop routes. Park once after the stash click. Observe
at 300 ms then up to seven more times at 400 ms while on HUD or in the
split-frame transition described below.
Search for dialogue after 200 ms then at 450 ms intervals at most seven
more times. After Manage check the shop every 250 ms up to three times
only while UNKNOWN. A conflicting state or stale frame stops the route.

After the single stash interaction and single park, emit STASH_PROBE for
each fresh observation with attempt, panel, inputMode, selected, tabCount,
titleAt (title frame), capturedAt (last frame), route elapsedMs and
afterClickMs since click return, including parking. Only when titleAt is
strictly earlier than capturedAt can the inventory rails have appeared
after the title read. Allow up to two such INVENTORY or UNKNOWN observations
in the existing eight attempts, at most one INVENTORY. Reobserve only.
Same-frame conflicts, CHARACTER, repeated inventory, controller input,
stale evidence and child errors stop the route. Require a new keyboard
STASH observation with a valid measured selection before OPEN.

Both HUD samples and the final shop check use merchant-state CONTEXT
for one frame per sample. Keep the guard and separate dialogue exclusion
immediately before label confirmation. Require SHOP with keyboard inventory
on the same frame. Stash opening retains observe-ui and split-frame handling.
Never import a HUD assertion across a route or sequence step.

After Manage, SHOP_PROBE records every CONTEXT attempt, including
state, panel, inputMode and the same frame's life.shopPanel, shopHeader
and shopReason. MERCHANT_ROUTE_NO_SHOP includes the last evidence.
Only UNKNOWN permits another observation, at most three in total.
The check never repeats a click. Require SHOP, INVENTORY and KEYBOARD
together even when the panel and selected page are both recognised.

Both routes use the same CONTEXT HUD evidence as closing. LAYOUT,
FLASK_FRAME and SKILL_FRAME identify a conflicting layout or obscured
fixed border. GUARD still checks both dialogue bands before interaction.

With visibleContent=true, observe the requested deck via surfaceOnly
after interaction before reading navigation controls. Hidden may consume
only the existing observation budget. No label, click or key is replayed.
Visibility never establishes HUD safety, tab order or input mode.
