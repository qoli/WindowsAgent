# Observe the focused Navigation list row

This internal finite Observation reads one calibrated strip of the open
Elite Dangerous Navigation list in 1920×1080 reference coordinates. The
caller owns confirming that NAVIGATION is open and that the list is the active
UI context. The Observation measures the large orange body of the focused row,
independently of OCR, the selected destination name, and lock brackets.

The calibrated list quadrilateral defines a perspective transform. To fit a
single Observer capture, the Observation samples four distributed strips of that
rectified view between 59% and 77% of the list width. This 166×393 capture
includes the top row for both one-line and wrapped System headers and samples
the row body to the right of most text. A lower quantile of orange
value in each strip suppresses fragments such as orange text strokes. A
candidate has contiguous row height and stronger fill than the strip baseline
across at least three strips. Its interior must also contrast with neighbouring
rows. Competing candidates or insufficient evidence produce `UNKNOWN` with
the reason and candidate count.

A unique band returns its inclusive `start` and exclusive `end` on the
176-row rectified grid. Its four reference points, ordered top-left,
top-right, bottom-right, bottom-left, are the measured vertical band
projected across the calibrated list width for association with OCR boxes.
Capture time and foreground identity belong to the one observation. Pixel
shape, capture, and protocol failures are terminal.

The Observation requests resident WGC. Each call acquires a new monitor frame
through the Agent's WGC worker. The isolated Observer still authorizes the
region and validates the captured foreground against the owning process.

The calibration is for the reviewed orange HUD and Navigation panel layout.
Replay covers the skewed list, overlapping text context, and ambiguous
highlights. The returned row geometry can identify focus, while the owning
Action authorizes inputs and confirms the destination from current OCR.
