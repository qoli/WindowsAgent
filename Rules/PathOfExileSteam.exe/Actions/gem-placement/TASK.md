# Observe a held gem's placement preview

Measure a single keyboard inventory cell on the 2560×1440 Steam client
with resident WGC. Supply one-based row (defaults to five) and column.
Read one native 72×72 region. At rows one through four first sample a
72×4 strip at the bottom inventory rail in the same column and check the
process and capture order. At row five the rail is inside the cell sample.
Require the rail and valid geometry. Count green corner samples and bright
central samples. A highlight needs 80 green samples, at least eight in each
of three quadrants and 120 bright samples. Return these measurements, cell,
PID and time. No input, raw image, identity claim or proof of placement.
The parent verifies the source, vacancy, matching second preview and final
item header separately.
