# Ship heat text

Capture only the forward-cockpit heat digits and complete percent glyph at
`x=805,y=800,w=57,h=30` in the centered 1920x1080 reference coordinate space.
The left margin preserves digits during HUD motion; the right and lower edges
exclude the adjacent radar detail. Apply the manifest's explicit orange
`rgb-threshold` filter to remove white or cyan overlays before recognition.
There is one crop and one preprocessing path, without retry or source change.

The Rule selects `ocr/hud-english-w480`, backed by the pinned
`ppocrv5-english-mobile-rec-onnx-official-w480` artifact on the resident
DirectML worker. Both unrestricted and digits-constrained decoding are
retained. The percent glyph remains available to the raw decoder as the
classifier's format terminator.

RAW OCR evidence is not a heat classification. Bright backgrounds or
occlusion may still produce UNKNOWN. The finite classifier remains
fail-closed; any explicitly authorized recent-safe temperature projection
belongs to the owning Streaming Action and never changes this observation.
