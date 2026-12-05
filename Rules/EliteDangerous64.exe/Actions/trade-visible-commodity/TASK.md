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

For a BUY of the displayed maximum with at least 100 units to add, the Action
uses two-second holds on the quantity plus button at reference `(974, 395)`.
The game clamps the selection at its displayed maximum. In a live 752-unit
dialog, one hold added 101 units and eight holds reached the maximum. The
Action re-observes the dialog after the holds and adjusts any measured
remainder one unit at a time. Other orders use the same measured unit steps.
A dialog already set to the requested quantity needs no adjustment.
Submission needs two current observations of the exact quantity and the
matching BUY or SELL button, then one click on that button. A settled
dialog pair can authorize that click if both samples already confirm the
quantity and button and no quantity input followed either sample. A
quantity adjustment or incomplete button evidence requires a fresh pair.
Progress events record each hold and the first, every twenty-fifth, and
final unit step.

Both operations require a newer Cargo.json snapshot with the exact expected
delta. An unchanged snapshot remains pending for up to 20 seconds after
submission. In a live 752-unit BUY, the file was replaced 13.7 seconds after
the click, just after the last poll of the former fixed-count loop.
The initial event snapshot can have UNKNOWN freshness when the inventory has
stayed unchanged. Verification events report elapsed time and the file
modification timestamp so a pending update can be identified independently.
An unresolved submission reports that the click was sent once and the exact
Cargo delta remains unconfirmed. On success the Action leaves the market and
Services and confirms the market header is absent. A failed operation uses
`exit-commodity-market` to allow one additional BACK for an open dialog.
