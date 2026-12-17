# Ensure the mouse and keyboard interface

Use the fresh foreground Steam `expectedProcessId` in a safe town or
hideout with the Traditional Chinese 2560×1440 default UI and bindings,
released controls, empty cursor and no dialogs, overlays or chat.
Start on the unobstructed HUD, keyboard character sheet or verified
keyboard personal stash. Use observe-ui at entry to reject a visible
backpack and close-panel for the optional stash dismissal. No input on an unknown panel or input mode.

By default leave a verified keyboard UI alone. From a controller HUD
press C once, verify the keyboard character title, then press C once
to close it and require a keyboard HUD. Mouse movement alone does not
establish keyboard mode. With `openCharacter: true` finish on the verified
keyboard sheet for a snapshot. In that mode only, Escape may dismiss
one verified personal stash before checking the HUD and opening C.

When C switches a controller HUD to keyboard, the client can temporarily
hide all UI. After that one press, observe at 750 ms and then at 500 ms
intervals, at most 30 samples within 15 seconds. Only HUD or an unclassified
frame can be transient here. Publish the observed panel, mode, timestamp
and elapsed time while waiting. Send no further input until the keyboard
character title is verified. A stash or wrong mode on the sheet fails.
Keyboard-only transitions keep their direct panel check.

Publish commands and the observed result. Every observation must be a newer
resident WGC frame on the same PID. Cancellation, stale evidence, an
observation failure or an expired wait stops the Action. The host releases
each bounded press. Never repeat a key or close an unknown window.
No clipboard or item input.
