# Elite Dangerous ship speed digits

Capture one `x=1100,y=795,w=59,h=53` rectangle in the centered 1920x1080
reference coordinate space. `ship-speed-crop` inspects that frame for an
orange digit component above the calibrated number area and moves the 59x39
recognition window up to include its first row and three pixels of margin.
The ordinary `y=809` window applies when the frame has no elevated component.
This selects one crop before recognition. The manifest's RGB threshold keeps
the bright orange glyph cores for that one OCR pass.

The Rule selects `ocr/hud-english-w480`, backed by the pinned
`ppocrv5-english-mobile-rec-onnx-official-w480` artifact on the resident
DirectML worker. The recognizer preserves the ROI aspect ratio, right-pads its 480x48 model input,
and decodes both the unrestricted character sequence and a sequence restricted
to CTC blank plus digits `0` through `9`.

The selected text is the constrained candidate. Raw and constrained text,
confidence, and their confidence margin remain in `decoding`; this Action does
not claim that a forced digit candidate is reliable. The separate ship-speed
classifier owns that fail-closed decision.
