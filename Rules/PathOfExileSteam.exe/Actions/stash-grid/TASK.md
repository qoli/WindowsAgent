# Observe a stash layout or half of a quad page

Internal resident WGC sweep. Require the 2560x1440 Steam keyboard HUD and
a clear stash heading. The parent owns the normal or quad tab type. Verify
the fixed grid boundary on those pages, the seven socket frames on currency
tabs or the twelve gem slots at the top of a gem tab. GEMS_VISIBLE measures
up to seven visual rows. Level groups start 107 pixels apart. After a full
row, allow one continuation at +64 pixels on the page. Require its own
divider signature, reject competing rails, and report the one-based
gemContinuationRow when present. Subsequent groups start 107 pixels
below the preceding visual row. Stop at a missing row. The caller checks
the footer for coverage. The default scan never scrolls.
GEMS_FIRST_ROW retains its single-row contract. Reject a missing first row.
Read the title and all candidate rows in one resident WGC frame. Use at
most 14 strips of 784 × 4 native pixels for visible gems or 13 strips of
848 × 4 for other layouts. Validate the ordered batch and reject a missing, malformed
or reordered strip. Return the single shared UTC timestamp in times and
the native slot centres. Do not return any pixels.

Only on GEMS_VISIBLE, the snapshot can supply the pinned panel's measured
gemViewport as one to eleven row centres. Require 64 or 107 px steps
within one pixel, a matching 60–61 px vertical divider band (all 61
pixels at a clipping boundary) and at least nine
horizontal divider hits per row. Require two full bands at x=231,423,615
or three across all sampled dividers (up to nine rows add x=103,487).
If that fails, require at least one exact band and two independent
unclipped bands with a weak leading bevel. Each must have a dark line
at offset -31, a lit line at -30 with less than half the red contrast
of each of the next two lines, a solid body from -29 through +30 and
dark lines at +31 and +32. Report these extra matches as bevelX.
Never shift a centre or combine partial
bands. Report row, centre, horizontal hits, matching and sampled x
coordinates on failure. Read the heading, rows, vertical witnesses
and x=832..835 scrollbar in one frame. Measure the thumb across its two
rightmost columns together to account for the bevel. Discard at most one
isolated pixel outside the body, in just one column and separated by
at least one dark row. At distances within the 17-row decoration allowance,
require eight consecutive rows from one fixed adjacent pair at the body
endpoint. Check x=834/835 first. If the bevel interrupts it, require all
eight at x=833/834 and a dark x=833 from the isolated pixel through the
gap. Never mix pairs between rows or extend the measured thumb with x=833.
Keep the original checks on both ends, interior gaps and thumb height. Never trim a two-column mark, consecutive rows
or both ends. Require the original solid ends, height and gap limits. Return viewport-local positions,
gemScroll (TOP, MIDDLE, BOTTOM or OTHER) and the observed thumb bounds
when known. An absent or inconsistent thumb never authorizes scrolling.
The caller must verify the selection and reconcile the overlap and thumb
travel before assigning logical positions. No row is extrapolated below
the clipping region. Standalone scans and transfers retain the default
visible-row contract above.

In fixed currency slots, sample the bright count glyph against the dim
empty illustration. In free slots use the dark neutral empty texture versus
coloured backgrounds and lit icons. Ambiguity is UNKNOWN. Both halves of a
quad use separate frames. This does not establish tab name, item identity
or quantities.

For normal and quad pages the caller must first confirm the page type via
poe2/snapshot-panel. Derive every centre from the calibrated 840-pixel
square divided into 12 or 24 equal cells. Normal starts at (58,203) and
quad at (40,186). The bottom half starts on row 13. Interior dividers
may be entirely covered by wide equipment. At each strip require the
fixed right edge at x=862 and dark gutter at x=863 together on at least
three scanlines, regardless of the player's tab colour. An absent
boundary identifies the part and row in STASH_GRID. The parent rejects stale frames. Keep ambiguous centres for independent item inspection.

Only an explicit profiles request on NORMAL, QUAD_TOP or QUAD_BOTTOM
adds feature extraction for stash-plan. Reuse the row strips. On a part
with occupied cells, sample native centre columns in batches of at most
16 strips of width 2 and height at most 840 (normal) or 420 (quad). Check the
same foreground, PID, resolution, native mapping, encoding and strictly
newer UTC time for each batch. Bound the entire observation to three
calls and 64,256 pixels. Report extra batch timestamps in profileTimes.
Empty or entirely ambiguous parts need no column frames. Emit one
feature code per slot in profiles, leaving the occupancy cells unchanged.
Pack the 15 horizontal and 15 vertical foreground tests into the low
30 bits in reading order, then ten two-bit colour samples in the high
20 bits. EMPTY is -1. An entirely ambiguous part without OCCUPIED cells
uses -2 for unresolved slots. On mixed parts retain the visual features of
UNKNOWN slots for tentative grouping. Never promote their occupancy for
coverage. The parent must independently measure rectangles touching them.

On a NORMAL page, count the span from first to last nonempty slot of
each column, including UNKNOWN and internal holes. When the spans fit
in 36 cells across at most eight columns, restrict vertical reads to those
spans and also sample three off-centre lines. Four lines per column,
each two pixels wide, use at most 36 × 70 × 4 × 2 pixels, the same
20,160-pixel allowance as twelve full-height centre columns. Report
details as a row-major list of 48-bit silhouette and brightness pairs,
with empty lists at EMPTY slots. Other pages retain the centre profile
only. A failed batch is terminal. Never change sampling on a failure.

Optional compact=true applies only to NORMAL and QUAD_TOP/BOTTOM without
profiles. Return the measured strip time, layout, ordered native column
centres xs, row centres ys and 12 rows of states in row-major order.
E, O and U mean EMPTY, OCCUPIED and UNKNOWN. The heading, boundaries,
geometry, native samples and slot classifier are identical to cells.
The layout fixes the first row. No inference about item shapes.
