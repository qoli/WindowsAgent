# Enter Solo Play from the main menu

This interruptible linear Streaming Action owns main menu → Continue → Solo
Play → loaded ship cockpit. It can also start at the Continue mode cards. It
does not leave an existing game, select Open Play or a private group, or send
ship controls.

The fixed left-menu OCR must uniquely identify CONTINUE and OPTIONS along
with GAME EXTRAS or both SOCIAL and EXIT before clicking the current CONTINUE
text box. The GAME EXTRAS path lets entry proceed when the other two labels
are unreadable. A separate
fixed reference-density resident PP-OCR region must uniquely identify SOLO
PLAY, OPEN PLAY, ARENA, and TRAINING before clicking only the current SOLO PLAY
text box. Each click invalidates its captured authority; neither click is
replayed. Partial, duplicate, low-confidence, or unknown labels authorize no
input. No alternate ROI, OCR provider, keyboard focus, or coordinate guess is
used.

Before input, the Action reads a bounded session Journal tail as a baseline.
Completion requires a newer LoadGame event whose GameMode is exactly Solo and
whose timestamp is no earlier than the captured Solo selection frame. A later
Shutdown invalidates that session. A new non-Solo LoadGame is a terminal domain
failure. An old Solo event cannot establish successful entry.

That session evidence must be followed by CURRENT Status.json with a source
timestamp at least as new as LoadGame, GuiFocus 0, and two distinct current
cockpit-HUD captures. The 120-second total window bounds asynchronous game
loading as well as menu transitions. Missing domain evidence waits within that
window; child, protocol, artifact, permission, or process errors and
cancellation remain terminal. No key or button is held across observations.

Events retain the phase, exact clicked label and current reference geometry,
capture/session/status timestamps, commanded count, and cockpit confirmation
count. COMPLETED proves a newly loaded Solo ship session. A failed invocation
does not prove safe logout; the supervisor must invoke return-to-main-menu.
