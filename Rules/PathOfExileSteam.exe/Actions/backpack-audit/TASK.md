# Audit keyboard backpack contents

Open the 12×5 keyboard inventory at 2560×1440 with no tooltip obstruction,
empty cursor and exclusive input. Supply the foreground PID and configured
modifier. This action moves the pointer and replaces the clipboard. No clicks.
Check the rail and PID, then compare native resident WGC occupancy before
and after inspection. Measure each highlighted rectangle with origin guards.
Copy one full description per resolved item. Adjacent identical items stay
separate. PARTIAL preserves uncertain cells. Stop on grid change or timeout.
The fingerprint describes visible content. A later move or sale must recheck it.

Skip only empty or already covered slots. Resolve an uncertain origin or interior by guarded hover and fresh copy. Preserve raw cell states for comparison.

cells preserves all 60 raw observations. occupancy promotes UNKNOWN to
OCCUPIED only within a non-overlapping, guarded rectangle with a fresh
item fingerprint. Unresolved cells retain their original values. Neither
array can turn uncertainty into free space. soleItem requires COMPLETE,
one such item and explicit EMPTY everywhere else. Consumers must bind
the item coordinates, dimensions and fingerprint to the requested item.

The shared bag_area and bag_single_issue definitions here also drive
merchant-list. Regenerate both consumers with Tools/stash_sale/build.py
and validate with --check.

The 120 second audit budget starts at audit entry in both standalone and
batch calls. In stash-sale the first rail must be newer than the verified
shop opening. The parent consumes the audit in memory without emitting
the copied descriptions as a child completion event.

Use one native KEYBOARD_FRAME including the rail for each grid observation.
