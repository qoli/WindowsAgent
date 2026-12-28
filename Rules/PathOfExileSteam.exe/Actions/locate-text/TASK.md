# Locate text in one keyboard UI crop

Read only. A finite composite captures exactly one declared PP-OCRv6 DirectML
region on the expected Steam PID, 2560×1440. NAMEPLATES covers the upper HUD (768,32,832,304),
LOWER_NAMEPLATES the lower right HUD (1920,912,640,240),
DIALOGUE the central dialogue (1080,480,640,512), STASH_LABELS the central hideout labels.
Input targets are distinct nonempty labels. Compare whole labels after removing
whitespace and folding supported Chinese variants. Return the observed lines
with absolute native bounding boxes and centres, recognition and detection
confidence, region name, frame timestamp and PID. Each target has one result in request
order. FOUND requires exactly one in-bounds confident match. MISSING, AMBIGUOUS
and UNCERTAIN have no selected box. No input or implied click permission.
Callers own domain layout, freshness across observations and any click.
Incorrect model, frame identity or crop is a terminal failure.

DIALOGUE uses reference sampling. A unique short choice is always recognized
again on the same frame with the w480 line profile to preserve aspect ratio.
Only the refined text and confidence are used for that box (refined=true).
All returned geometry is native. Other regions use native sampling.

In every crop a single matching box touching any image edge is UNCERTAIN.
For example, a clipped 公會倉庫 may leave only 倉庫 visible. Keep all lines
in the observation. Multiple matching lines remain AMBIGUOUS even if one
touches the edge.
