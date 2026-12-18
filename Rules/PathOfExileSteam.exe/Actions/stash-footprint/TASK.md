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

For NORMAL with checkOrigin only, probeMiddle=true may additionally
report middleGap (1 left, 2 right). Require the upper and left origin
guards to pass, all four corners of a 2 by 3 box and exactly one middle
cell highlighted at the original threshold, with no highlight below.
Both returned dimensions stay zero for this nonrectangular observation.
The gap alone never establishes an item, a socket, or permission to move.
Default and withdrawal measurements retain the filled rectangle rule.

A rejected rectangle reports zero dimensions and issue. LEFT_GUARD,
ABOVE_GUARD and BOTH_GUARDS take precedence over NO_HIGHLIGHT or
NON_RECTANGULAR. A separate middleGap remains diagnostic only. No issue
alters sampling, thresholds, or the requirement for a verified origin.

For NORMAL only, singletonHighlight=true records a single highlighted
origin with exactly one positive guard (left or above). It is absent for
no target, larger or irregular highlights, two guards or other layouts.
Dimensions remain zero. A genuine interior cell can have this signal too.
It cannot establish the origin or authorize movement by itself.

With cornerCheck and checkOrigin on NORMAL or QUAD, use the top-left
interior L patch and require exactly one bottom-right corner among legal
intersections within 2 × 4 cells. Interior cells obscured by art may lack
background highlights. Positive cells outside the candidate contradict it.
Each patch skips two grid pixels and spans 40 percent of a cell with a
4 px NORMAL or 2 px QUAD band. Require at least 25 percent green inside
and below 10 percent in each on-grid exterior quadrant at the bottom right.
Use the same native frame, including up to 40 percent of a cell beyond
the right and bottom. Reject insufficient support as NON_RECTANGULAR.
No corner result can clear an origin guard. Default measurement still requires a filled rectangle.

For BACKPACK with checkOrigin, check up to three cells above the
origin so an obscured middle cannot detach the bottom of a tall item.
A coherent vertical green strip on either side blocks a guard and
contradicts any measured rectangle that excludes that cell.
Only when both end rows pass the original test in full, a missing
interior cell can use its outer edge in the same frame. Require 80
green pixels in the five-pixel strip inset two pixels, including 16
consecutive rows of at least three hits. A single column can use either
side. No red pixels, grid occupancy, item class or expected dimensions
can fill a gap. This rule is shared by audit and pre-sale verification.
