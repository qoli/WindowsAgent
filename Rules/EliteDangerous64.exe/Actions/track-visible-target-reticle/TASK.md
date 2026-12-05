# Track the named visible target reticle

The visible-target controller seeds this internal observation while stationary
from the named target's reticle hint and its OCR label bounds. The seed retains
the bright stroke pattern of that label and an initial rim radius. It cannot
authorize steering. A subsequent observation measures a new position and tests
the label in one immutable 1920×1080 reference-space WGC crop.

Sparse patch optical flow estimates translation of the scene between crops.
Agreement between separated patches supplies a search hint. A missing or
ambiguous flow estimate leaves the bounded search centered at the last measured
position. A measured center must agree with the flow hint within ten pixels,
or stay within six pixels of the last measured center when flow is unavailable.
The four sectors of the open orange ring are scored separately against
their inner and outer neighborhoods. The strongest two sectors must support one
current center and radius, so a foreground pillar may cover a different sector
without rejecting a visible rim. The search stays within the existing 28-pixel
travel envelope on each axis. An initial radius between 40 and 52 pixels limits
the tracked radii to its three-pixel neighborhood.

A center is usable only when enough distinct pieces of the anchored label
match in the same crop at the correct offset from the fitted ring. An
uninterrupted orange path from the rim to the underline supports the association.
For stacked labels whose first line lies above the underline search window,
the template follows the lower line of the confirmed name. This anchors the
underline check to the text directly above it.
When the path is hidden, the fitted center must agree with the measured flow
within four pixels and the label offset must stay within six horizontal and
three vertical pixels of its last measurement. Competing centers with matching
labels remain ambiguous. A detection exposes the current
measurement, the matching label support, and the optical-flow displacement when
available. Neither a seed nor an inferred position can count toward the 12-pixel
completion gate. A miss releases the path back to named acquisition without a
flight input. The native ABI and WGC evidence failures are terminal.

The child returns bounded label and flow features to its parent for the next
sample. Those features are invocation-local and excluded from the streaming
Action's events and final result. The Windows AMD64 DLL is built from the
included `native/reticle.c` with `native/build-windows.sh`. It receives only the
current crop, reference origin, seed box or prior features, and a fixed output
buffer. It has no game or operating-system I/O.
