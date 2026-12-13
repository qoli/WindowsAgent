# Observe a stash layout or half of a quad page

Internal resident WGC sweep. Require the 2560x1440 Steam keyboard HUD and
a clear stash heading. Validate the requested geometry using recurring
column edges for normal and quad tabs, the seven socket frames on currency
tabs or the twelve gem slots at the top of a gem tab. GEMS_VISIBLE measures
up to seven consecutive single-row groups at 107-pixel intervals. Stop at the
first missing group. This does not establish coverage of wrapped or scrolled
groups. GEMS_FIRST_ROW retains its single-row contract. Reject a missing
layout signature. Each bounded strip must have the same PID, native RGB24
packing and correct mapped coordinates. At most 13 strips of 848 x 4 pixels.
Report per-strip UTC times and native slot centres, never pixels.

In fixed currency slots, sample the bright count glyph against the dim
empty illustration. In free slots use the dark neutral empty texture versus
coloured backgrounds and lit icons. Ambiguity is UNKNOWN. A sweep is not
atomic. This does not establish tab name, item identity or quantities.

For normal and quad grids, require a green step beside the shadow on at
least three scanlines per divider. A two-cell-wide item can obscure either
set of alternating rails. Require at least 15 visible dividers on every
quad row. Count the final right rail only when the same three scanlines
also show the black separator and orange tab rim at the native grid
boundary. This outer edge contributes to the row total only. In each
half, confirm seven internal shared dividers and eight intermediate
dividers, which may be on different rows. Normal rows require at least seven
shared dividers and at most five intermediate dividers. Reject an unverified
grid before any hover.
