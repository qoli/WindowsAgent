# Internal inventory occupancy

Sample a 16-pixel bottom rail and five 12-pixel horizontal centre strips
in native RGB24 on resident WGC. KEYBOARD_FRAME uses one readRegions call
for all six strips (64,448 pixels) with one shared frame, one timestamp
in times and the same rail and cell tests. Reject a missing or displaced
strip, wrong PID or stale frame. Never switch modes after a failure.

KEYBOARD and CONTROLLER use six bounded reads totalling 64,448 pixels.
The rail must span all twelve columns with a dark edge below. Require the
selected Steam HUD at 2560x1440 and one foreground PID throughout. Each
strip has its own UTC time. Require all six timestamps, starting at
the rail, to increase strictly. Reject stale or repeated middle strips
before returning any cells. This is a sweep, not an atomic frame. Use the
measured dark and mid-tone texture for EMPTY and coloured background or
icon evidence for OCCUPIED. A bright, nearly neutral flask body can cover
the centre. In that case require an uninterrupted blue item background on
both margins of the same strip, two samples per side on all six sampled
lines. A bright centre alone or a single blue edge is insufficient.
Ambiguous evidence is UNKNOWN. Fail on bad
geometry, lost rail, PID drift or malformed capture. No input or raw output.

For either keyboard mode, if only the upper mid-tone limit fails on
the 180-point lattice, remeasure all 720 native pixels of that same strip.
Require the original dark and mid-tone fractions, no RGB sum above 150,
channel spread at most two, an uninterrupted central 31-pixel mid-tone
band and dark grooves on both sides in at least eight lines each. Treat
missing evidence as UNKNOWN. This adds no capture or input and never
uses a neighbour as proof of emptiness.

PROBE reads only the two bottom rails in one native WGC batch. Return the
unique matching layout, NONE or AMBIGUOUS. Never inspect cells in this mode.

For a shaded multi-cell icon require an independently occupied right
neighbour, 16–22 dark, at least 150 mid, 80 coloured and 36 lit samples,
and an unbroken four-sample blue left band on all six lines. Never cascade
neighbour deductions. Do not change EMPTY thresholds or infer identity.

For a wide flask with all 180 samples lit, the same six-line blue test
may instead match the outer in-cell pairs at offsets -34,-33 and +31,+32.
Require all four samples on every line. This only establishes occupancy.

When a caller has pinned foreground identity, supply expectedProcessId.
Supply after with that PID to require a strictly newer UTC rail, including
for PROBE. Reject a conflicting first sample before classifying any row. These
bounds apply across sweeps. The initial discovery sweep may omit both.

KEYBOARD and KEYBOARD_FRAME can resolve a shaded red slot next to a
first-pass OCCUPIED horizontal neighbour. Require both outer red margins
at offsets 26, 28, 30 and 32 on all six scanlines, red 48–104 exceeding
both other channels by at least 32. Require at least 165 mid and 36
coloured samples and at most 15 dark in the uncertain cell itself.
Use only the current strip. Never propagate a derived neighbour, infer
item boundaries or change EMPTY. Footprint and copy checks remain separate.

## Optional terminal difference diagnostics

Only a PID-pinned KEYBOARD_FRAME with after can supply diagnoseAgainst,
60 row-major E/O/U characters. Compare after classification. Never use
the reference to decide occupancy. On mismatch only, diagnostics lists
up to four differing cells in row-major order. Each entry gives one-based
row and column, native centre X and strip top Y, final decision branch
and dark/mid/lit/colour counts from the same 180 sampled points.
EMPTY and TEXTURE identify empty cells. COLOUR, SHADED, PAIR, BLUE and
GLASS identify occupied cells. UNKNOWN remains unresolved. No pixels,
extra frame or change to the ordinary response.
