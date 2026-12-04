# Open and normalize Commodity Market

This interruptible linear Streaming Action owns the transition from the
current docked-cockpit menu to a deterministic Commodity Market view for the
caller's exact `BUY` or `SELL` operation. It requires two current resident
PP-OCR observations containing all three docked menu labels before input.
Repeated `DOWN` clamps focus at `DISEMBARK`; two `UP` inputs then focus
`STARPORT SERVICES`, which is selected once. Opening a Station can show the
welcome overlay for several seconds. Wait for two distinct Services reads
with the exact connected Station and a unique Commodities Market label.
Click its current label box once. If the market has already opened, proceed
to header confirmation. If the click establishes focus within Services,
require two distinct captures of the exact tile's bright left-context fill
before sending binding-resolved `SELECT` once. The welcome overlay and an
unfocused or ambiguous tile authorize no input.

After two current header observations identify the market, exact Station, and
current mode, the Action gives that Station and the requested profile to
`set-commodity-market-view`. BUY uses the reset All Goods view. SELL uses the
Present in Cargo filter. The child confirms the filter controls and uses the
market's mode tile plus visually located filter controls. The parent requires
two final market observations with the exact Station and requested mode.
Completion leaves the list open for `trade-visible-commodity` and reports the
observed filter setup and pointer click count.

The Action registers `exit-commodity-market` after proving the docked cockpit
and before entering Starport Services. Cleanup allows an extra BACK when the
Filters overlay could still be open. An ambiguous initial cockpit sends no
input.
