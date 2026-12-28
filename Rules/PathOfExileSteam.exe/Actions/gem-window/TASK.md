# Measure a gem viewport, one scroll step or the footer

Internal to snapshot and targeted gem lookup. Require a pinned level-sorted
keyboard gem page, exclusive input, parked pointer and the same PID.
COUNT reads the 300×64 footer once with DirectML. The level-sorted Gems
layout displays a used count from 0 to 500 followed by /500. Require one
centred, high-confidence fraction in a single detected line. Accept exact
full-width forms of the digits and slash and optional whitespace around
the slash. Do not infer missing digits, merge boxes, or correct lookalikes.
Return a null count for a truncated capacity, invalid numeral, absent or
ambiguous fraction. A valid 0/500 is the only evidence for an empty footer.
Retain source, PID, geometry and freshness failures as terminal errors.
READ binds visible row centres and grid samples to the reviewed selection.
UP and DOWN consume the preceding measured window, move eight notches once,
park and require unique overlap from row geometry, contents and thumb travel.
Reject stale frames, drift, cancellation and failed children without input
replay. No item clicks, clipboard reads or blind compensating scroll.

READ, UP and DOWN request probeSideRail on the initial viewport observation.
Only an explicit obstructedRow permits one further observation. Emit a
SIDE_RAIL diagnostic with the mode in direction, frame time in after, first
gap row, matching selector candidate, unknown count (0) and expectedCount.
This event records no additional wheel input. Wait 120 ms and require a
strict snapshot-panel result from a newer frame of the same process. Verify
the entire pinned list, selection and gem geometry before reading the grid.
A failed child, conflicting selection, stale frame or persistent obstruction
stops the operation. Never replay the scroll or pointer movement.

For an unverified transition report STOP, TRAVEL, GEOMETRY, CONTENT or
AMBIGUOUS with both stop classes, thumb bounds and complete row centres.
An invalid thumb is not permission to estimate overlap or repeat the wheel.
