# Close the Elite Dangerous Galaxy Map

This internal finite Action owns closing the Galaxy Map and confirming the
forward cockpit view. Current Status.json `GuiFocus=6` authorizes one left
click on the calibrated exit icon at reference coordinates `(98, 1005)`.
System labels can overlap the Galaxy Map header, so map focus comes from
the game's current interface state. The route Action still uses exact visual
names to identify the selected system.

If Status reports the left panel (`GuiFocus=2`), the Action confirms the
visible Navigation tab and calls `close-left-panel`. The final postcondition
requires two distinct cockpit HUD captures, each preceded by
`GuiFocus=0` and an absent left panel. The already restored cockpit needs the
same evidence and no input. Unavailable or stale focus supplies no control
authority. Completion reports the initial and restored Status timestamps.
