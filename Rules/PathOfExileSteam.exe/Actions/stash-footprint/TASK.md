# Measure a hovered stash item in grid cells

Starting at the first uncovered cell in row-major order, inspect native
hover highlighting to the right and below. Accept a filled rectangle at
most two cells wide and four tall. Return zero extents for uncertain
shapes. The caller checks the PID and independent grid occupancy. Never
merge adjacent copies by their name.

Version 3 obtains all required regions from one native WGC frame. A scan
can set scanRows (1–4) to include the first empty cell below the origin
and omit rows beyond that boundary. Keep both columns. A highlight
extending into the boundary contradicts the occupancy map and must fail
the parent scan. Other callers inspect the full available area. Stop
counting a cell as soon as its original positive threshold is met. With
checkOrigin true, inspect the cells immediately above and left when present
in that frame. If either shares the highlight, return zero extents. This
prevents a position supplied for withdrawal from naming an interior cell.

BACKPACK measures the 12 by 5 keyboard inventory from native (1696,788)
at pitch 70. Use the same origin guards with independent occupancy evidence.
