# Verify keyboard panel, stash selection and layout

Check the 2560×1440 Steam foreground and native HUD. Distinguish the
keyboard sheet and stash by their title strokes. Discovery requires the
full pinned list with one selector. Require the fixed 840-pixel edge and
black gutter at the grid boundary before classifying a regular grid.
The selected four-square gold icon with its central cross identifies a quad
page even when all intermediate dividers are underneath equipment.
For grids without this icon, survey the left, right and top edges.
Repeated 35-pixel subdivisions (at least eight on one axis) indicate quad.
A 70-pixel grid needs at least five column and two row dividers and at most
one intermediate hit per axis. Inconclusive geometry stays UNSUPPORTED.
Read the title, HUD, pinned selectors, type icons and all requested
signatures in one native batch. Discovery uses eleven rectangles totaling
65,360 pixels. Bounds include only the column of type icons next to the
pinned selectors, excluding player-supplied tab names. A missing, shifted
or truncated rectangle invalidates the batch. Every later verification
needs its own fresh frame.
Require independent grid, currency or gem-row evidence or the repeated
rail signature of a special page. Section numbers identify active buttons
on the three- and five-section layouts.
The waystone tier overview counts as one section. Unsupported layouts have no
implied item count. UNKNOWN never authorizes input.

Use {} for discovery and after any page transition. Only for a known
currency, gem or special page that has stayed selected, verifyLayout checks
the specific signature again without probing unrelated layouts. These
checks read only the first 32 pixels of the index strip, which contain
the complete selection and frame tests. Discovery and normal/quad checks
retain the full 52 pixels, including the quad mark. A missing
signature fails. Still read the title, fresh signature and pinned list,
then require the caller to compare the PID, row and tab count.

The single-page scanner can explicitly verify NORMAL or QUAD, including
when the index is closed. A closed index returns zero for both selected
and tabCount and requires independent pitch evidence. A visible but
ambiguous index is an error. A different type fails before any hover.
