# Read the fixed Currency tab with the decision Harness

Call poe2/currency-scan with {} on an open, stationary, unfiltered 2560x1440
Steam Currency tab at default scale. Keep the pointer and tooltips clear.
One resident WGC read checks the interior colours of seven fixed illustrations
including the contrast of three blue masks in both possible HUD positions.
Require exactly one match. A missing or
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
The Harness checks the two timestamps and requires the same seven illustrations
in the independent PNG. Discard the pair on a mismatch. Keep only the 72x72 square centred on each named slot.

The Action establishes only the layout. The caller reads quantities from
the paired image. Discard the pair after input, tab or character changes.
No account-wide total or spending authority.
