# Enter or leave Doryani's shop

Exclusive keyboard control, empty cursor, Traditional Chinese 2560×1440 in
the hideout. OPEN accepts the HUD near Doryani or his visible dialogue.
CHECK only verifies the named dialogue and trade option. CLOSE requires stock
or buyback. No buying, selling, blind clicks, key fallback or click retries.

Use poe2/locate-text for HUD nameplate and dialogue. Require two distinct
fresh frames with unique confident text and stable centres. Match 多里亞尼
and the requested option in the same crop. Only the requested option is
required. Compare their reading order and broad allowed click regions.
Require a native nameplate centre within x=848–1360 and y=147–283.
Click the actual OCR centre converted to reference units. No glyph anchor
or inferred option position. Missing observations can settle for six reads.
Evaluate every match before treating the dialogue as absent. AMBIGUOUS
takes precedence over UNCERTAIN. Either stops without another click.
A partial MISSING result can settle but cannot prove absence or authorize
a nameplate click. Only all MISSING with no detected dialogue allows that
branch. Reject duplicates, uncertain identity, movement, stale or wrong foreground
and invalid geometry. Verify keyboard inventory and stock on opening.
The stock tab, inventory and non-text close icon retain native panel checks.
On close verify HUD, no dialogue and visible NPC label. A failed final
check cannot undo an earlier click. Inspect the current state before acting.

This Action owns opening, checking and closing the shop. CLOSE is the
canonical exit. The older poe2/close-vendor entry delegates to it. An
optional after timestamp requires the first observation to follow the
previous operation before any click. The first title and last rail of
each UI observation must both belong to the pinned PID and advance.

LABEL, TRADE, CLOSE and GOODBYE are intentions based on the indicated
frame. Only VERIFIED reports the observed postcondition. No event reports
a gold balance or price. Neither amount is measured by this Action.
