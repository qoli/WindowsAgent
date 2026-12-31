# Measure shop or price field

Native resident WGC. Check the active shop and page and every requested cell, or the height-specific price field. Weak evidence yields UNKNOWN. No inputs.

PAGE, SHOP, ROW, QUICK_PAGE, CONTEXT and CLOSE share two same-frame gates.
First detect the merchant panel from fixed patches at the active copper
tab, the dark gap, the light neighbouring tab edge, the gold frame over
dark trim, the red close button glyph and the overall two-part title
contrast. The earnings text is outside the sampled patches. No OCR.

Align the close glyph within one horizontal pixel and use the same offset
for the inventory title and footer. QUICK_PAGE, CONTEXT and CLOSE require
one centered captioned tab with a raised base. Sample two full-width
strips at y=180 and 208. Reject extra spans, absent selection, obscured
ink or inconsistent side lighting. This proves a sole selected page,
without assigning its text or colour. QUICK pricing requires the same
geometry under modal dimming.

Manual PAGE, ROW and SHOP require the orange selected tab and the open arc, clear counters
and lower bowl of 6. If the bright area exceeds the normal glyph budget,
measure a bounded brightness shift from both sides of the digit and the
neighbouring tab. Require the same 30–68 pixel core, all stroke anchors,
no ink in forbidden regions and every extra pixel touching the core.
PAGE proves selected page only. ROW and SHOP inspect cells only after
that check. A different page cannot authorize an operation.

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

CLOSE adds the inventory title, life label and parked footer. A brighter
footer must show a coherent shift in all 48 exposed patches consistent
with the header calibration. A local obstruction fails.
SHOP requires unobstructed trim and separate cursor evidence from the
caller. INVENTORY and HUD require the exposed left life label and must
agree with observe-ui before use.

CLOSE and CONTEXT use the same single frame (55,312 native pixels).
For HUD or standalone inventory require the keyboard orb, matching
panel/rail state, independent flask and skill bar double rims and the
life caption. Select a brightness cutoff by total ink area within
155–195 and check both full projections for structure and occlusion.
Allow a single horizontal offset of zero or one pixel either way for
the entire caption. Retain all ink in the outer bins and report unaligned
core counts. Row checks and both projection error limits stay fixed.
Scattered weaker terrain is diagnostic only. Reject flooded backgrounds.
The shop branch retains the independent header, selected page, inventory
and clear-footer checks. Dialogue detection is separate.

EDITOR_BAG checks all 60 dimmed slots in one frame. Only the dark grooves,
neutral colour and lit texture together prove EMPTY. Anything else is UNKNOWN.

Height 1 selects a one-cell rectangle and the short editor. Match its
inset icon at the two UI scales excluding the cursor. Match THREE by
its full curved glyph with both open bowls. Reject partial or extra ink.

ROW checks header and 12 cells in one frame. Return positive EMPTY or
OCCUPIED evidence per cell, otherwise UNKNOWN. No placement authority.

QUICK_EDITOR and QUICK_NUMBER read the sole dimmed page and the same native
field and button at the supplied item height. The item stays in the bag
during pricing. Neither a destination nor its icon exists at this stage.
These observations provide no evidence about free slots or listing success.

CONTEXT adds the panel and inputMode to the existing CLOSE verdict in
one native frame. Read title, orb and both inventory rails alongside all
merchant regions including both tray strips. Use the snapshot-panel and inventory-grid
classifiers generated by Tools/stash_sale/build.py. Preserve independent
verdicts. CONTEXT includes life.columns and life.reason (MATCH,
FRINGE_MATCH or the first failed check), inventoryTitle, shopPanel (panel geometry), shopHeader (also sole page selection)
and shopReason (first failed check or OK).
If bright-edge validation runs it also reports core columns, row counts
and fringe size from that same frame. No raw pixels are returned.
Require agreement at the caller. No item cells are inspected.

All QUICK fields use the same native left frame edge to align the entire
60-pixel field. Require one vertical rail at x=978 ±1, before examining
the caret or digits. Never select an alignment by matching a price.
Four-row binding compares the upper and lower bands around the preview
centre with the delivered rectangle at the same icon scale and threshold
as three-row binding. The bag mask is checked separately.
QUICK_EDITOR, QUICK_NUMBER and both QUICK_BIND modes for height 4 require the observed editorY in reference pixels. Collect a native 64-pixel band centered on the rounded row. Require two full-width input edges 44 pixels apart (at least 56 of 60 lit), then align the 32-pixel glyph window eight pixels below the top edge. Require the same dimmed tab, button and field evidence.

For all QUICK heights, QUICK_NUMBER returns digits only after checking contiguous length and independently recognizing every native 13-pixel glyph in the same frame. Compare the full exact prefix. OCR checks the currency and button only on this path. No alternate decoder on failure.

For all heights and digit positions, score both native zero stroke profiles together as a single digit before ranking distinct digits. The same maximum error and runner-up margin apply.

QUICK_BIND checks a previously delivered backpack icon against the
modal preview in the same frame as the dimmed page and field. QUICK_BAG
checks every dimmed cell against the expected mask before continuation.
The manual EDITOR path retains its dimmed orange 6 check.
Neither mode uses the displayed gear name.

Judge the button by relative colour across four zones and label-to-bevel
contrast. Require a coherent neutral disabled or gold enabled frame.
QUICK_NUMBER and QUICK_BIND_NUMBER return exact native digits (1–4)
after validating every glyph and the full field. The latter additionally
binds the editor icon to the delivered bag rectangle.

QUICK_BIND and QUICK_BIND_NUMBER use the measured width and height. For one-column sources, confine horizontal icon samples to the centre cell even on multi-row items. Editor continuation requires the calibrated icon geometry for heights 1–3.

QUICK_CONTROLS follows a memory-confirmed shop. Check active versus
dimmed controls with paired 6×6 patches at three heights. At least two
pairs need 24 votes per side. Keep the unique tray and modal guards.
