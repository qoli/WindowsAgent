# Named forward target distance text

Capture one `x=800,y=140,w=490,h=534` rectangle in the centered 1920x1080
reference viewport. The region includes the normal and raised docking views
and space for the forward label to the right of the station. In a raised
approach the label can move well above the center while the ship closes in.
The taller rectangle covers the measured rise within the runtime's pixel
budget. The existing
resident PP-OCRv6 small text-regions profile returns the forward target's name
and region geometry. The internal range classifier uses the requested name
and adjacent region geometry to select one narrow line from that same captured
image. The resident PP-OCRv6 line recognizer reads the filtered crop once.
The result carries both the original detections and the crop, recognition,
timing, and capture evidence under `evidence.lineRefinement`.

This is the single primary observation selected when request-docking-range is
invoked with an explicit `targetName`. The crop decision can leave the field
unavailable when the name or adjacent distance is missing or ambiguous. The
caller must already own the intended Station lock and forward view.
