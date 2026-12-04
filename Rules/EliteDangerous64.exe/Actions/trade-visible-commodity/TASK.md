# Buy or sell an exact visible commodity

This Streaming Action uses the open market view prepared by
`open-commodity-market`. The caller supplies the operation, exact commodity,
quantity, and Station. SELL requires a single positive, non-stolen Cargo.json
entry matching the commodity and the entire requested quantity before any
input. BUY records the existing count before input.

The Action verifies the market header and searches for the exact commodity
inside the goods list. If the row is below the current viewport, bounded
navigation advances in ten-row batches and observes the list again. It clicks
the observed row once. With the order dialog open, two distinct observations
identify the operation and commodity. A separate, narrow stripe reads the
selected and available quantity within each observation cycle, using the
same OCR profile. A complete slash-separated amount is accepted when any
readable quote agrees. If the OCR omits the slash, the exact Total Spending
or Total Income divided by the exact positive per-unit price identifies the
selected prefix. The joined quantity text must match that prefix and leave
one complete available quantity. An isolated O in the spending digits can
confirm zero only together with that zero prefix and a readable price.
Ambiguous or contradictory reads authorize no submission. Short gaps between
matching observations are tolerated while there is no intervening input.

The Action adjusts the quantity by the difference from the observed selected
value. A dialog already set to the requested quantity needs no adjustment.
Submission needs two current observations of the exact quantity and the
matching BUY or SELL button, then one click on that button. Progress events
cover the first, every twenty-fifth, and final quantity step.

Both operations require a newer Cargo.json snapshot with the exact expected
delta. The initial event snapshot can have UNKNOWN freshness when the inventory
has stayed unchanged. On success the Action leaves the market and Services and
confirms the market header is absent. A failed operation uses
`exit-commodity-market` to allow one additional BACK for an open dialog.
