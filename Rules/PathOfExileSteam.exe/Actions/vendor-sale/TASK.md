# Quote or sell exactly one backpack item for gold

Require exclusive control, empty cursor, keyboard Doryani stock page from
vendor-trade OPEN, no overlay, default Traditional Chinese 2560×1440, a
fresh backpack-audit entry and clipboard permission.
The trusted Harness binds actual inventory origin, dimensions and full
fingerprint, never a stash coordinate. Check the highlighted footprint before quoting.
DIRECT requires SELL_ONE_FOR_GOLD and accepts the NPC price. Check the
stock panel, footprint and fresh copied fingerprint immediately before the
mapped Ctrl-click. Verify stock remains open and only the intended cells
became empty. No price or balance OCR. Emit SALE_PENDING and SOLD without
amounts. Never retry. The following quote path is optional.

PREVIEW parks, reads the backpack, balance, fresh hover copy and gold
offer. No clicks. APPLY requires authorization covering the quoted
item and amount. Repeat all checks including the starting balance. Read
PP-OCRv6 DirectML gold only in the footer and the expected tooltip band.
Accept ASCII and fullwidth digits and commas in any combination. Map
only ０–９ and ， to their ASCII equivalents before checking thousands
groups. Never infer missing digits or convert letters. Other decimal
scripts fail with VENDOR_NUMBER_UNCERTAIN even alongside a valid amount.
Two numeric boxes remain ambiguous even if they normalize to the same value. Reject ambiguous or missing
numbers, unknown cells or changed evidence.
In PREVIEW and APPLY reject a projected balance above 999999999 before
quoting or clicking. The nine-digit reader could not verify that sale.
Use a single guarded mapped Ctrl-click on the verified backpack centre.
This is the immediate sale boundary. No retry, alternate gesture, buyback
or rollback. SALE_PENDING is intent only. On interruption inspect both
panels and gold. SOLD requires exact footprint removal, unchanged remaining
occupancy, stock page and balance increase equal to the quoted price.
For all modes this is one item per invocation. A supervisor may stop between sales.

Inside the selected rectangle only, UNKNOWN requires the same guarded footprint and fresh fingerprint as occupied cells. Require exact EMPTY after sale.

After one click, allow two more stock and grid observations 200 ms apart for unchanged or partially cleared target cells. Other changes fail immediately. Within stash-sale only, unrelated UNKNOWN cells are allowed solely when covered by the same audit and unchanged across the sale.

The standalone entry owns its opening and audit invocation IDs. The shared
sell_one operation accepts audited coverage and a required name only from
the in-memory batch workflow. Neither can be supplied as an undeclared
standalone input. The last source copy must match the supplied batch name
and fingerprint before clicking.

SALE_PENDING is the durable intent before the one sale click. SOLD
requires the independently checked postcondition. When composed by
stash-sale both events carry the same batch identity and measured origin
and destination. Standalone events omit batch. DIRECT omits amounts.
