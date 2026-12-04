# Elite Dangerous request docking range classifier

This pure internal Action accepts one current PP-OCR text-regions result,
extracts exactly one numeric distance from one recognized region with an `m`,
`km`, `Mm`, `ls`, or `Ly` suffix,
normalizes it to metres, and compares the displayed distance with the strict
`distanceMeters < 7500` request-docking Gate.

Detection confidence below `0.70`, recognition confidence below `0.75`, missing
or malformed numeric text, an unrecognized unit, or more than one distance
candidate returns `UNKNOWN`. The classifier does not concatenate regions,
repair OCR such as `kkm`, reuse earlier distance, infer the current target, or
use Journal and status files. A displayed `7.50km` is `DENIED`.

An internal expectedTargetName selects the explicit forward named-source
contract. Exactly one region must match its ASCII alphanumeric-normalized
name at the same existing detection/recognition thresholds. Normalization
removes spaces and punctuation, never substitutes or transliterates letters.
A distance immediately above the name must align its right edge within one
line height and lie within half a line height vertically. The original
upper gap also admitted orbital altitude labels. If a confident numeric
region aligns horizontally but lies between half and one-and-a-half lines
above, the classifier reports it as `unassociatedUpperRangeCount`.
A distance below the name must begin up to two line heights to the right
of its left edge, with a quarter-line negative tolerance for the box edge.
The lower layout accepts gaps of up to one-and-a-half line heights. Both
layouts tolerate up to a quarter-line of vertical overlap. Geometry uses
current-frame reference boxes. More than one qualifying distance and
missing, ambiguous, or low-confidence identity return UNKNOWN.
The forward numeric region must contain the complete distance alone. A
misread prefix such as `i0.0km` or two strings in a single region return UNKNOWN.

Malformed numeric tokens are rejected as a whole until the next whitespace
boundary. In particular, `10-00km`, `10,00km`, and `10/00km` must not yield the
valid-looking suffix `00km`; no punctuation is repaired into a decimal point.
Unrelated earlier text tokens such as `LP 470-30` do not invalidate a later
complete distance token. A recognized unit must end at whitespace or the end
of the region text, never inside a longer unit or another word.
