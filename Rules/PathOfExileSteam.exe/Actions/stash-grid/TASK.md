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
the footer for coverage. Scrolling and more wraps are outside this scope.
GEMS_FIRST_ROW retains its single-row contract. Reject a missing first row.
Read the title and all candidate rows in one resident WGC frame. Use at
most 14 strips of 784 × 4 native pixels for visible gems or 13 strips of
848 × 4 for other layouts. Validate the ordered batch and reject a missing, malformed
or reordered strip. Return the single shared UTC timestamp in times and
the native slot centres. Do not return any pixels.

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
