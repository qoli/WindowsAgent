# Observe one vendor surface

One native resident WGC read on the Traditional Chinese 2560×1440 Steam client.
Require the current process and a clear default keyboard view. PANEL checks
fixed stroke samples for the Doryani dialogue and its trade and goodbye
options, or the shop and inventory titles plus active stock or buyback tab.
SHOP identifies a layout shared by vendors, not a name. DIALOGUE identifies
Doryani. LABEL searches the central hideout strip (1024,136,384,160) for one
isolated 多里亞尼 nameplate near the stash. ANCHOR checks all three glyph signatures at the same unique translation
within eight pixels of a PP-OCR title centre. It returns the verified trade
centre. LABEL returns the nameplate centre.
UNKNOWN covers missing, covered, moved or ambiguous visual evidence. A label
can remain visible during dialogue. Never treat it alone as proof of HUD.
QUOTE additionally verifies the gold stack to the left of a detected price in the same SHOP frame. It never reads or clicks the item.

Allow each option to round by at most one native pixel per axis relative
to the title. Reject multiple matching offsets for either option or more
than one valid title translation. Return the measured trade centre including
both offsets. Keep all stroke thresholds and the OCR title search unchanged.

For PANEL and QUOTE, require a unique shared translation of the shop title,
close button and backpack title within one native pixel on each axis.
Use the original stroke and background thresholds in the same frame.
Reject inconsistent or ambiguous shifts. The tab edge retains its own
horizontal alignment check and follows the measured vertical shift.

At y=362 plus that vertical shift require one continuous active edge in x=384..1287. Stock is
66–69 pixels wide and shifts left about 46 pixels per buyback tab.
Buyback is 77–81 pixels wide. Require grid alignment, both titles and the
close control. Reject fragmented, multiple or unsupported edges.
