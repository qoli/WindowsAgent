# Elite Dangerous request docking range classifier

This pure internal Action accepts one current PP-OCR text-regions result,
extracts exactly one numeric distance from one recognized region with an `m`,
`km`, `Mm`, `ls`, or `Ly` suffix,
normalizes it to metres, and compares the displayed distance with the strict
`distanceMeters < 7500` request-docking Gate.

For the lower-left observation, detection confidence below `0.70`, recognition
confidence below `0.75`, missing or malformed numeric text, an unrecognized
unit, or more than one distance candidate returns `UNKNOWN`. The classifier
reads the entire distance from one current region. A displayed `7.50km` is
`DENIED`.

An internal expectedTargetName selects the explicit forward named-source
contract. The complete ASCII alphanumeric-normalized name must be unique at
the existing detection and recognition thresholds. A name can occupy one
region or wrap between its words across two vertically adjacent, left-aligned
regions on the same frame. Each line must meet both thresholds. The weaker
confidence is reported for a wrapped name. Normalization strips spaces and
punctuation while comparing letters and digits exactly.
A distance immediately above the first name line must align its right edge
within one line height and lie within half a line height vertically. The original
upper gap also admitted orbital altitude labels. If a confident numeric
region aligns horizontally but lies between half and one-and-a-half lines
above, the classifier reports it as `unassociatedUpperRangeCount`.
A distance below the last name line must begin up to two line heights to the
right of its left edge, with a quarter-line negative tolerance for the box edge.
The lower layout accepts gaps of up to one-and-a-half line heights. Both
layouts tolerate up to a quarter-line of vertical overlap. Geometry uses
current-frame reference boxes. More than one qualifying distance and
missing, ambiguous, or low-confidence identity return UNKNOWN.
For forward localization this Action accepts image-local boxes and selects
one adjacent line. A calibrated strip below the last name line can isolate
the station range when the detector joins it with a second number. In this
case the confirmed name locates the strip even when the joined box falls
below `0.70` detection confidence. The final line read must reach `0.75`
recognition confidence and contain one complete distance and unit. The gate
checks the capture identity and reports the crop and original confidences.

Malformed numeric tokens are rejected as a whole until the next whitespace
boundary. In particular, `10-00km`, `10,00km`, and `10/00km` must not yield the
valid-looking suffix `00km`; no punctuation is repaired into a decimal point.
Unrelated earlier text tokens such as `LP 470-30` do not invalidate a later
complete distance token. A recognized unit must end at whitespace or the end
of the region text, never inside a longer unit or another word.
