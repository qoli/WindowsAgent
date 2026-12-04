# Elite Dangerous stopped-speed glyph

Read the calibrated `x=1100,y=815,w=65,h=50` reference ROI and classify only
the visual topology needed to distinguish ED's slashed zero from an ordinary
single digit. The orange mask is bounded to the speed-number band. Connected
components reject missing and multi-digit evidence. A zero candidate must be
one dense 9-13 by 15-20 pixel glyph whose diagonal stroke divides its interior
into at least two enclosed background regions.

This Action does not report speed and does not use OCR. It returns `ZERO`,
`NOT_ZERO`, or `UNKNOWN`, plus the measured component and topology evidence.
The composite `ship-speed` Action uses this state-specific evidence for
`STOPPED` and constrained OCR for non-zero values. A qualified multi-digit OCR
observation conflicts with rather than being silently overridden by `ZERO`.

The orange mask keeps red intensity at least 190 to isolate the bright glyph
strokes from HUD bloom. Live stopped evidence produced a 20–22-pixel-wide
connected halo at the retired 140 threshold, outside the digit geometry, while
the same glyph core was 11x16 with two enclosed holes at 190. The geometry,
minimum ink area, and total hole-area gates remain unchanged.

The two largest enclosed holes must each contain at least four pixels and
their centroids must form the rising-slash layout: the lower hole is at least
0.5 reference pixels to the right and three pixels below the upper hole.
This distinguishes the slashed zero from a figure eight after removing bloom.
Component evidence includes both hole geometries and their separation. Missing,
dim, plain-zero, non-diagonal, or multi-digit evidence cannot establish ZERO.
