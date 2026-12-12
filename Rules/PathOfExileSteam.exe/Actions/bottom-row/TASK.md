# Inspect the bottom inventory row

Read one resident WGC native RGB24 strip of the open 2560×1440 Steam
inventory. Check foreground, geometry, gold rails and cell interiors on
that same frame. Report twelve visual classes in left-to-right order plus
the green highlight column (zero when absent), PID and observation time.
GEM, SHARD and SCROLL describe the bright round, blue crystal and red
tassel icons seen in this layout. They cannot authenticate an item.
A green icon alone cannot distinguish hover from a carried item.

Require the empty-cell texture for EMPTY. Unsupported appearance, broken
rails, occlusion or ambiguous highlights yield UNKNOWN. Wrong frame profile,
malformed evidence and capture failures are terminal. No input, OCR, memory,
file access, raw pixels or cached state. No inference about upper rows.
