# Read the fixed Currency tab with the decision Harness

Call poe2/currency-scan with {} on an open, stationary, unfiltered 2560x1440
Steam Currency tab at default scale. Keep the pointer and tooltips clear.
One resident WGC read checks the four separated shard frames in the same
image for both HUD positions. Require exactly one match. A missing or
ambiguous layout, unsupported frame, wrong foreground or malformed region
fails the invocation. No input, OCR, clipboard, tab change or retry.

Return the HUD, native crop, timestamp, PID and the 37 dedicated currency
names in visual row order. Layout reference [PoE2DB](https://poe2db.tw/us/Currency_Tab)
uses a 935-unit viewBox. The Rule maps the fixed positions to native pixels.
Slot x and y are centres **relative to the crop**. Row and column start
at one within each irregular visual row. The bottom two flexible rows and
crafting well have no entries. Names describe slot assignments only.

First capture a cursor-free native PNG, verify its digest and matched Rule,
then invoke this Action on the same foreground PID within ten seconds.
The Harness checks the two timestamps and verifies the last four shard
frames in the PNG. For each shard centre (x, y) in the returned crop,
the red channel must be at least 145 at (x, y-37) and at most 35 at
(x, y-35). Discard the pair if the page changed or the frames do not
match. Keep only the 72x72 square centred on each named slot.

Only the image establishes quantities. Read the upper-left numerals, report
zero only for a clearly empty slot and UNKNOWN for covered or ambiguous
quantities. Ignore Roman tier markers and keep shards separate. Discard
after input, tab or character changes. No account-wide total or spending
authority.
