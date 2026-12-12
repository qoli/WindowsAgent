# Scan the open 12 by 5 inventory

Call once with {"mode":"GRID","layout":"KEYBOARD"} for a no-input map, or
{"mode":"COPY","layout":"KEYBOARD","modifier":"WIN_AS_CTRL"} on a host where
physical left Windows maps to Ctrl. Select CTRL for standard left Ctrl.
CONTROLLER selects the alternate HUD. Use the actual settled 2560x1440
layout. Never switch input modes during a scan. Require an empty cursor,
no other panels, no held keys, no competing input or clipboard writers.

GRID reads two matching resident WGC sweeps. COPY first checks the bottom
rail and PID, parks the pointer to clear tooltips, then observes the grid.
Hover and copy once per OCCUPIED cell in row-major order. A fresh matching
header identifies the hovered cell. Adjacent cells can belong to the same
item. Never merge by name or infer item dimensions or stack counts.
COPY overwrites the clipboard and leaves the last copied text there. Only
class, rarity and title are returned. No click, pickup or inventory mutation.
PID and pointer are checked before copy. Key release is mandatory even on
cancellation. Park off-grid on normal exit and attempt on failure while
foreground still matches. No input retry. Stop at 60 cells or 60 seconds.

Require a later WGC sweep on the same PID and layout with identical visual
classifications. This compares occupancy, not item identity. Return 60
one-based cells, counts and sweep times. UNKNOWN and NO_UPDATE make the
result PARTIAL and never imply empty. COMPLETE means all cells classified
and, for COPY, every occupied cell supplied a new recognized header.
Invalid layout evidence, changed grid, foreground loss, capture, injection,
clipboard format, ownership or transport failure are terminal. Events
contain phase, index, progress and time without clipboard text.
