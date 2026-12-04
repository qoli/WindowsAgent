# Named forward target distance text

Capture one `x=800,y=140,w=490,h=534` rectangle in the centered 1920x1080
reference viewport. The region includes the normal and raised docking views
and space for the forward label to the right of the station. In a raised
approach the label can move well above the center while the ship closes in.
The taller rectangle covers the measured rise within the runtime's pixel
budget. The existing
resident PP-OCRv6 small text-regions profile
returns the forward target's name, distance, boxes, confidence, and capture
provenance from the same frame.

This is the single primary observation selected when request-docking-range is
invoked with an explicit targetName. It does not run after another sensor
fails and does not consult the lower-left target panel. It performs no input,
identity matching, distance classification, inference, or source substitution.
The caller must already own the intended Station lock and forward view.
