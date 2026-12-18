# Recheck uncertain keyboard backpack cells

Internal observation for gem transfers. Require exclusive control, parked
pointer, visible keyboard backpack, expected foreground PID and the last
observed UTC timestamp. Read one newer six-frame resident WGC grid. Only
UNKNOWN cells permit up to two more full reads 120 ms apart. Require every
previously classified cell to keep its state. Stop immediately on changes,
stale evidence, source or PID drift, child failure or cancellation.

Report each uncertain attempt and return the last actual sweep, including
any remaining UNKNOWN cells. The timestamp is its final strip. Never merge
frames across sweeps or infer a vacancy. Callers must reject unresolved
cells before relying on an exact whole-bag delta. No input, clipboard,
movement, placement or cleanup.
