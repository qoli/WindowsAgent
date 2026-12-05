# Ship heat text

Capture only the forward-cockpit heat digits and complete percent glyph at
`x=797,y=797,w=59,h=34` in the centered 1920x1080 reference coordinate space.
The left margin retains the hundreds digit during HUD motion. The right edge
limits interference from the adjacent display. Apply the manifest's orange
`rgb-threshold` filter to suppress cockpit reflections and retain the percent
stroke. Each observation uses one crop and one preprocessing path.

The Rule selects `ocr/hud-english-w480`, backed by the pinned
`ppocrv5-english-mobile-rec-onnx-official-w480` artifact on the resident
DirectML worker. Both unrestricted and digits-constrained decoding are
retained. The percent glyph remains available to the raw decoder as the
classifier's format terminator.

RAW OCR evidence is not a heat classification. Bright backgrounds or
occlusion may still produce UNKNOWN. The finite classifier remains
fail-closed; any explicitly authorized recent-safe temperature projection
belongs to the owning Streaming Action and never changes this observation.
