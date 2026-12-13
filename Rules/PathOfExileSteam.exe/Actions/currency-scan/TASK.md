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

The Harness pairs this geometry with a fresh cursor-free native PNG from
the same foreground PID. See the use-windows-pc currency helper. Recheck
the shard frames in that PNG before handing off the fixed slots. The
capture and layout check have separate times. Only the image establishes
quantities. Read the upper-left numerals, report zero only for a clearly
empty slot and UNKNOWN for covered or ambiguous quantities. Discard after
input, tab or character changes. No account-wide total or spending authority.
