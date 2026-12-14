# Measure a hovered stash item in grid cells

Starting at the first uncovered cell in row-major order, inspect native
hover highlighting to the right and below. Accept a filled rectangle at
most two cells wide and four tall. Return zero extents for uncertain
shapes. The caller checks the PID and independent grid occupancy. Never
merge adjacent copies by their name.

Version 2 obtains all required regions from one native WGC frame. With
checkOrigin true, inspect the cells immediately above and left when present
in that frame. If either shares the highlight, return zero extents. This
prevents a position supplied for withdrawal from naming an interior cell.
