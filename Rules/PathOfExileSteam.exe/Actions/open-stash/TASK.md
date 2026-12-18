# Open the personal stash

Use the current Steam `expectedProcessId` only beside a visible personal
stash in a safe town or hideout. Require the default Traditional Chinese
2560×1440 UI, pinned tab list, empty cursor, released controls and no
overlays or concurrent input. Use observe-ui to reject a backpack at entry
and before the label click. From a controller HUD delegate the switch
to `poe2/ensure-keyboard-ui`. An already verified keyboard personal stash
returns its observed panel and a null label without another click.

On the keyboard HUD locate at most twelve candidate boxes in the native
640×408 region at (960,280) with the pinned PP-OCRv6 DirectML models.
Require one isolated 倉庫 glyph pair. Ignore recognized spelling for
selection. Report the observation number and counts of detected regions,
eligible boxes and verified labels. If zero labels pass while the camera
settles, wait 300 ms and verify a newer keyboard HUD before a new detection.
Allow at most three observations. Discard all prior candidates. Stop on
multiple matches, a stale frame, changed foreground, mode or panel, or any
child failure. An empty final observation reports no verified label.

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

After the one click, only a still visible keyboard HUD allows two additional panel reads, 200 ms apart. Never reissue input.
