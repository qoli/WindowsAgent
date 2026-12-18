# Read one native world label band or Ange dialogue
No input. At 2560×1440 keyboard HUD, scan STASH in nine 768×84 bands
at stride 60 from (688,148). Scan ANGE in fourteen bands up to 1008×64 at
stride 40 from (1320,536). Both cover label origins at relative y=0–541
and use at most 64,512 pixels per full band. Keep both margins inside
the band. Ange centres span native x=1356–2292 and y=547–1088.
Match both glyphs, horizontal and vertical profiles and isolated margins.
DIALOGUE verifies Ange and two ordered menu options together. A missing
sign gives matched=false. Multiple matches fail. Never click from a single band.

STASH_SCAN and ANGE_SCAN return candidate bands only. Sample strips at
4+20i relative to the search origin, i=0–12 for part 0 and 13–27 for
part 1. The route checks dialogue separately before scanning.
Each possible 23-row label contains a complete four-row strip. The
maximum lit count between isolated margins must cover the corresponding
four profile rows minus the full 55-pixel error budget. Keep all bands
sharing a possible origin, including overlapping boundaries. No position
or click authority comes from a strip.

DIALOGUE_NEAR searches native (1696,1060,140,60) for the Manage Shop
stroke. DIALOGUE expands on all sides to (1656,980,280,148) and is also
the HUD overlay guard. Reject clipped candidates. For one or two anchors,
validate all candidates together on a new batch using relative portrait
colour and contrast, Ange name and the ordered exchange and shop labels.
Padded windows accommodate one pixel of vertical variation. Only a unique
verified candidate returns a centre. More than two anchors exceed the
bounded comparison budget and return AMBIGUOUS. No OCR or image assets.
