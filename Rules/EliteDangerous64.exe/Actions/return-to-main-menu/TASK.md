# Return to the Elite Dangerous main menu

This interruptible linear Streaming Action owns the complete return from the
cockpit, pause menu, or Exit menu to the main menu. It never selects Quit to
Desktop, Continue, a play mode, a ship control, or an FSD control.

Two internal fixed reference-density resident PP-OCR Actions read the left
menu and the central Exit cards. Exact trusted RESUME, SOCIAL, OPTIONS, and
EXIT identify the pause menu. CONTINUE with GAME EXTRAS and OPTIONS identifies
the main menu, as does CONTINUE with SOCIAL, OPTIONS, and EXIT. EXIT TO MAIN MENU together with QUIT TO DESKTOP identifies the
Exit cards. The Action clicks only one unique exact EXIT or EXIT TO MAIN MENU
text box measured in the current frame. It does not infer keyboard focus or
replay directional counts. If no complete or partial menu label set is visible,
the existing independent `cockpit-hud-presence` Action must confirm PRESENT
before the binding-resolved PAUSE may be sent once. Partial or ambiguous menu
labels never toggle PAUSE.

Each transition is observed before the next click. A selected Exit card is not
completion: two distinct current captures containing the an accepted main-menu
label set are required. An already visible main menu completes without input.
The 45-second total wait accommodates asynchronous menu transitions and delayed
logout; UNKNOWN evidence never authorizes a click. An unrecognized confirmation
dialog, missing labels, ambiguity, a child error, or cancellation fails
explicitly rather than choosing another option or claiming the ship is safe.

The stream preserves phase, observed menu state, capture time, exact clicked
label and reference coordinates, command count, and confirmation count.
COMPLETED proves MAIN_MENU visually; it does not prove docking or physical
safety inside a running game. No key is held beyond a finite child invocation.
