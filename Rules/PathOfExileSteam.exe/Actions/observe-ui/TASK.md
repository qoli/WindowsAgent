# Observe the current panel, input mode and pinned stash selection

Read the keyboard title, HUD and pinned list via snapshot-panel. A verified
character or stash title takes precedence over a companion backpack.
Otherwise check both inventory rails in one same-PID batch at or after
titleAt. A unique rail identifies the backpack layout. Conflicting evidence
is UNKNOWN. NONE preserves the HUD or UNKNOWN. A rail cannot exclude an
overlay or another simultaneous panel. Never authorize input on UNKNOWN.

Use the current Steam PID, default 2560×1440 Traditional Chinese UI and
a settled, unobscured view. No input or clipboard access.

Optional verifyHUD requires HUD title and orb evidence. Skip selectors and
grid sampling only for this assertion. Still check both inventory rails.
A non-HUD title fails. Callers must require HUD and their input mode.
