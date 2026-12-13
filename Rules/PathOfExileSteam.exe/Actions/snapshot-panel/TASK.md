# Verify keyboard panel, stash selection and layout

Check the 2560×1440 Steam foreground and native HUD. Distinguish the
keyboard sheet and stash by their title strokes. A stash must show the
full pinned list with one selector. Measure the row pitch at the right edge
of the grid before probing other layouts. Count horizontal rails by their
green contrast against the shadow, which survives both item tints.
Require independent grid, currency or gem-row evidence or the repeated
rail signature of a special page. Section numbers identify active buttons
on the three- and five-section layouts.
The waystone tier overview counts as one section. Unsupported layouts have no
implied item count. UNKNOWN never authorizes input.

Use {} for discovery and after any page transition. Only for a known
currency, gem or special page that has stayed selected, verifyLayout checks
the specific signature again without probing unrelated layouts. A missing
signature fails. Still read the title, fresh signature and pinned list,
then require the caller to compare the PID, row and tab count.
