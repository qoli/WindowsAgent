# Measure shop or price field

Native resident WGC. Check the active shop and tab 6 and every requested cell, or the height-specific price field. Weak evidence yields UNKNOWN. No inputs.

PAGE reads only the title, earnings caption, active shop and selected
tab 6 in one frame. SHOP as a PAGE result proves page identity only.
It never establishes cell occupancy or vacancy.

SHOP also requires the native dark-stroke projections of the merchant
title and read-only earnings caption, active shop colour and selected
tab glyph in the same frame as the target cells. Any mismatch is UNKNOWN.

EDITOR checks the selected dimmed tab glyph, spatial correlation of the
icon at the requested target with the modal preview and the price field
in one native batch. Exclude the cursor area. For three-row items compare the upper and lower
bands outside the central socket row at the same correlation threshold. Reject weak or uniform
icons. For a 2×2 icon with a dark central core and bright socket rim,
exclude the central 32-pixel radius and require correlation at least 0.90
on the remaining 91 patches. Decide the mask from the target alone before
comparison. A failed comparison is terminal. FIELD alone cannot authorize an input.
NUMBER checks the same tab and icons with an enabled button and one
through four contiguous 13-pixel glyph cells. Reject missing cells,
selected text or extra ink except the terminal caret. LEN1–LEN4 only
establish length. The exact value requires an independent EDITOR reading.

FIELD and EDITOR recognize one unselected decimal glyph with an enabled
button. For 0 and 4–9 compare all ten native stroke histograms over the
13×19 cell. Require top and bottom strokes, error at most 14 and a lead
of at least 12 over every alternative. Keep the dedicated 1–3 stroke
checks. Allow a blinking terminal caret. Reject extra digits. ZERO is an
observation only and does not authorize a zero price.

EDITOR distinguishes a selected digit (FOCUSED), a visible empty caret
(CARET) and a fully dark field beside the disabled grey button (BLANK).
BLANK authorizes observation only. Every sample must match tab and icons.

A 2×2 rectangle needs full occupancy in at least three cells including
the origin. A single remaining quadrant must have positive ICON evidence
(coloured and bright samples, red or blue background and low darkness).
Neither UNKNOWN nor EMPTY can complete it. No change to free space checks.

For a 2×3 occupied rectangle, only the middle row may use socket-obscured
icon evidence. Each such cell needs at least 40 samples of one dominant background colour
(red or blue, counted separately), colour contrast, brightness
and low darkness. All four outer cells must pass full occupancy. No change
to EMPTY. A partial rectangle remains UNKNOWN.

CLOSE reads both titles, close glyph, life label, tab and parked footer.
SHOP requires unobstructed trim and separate cursor evidence from the
caller. INVENTORY and HUD require the exposed left life label and must
agree with observe-ui before use.

EDITOR_BAG checks all 60 dimmed slots in one frame. Only the dark grooves,
neutral colour and lit texture together prove EMPTY. Anything else is UNKNOWN.

Height 1 selects a one-cell rectangle and the short editor. Match its
inset icon at the two UI scales excluding the cursor. Match THREE by
its full curved glyph with both open bowls. Reject partial or extra ink.

ROW checks header and 12 cells in one frame. Return positive EMPTY or
OCCUPIED evidence per cell, otherwise UNKNOWN. No placement authority.

QUICK_EDITOR and QUICK_NUMBER read the dimmed tab 6 and the same native
field and button at the supplied item height. The item stays in the bag
during pricing. Neither a destination nor its icon exists at this stage.
These observations provide no evidence about free slots or listing success.
