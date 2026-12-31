# Read one native world label band or Ange dialogue
No input. At 2560×1440 keyboard HUD, scan STASH from (688,148) and
ANGE relative to (1320,536) in bands up to 1008×64 at stride 40. Both cover origins at relative y=0–541 (bands 0–13). Ange also covers y=−80…−1 with bands 14 and 15. Both searches stay bounded
and use at most 64,512 pixels per full band. Keep both margins inside
the band. Stash centres span native x=724–1660 and y=159–700.
Ange centres span native x=1356–2292 and y=467–1088.
Match both glyphs, horizontal and vertical profiles and isolated margins.
For a weak Ange anchor row, pool eight 6×6 regions across the first six rows under the same total error budget before testing the full profiles.
For ANGE the anchor stroke proposes the nominal origin and its two
one-pixel neighbours. A neighbouring alignment also requires ink in
both outer columns of the 48×23 box. Apply the same complete profiles
and 11-column clear margins to each alignment. Reject multiple hits.
STASH uses only its nominal origin. The route still requires a unique
centre across bands and verifies that centre again before interacting.
DIALOGUE verifies Ange and two ordered menu options together. A missing
sign gives matched=false. Multiple matches fail. Never click from a single band.

STASH_SCAN and ANGE_SCAN return candidate bands only. Sample strips at
4+20i relative to the search origin, i=0–12 for part 0 and 13–27 for
part 1. ANGE adds i=−3…−1 to part 0 and i=−4 to part 1, at most 16 strips per call. The route checks dialogue separately before input.
Each possible 23-row label contains a complete four-row strip. The
maximum lit count between isolated margins must cover the corresponding
four profile rows minus the full 55-pixel error budget. Keep all bands
sharing a possible origin, including overlapping boundaries. No position
or click authority comes from a strip.

DIALOGUE_NEAR searches native (1696,1060,140,60) for the Manage Shop
stroke in isolation. DIALOGUE band 0 covers (1656,984,352,124) and
band 1 continues upward at (1656,860,352,124). The disjoint anchor
rows span y=860–1107 and yield menu centres y=868–1115. Each band
has an independent pixel budget. The route uses both for the HUD
overlay guard and the menu, including when the first band matches. Reject clipped horizontal strokes. Any row of the expanded band can
hold the stroke, including the first and last. The second frame covers
full text above and below the anchor band. For one or two anchors,
validate all candidates in a single new frame. Require the Ange name,
exchange and Manage Shop text profiles together in that order at the
measured offsets. Portrait pixels are not sampled.
Padded windows accommodate one pixel of vertical variation. Only a unique
verified candidate returns a centre. More than two anchors exceed the
bounded comparison budget and return AMBIGUOUS. No OCR or image assets.
