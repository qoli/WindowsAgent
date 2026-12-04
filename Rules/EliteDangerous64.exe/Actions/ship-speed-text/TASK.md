# Elite Dangerous ship speed digits

Capture the calibrated `x=1100,y=809,w=59,h=39` speed-number rectangle in the
centered 1920x1080 reference coordinate space. Its upper margin preserves the
complete number during HUD motion; a tighter crop was observed to turn `34`
into a confident `4`. The manifest's explicit RGB threshold keeps the bright
orange glyph cores while excluding the surrounding bloom and cockpit detail.
It is the sole preprocessing path, not a retry or a second observation.

The Rule selects `ocr/hud-english-w480`, backed by the pinned
`ppocrv5-english-mobile-rec-onnx-official-w480` artifact on the resident
DirectML worker. The recognizer preserves the ROI aspect ratio, right-pads its 480x48 model input,
and decodes both the unrestricted character sequence and a sequence restricted
to CTC blank plus digits `0` through `9`.

The selected text is the constrained candidate. Raw and constrained text,
confidence, and their confidence margin remain in `decoding`; this Action does
not claim that a forced digit candidate is reliable. The separate ship-speed
classifier owns that fail-closed decision.
