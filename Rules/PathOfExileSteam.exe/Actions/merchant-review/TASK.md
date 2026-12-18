# Review one existing listing

Use an already open Traditional Chinese keyboard merchant shop on tab 6,
2560×1440, with exclusive input and nothing held. Supply its top-left row
and column, height 1 (width 1) or 2 or 3 (width 2), foreground PID and copy modifier.
The rectangle is caller supplied. OBSERVED identifies the item under the
origin, without inferring the boundaries of adjacent items or a sale.

Park, verify the shop and occupied rectangle, hover the origin and make
one structured copy (replaces clipboard). Optional reviewedAt bounds
the first sample. No clicks, typing, navigation, retries or recovery.

Require exactly one final one-line section with label `備註:` or `Note:`,
marker `~b/o` or `~price`, a positive amount and a lowercase currency token
(ASCII letters, digits, internal hyphen or underscore). Require one space
between fields. Keep the full 128-character-bounded line as note. Return
safe integers as numbers. Larger integers, decimals including trailing
zeroes and integer ratios remain exact strings. No floating conversion,
rounding or exchange. Only ~b/o can verify a new listing. Standalone
readback does not establish editor support for a token or format.
Reject earlier note labels, extra text and any other price or currency.
Use this copy as the only price evidence. Never consult tooltip OCR
or native digit diagnostics. When sourceItem is supplied, require exact
fields and every original section in order before that one additional
section, with a changed fingerprint. Otherwise report the observed
identity only. Emit action.poe2.merchant-note with price and sourceChecked.
Park and verify occupancy again before returning OBSERVED. Stop on
uncertainty. Never repeat placement to resolve a failed read.
