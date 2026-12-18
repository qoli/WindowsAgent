# Open personal stash or Ange shop
Start on idle keyboard HUD at 2560×1440 in the hideout with exclusive
input, empty hand and visible labels. STASH and SHOP check keyboard HUD before scanning. Use two native
strip batches across nine overlapping stash bands or fourteen Ange bands. Before scanning, check HUD title, orb and both inventory rails. Scanning
is read-only. Repeat these checks and require merchant overlay exclusion
and full dialogue exclusion immediately before final label verification. Emit CANDIDATES with band indices and elapsedMs.
Run full native profile checks on every possible band for the isolated
personal stash or Ange glyphs. A scan failure is terminal. Merge only
identical positions. Require one target and unchanged position on a new
frame after a second HUD check. Click the label once and allow the game
to approach. Never click guessed ground. For SHOP verify the NPC name
and two dialogue entries together twice before clicking Manage Shop once.
Require keyboard stash and measured selection or Ange shop tab 6 and
keyboard inventory rail. The shop label 6 identifies the sole supported
page. No input retries, alternate target or cleanup on ambiguity.

MANAGE starts at an existing Ange dialogue with keyboard HUD and an empty
hand. Skip all world labels and walking. For SHOP and MANAGE, inspect
DIALOGUE_NEAR first. Only an incomplete or ambiguous domain match or edge
permits DIALOGUE expansion. Record each DIALOGUE_SCAN rectangle, count,
reason and point. Require unique same-frame proof twice at the same
location before one Manage Shop click. MANAGE makes one search pass.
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
