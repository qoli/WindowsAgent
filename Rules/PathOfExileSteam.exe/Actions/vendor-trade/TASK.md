# Enter or leave Doryani's shop

Exclusive keyboard control, empty cursor, Traditional Chinese 2560×1440 in
the hideout. OPEN accepts the HUD near Doryani or his visible dialogue.
CHECK only verifies the named dialogue and trade option. CLOSE requires stock
or buyback. No buying, selling, blind clicks, key fallback or click retries.

Use poe2/locate-text for HUD nameplate and dialogue. Require two distinct
fresh frames with unique confident text and stable centres. Match 多里亞尼
and the requested option in the same crop. Only the requested option is
required. Compare their reading order and broad allowed click regions.
For OPEN require a native nameplate centre within x=848–1360 and y=64–328.
The maximum y follows the last unclipped bottom (334) minus half the
minimum text height (12). Keep the full-box and two-frame checks.
Click the actual OCR centre converted to reference units. No glyph anchor
or inferred option position. Missing observations can settle for six reads.
Evaluate every match before treating the dialogue as absent. AMBIGUOUS
takes precedence over UNCERTAIN. Either stops without another click.
A partial MISSING result can settle but cannot prove absence or authorize
a nameplate click. Only all MISSING with no detected dialogue allows that
branch. Reject duplicates, uncertain identity, movement, stale or wrong foreground
and invalid geometry. Verify keyboard inventory and stock on opening.
The stock tab, inventory and non-text close icon retain native panel checks.
On close verify HUD, no dialogue and a unique, complete NPC name in
NAMEPLATES. This final read authorizes no click and does not use the
opening click envelope. A missing, uncertain or ambiguous name cannot pass. A failed final
check cannot undo an earlier click. Inspect the current state before acting.

This Action owns opening, checking and closing the shop. CLOSE is the
canonical exit. The older poe2/close-vendor entry delegates to it. An
optional after timestamp requires the first observation to follow the
previous operation before any click. The first title and last rail of
each UI observation must both belong to the pinned PID and advance.

LABEL, TRADE, CLOSE and GOODBYE are intentions based on the indicated
frame. Only VERIFIED reports the observed postcondition. No event reports
a gold balance or price. Neither amount is measured by this Action.

GOODBYE starts at a visible Doryani dialogue on keyboard HUD with no
inventory or shop. Native UNKNOWN alone cannot authorize input. Require
a renewed keyboard HUD and non-shop check before the second of
two fresh stable, unique OCR pairs for 多里亞尼 and 再會. Click only the
measured farewell once. As in CLOSE verify HUD, dialogue absence and
the NPC nameplate. No shop close, sale, replay or automatic continuation.

Both dialogue choices require a full same-frame title and option with
relative displacement 220–400 right and 190–390 down inside the allowed
regions. TEXT reports the target, region and native box in the order
left, top, right, bottom, centre x, centre y. It is observation only.

Wait 150 ms on the first stock probe and 330 ms on later probes.
Where a fresh HUD and panel observation separate two dialogue OCR
passes they provide the settle time. Keep the 250 ms gap on missing
text and in CHECK. After GOODBYE check at 200 ms and only spend the
remaining two 400 ms intervals on an unchanged dialogue or missing label.
No command is retried.
