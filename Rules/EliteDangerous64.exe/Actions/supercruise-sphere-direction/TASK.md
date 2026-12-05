# Observe a Supercruise line-of-sight body and suggest one outward direction

This internal finite Action is the conventional-CV observation module used by
`clear-supercruise-assist-line-of-sight`. It does not send input and does not
identify the destination. Its small interface returns only current-frame body
geometry, confidence, and an image-space direction away from the projected
body centre.

The default circle fit receives one 256×144 reference crop. The package-owned
pinned DLL applies a separable
9×9 Gaussian blur, global Otsu thresholding, deterministic robust circle
fitting, angular-coverage and residual checks. The bottom cockpit quarter is
excluded from circle proposals so radar and ship holograms cannot win the body
fit.

`DETECTED` means a current-frame circle passed the geometry checks. `ABSENT`
means the valid current frame produced no accepted circle; it is not, by
itself, proof that a previously tracked body left the screen. `UNKNOWN` is
reserved for ambiguous or invalid domain evidence. Infrastructure, capture,
native-library, schema, and deadline errors remain terminal.

The Streaming caller must retain the initial direction, require outward
geometric progress, and require consecutive `ABSENT` observations after a
previously tracked body reached the viewport edge. A single observation never
authorizes completion.

The explicit `STELLAR_LIMB` mode observes large luminous bodies on nine
full-width reference strips across the upper three quarters of the viewport.
It measures the horizontal centroid of saturated or bright pixels in cells
along the strips. A cell must be at least half luminous and adjoin another
dense cell. This records solid
magenta or red stellar faces even when no circle fits. The result includes
the first and last WGC capture times, sampled coverage, and whether the
footprint touches either outer column. The caller samples with no held turn
input. `LOW_SIGNAL` means no dense cell was observed. The caller owns the
turn direction and must witness the footprint leave before using
consecutive low-signal scans.

Both modes use the Capture Agent's resident WGC worker. Each strip is a
separate bounded region capture with its own capture time.
