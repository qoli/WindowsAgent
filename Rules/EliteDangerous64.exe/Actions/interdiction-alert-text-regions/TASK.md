# Read the Elite Dangerous interdiction alert

Read PP-OCR text regions from the upper-right information HUD. The calibrated
1920×1080 reference rectangle is `(1235, 151, 1825, 283)`, with exclusive
right and bottom edges. The current v6 Small text-region profile supplies
recognized text, confidence, and the four reference points for each box.

Geometry and phrase matching belong to `interdiction-reaction-detector`.
The information history can repeat the same text at a smaller size.
