# Prepare the Commodity Market view

This internal Streaming Action takes an exact Station and a view profile. Two
distinct header captures confirm the exact Station and the same market mode
before input. The Action
uses the left mode tile and Filters icon in the confirmed 1920×1080 market
layout, then locates modal buttons by their exact readable labels.

- `BUY_ALL_GOODS` selects BUY, presses Reset Filters, and verifies the four
  general checkboxes in their default checked state.
- `SELL_SINGLE_CARGO` selects SELL, presses Clear Filters, confirms those
  checkboxes are clear, and clicks Present in Cargo. Before applying, it checks
  that only Present in Cargo is selected among the four general options.

Checkbox reads compare each outlined control’s center to the neighboring row
fill in the same frame. This accounts for the inverted fill on a focused row
and tolerates missing OCR on adjacent labels. Inconclusive views are read
again within the current step. The
Action clicks Apply after the requested state is visible. After confirming the
filter footer has closed, it requires two distinct header captures of the
exact Station and the requested mode. The BUY view also requires the
unfiltered Goods header. Completion reports the observed initial and final
modes, the number of market header observations, and the click count. The
transaction Action locates its exact row.
