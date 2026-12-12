# Path of Exile 2 inventory

Use the live Action catalog for the matched Steam executable. The supported
layout is the open 2560×1440 inventory at default scale. Only the twelve
bottom slots are visible to these Actions. Columns count from 1 at the left.
The three visual labels describe icon appearances. They cannot establish
quantity, level, value, or the contents of any other row.

For inspection call `poe2/bottom-row` with `{}`. For a proposed arrangement
call `poe2/compact-bottom-row` with `{"mode":"PREVIEW"}`. Both are read-only.
Report UNKNOWN, unsupported layouts and blocked moves explicitly.

Use APPLY only on explicit inventory-move authorization in a safe location
with the inventory open, cursor empty, no modifiers held, no other panel,
no competing input and no concurrent inventory Action. Omit anchors to
compact the supported row. For individual targets supply the bounded
visual anchors described by the catalog. Keep the invocation and follow
its watch to a terminal event. Verify the resulting slots independently.

After interruption or failure, stop. An item may be on the cursor.
Inspect before resuming. Never click to recover blindly or send a second
invocation to finish a failed move. There is no stash, trade, drop,
consumption, multi-cell or full-bag operation.
