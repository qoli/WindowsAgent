# Open the personal stash

Use the current Steam `expectedProcessId` only beside a visible personal
stash in a safe town or hideout. Require the default Traditional Chinese
2560×1440 UI, pinned tab list, empty cursor, released controls and no
overlays or concurrent input. Use observe-ui to reject a backpack at entry
and before the label click. From a controller HUD delegate the switch
to `poe2/ensure-keyboard-ui`. An already verified keyboard personal stash
returns its observed panel and a null label without another click.

On keyboard HUD use the pinned PP-OCRv6 DirectML models. First search
native (960,280,640,408). With zero verified labels, including clipped
text, wait 300 ms and require a newer keyboard HUD. Use stash-label-wide
for observation two. World labels have no panel-tree coordinates. Shift the wider search upwards to
native (760,136,880,528), sampled at 660×396 reference pixels. Scale the
box centre and dimensions by 4/3 before native filtering. Never mix
candidates across frames. If observation two has no candidate, or any
bottom clipping, use stash-label-low at (760,320,880,528) on the third
observation. Otherwise recheck the wide view for settling glyphs.
Keep the same 300 ms and HUD gate between
expanded attempts. A child failure, stale frame, changed process or
non-keyboard HUD is terminal.

Reject border-touching boxes, scores below 0.75 and native boxes outside
47–65 by 24–38 pixels. Check at most twelve eligible points per attempt.
Ignore recognized spelling. Require one isolated 倉庫 glyph pair.
CHECK reports attempt, native bounds [left,top,width,height], detection,
clipping count and edges, candidate and match counts, timestamp and reason. Multiple
verified labels are terminal. Do not issue input on exhausted search.

Recheck the HUD and both glyphs with newer same-PID evidence
immediately before a single PID-bound click. Never accept the suffix of
公會倉庫, a caller-supplied point or a prior frame.

Park off-grid and verify the keyboard stash title, pinned list, selected
row and layout on a fresh resident WGC frame. An unsupported page can
prove the panel is open but cannot prove contents. Report the panel and
label evidence. Keep label.capturedAt bound to the OCR frame,
label.verifiedAt to the final glyph check before the click and opened.capturedAt
to the confirmed panel. A click alone proves nothing. Stop on mismatch, cancellation
or failure. The host releases the button. No pathfinding, item clicks,
clipboard access, repeated input or compensating clicks.

After the one click park immediately off the panel, then wait 180 ms. Only a still visible keyboard HUD allows two additional panel reads, 450 ms apart. Never reissue input.
