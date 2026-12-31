# Verify keyboard panel, stash selection and layout

## Guild stash

Only explicit stashKind GUILD enables horizontal tabs. Check the keyboard 公會倉庫 title, complete centred green tab row with 80 px pitch, terminal plus, unique bright lower shoulders and loaded slot interiors in one native frame. Reject other themes, obscured titles, clipped tabs and ambiguous selection. An unready grid is UNSUPPORTED on discovery and fails layout verification. Default personal detection never authorizes the guild title.

## Personal stash

Check the 2560×1440 Steam foreground and native HUD. Report inputMode
from the keyboard sheet or stash title, or the life orb on an unobstructed
HUD. The right side of the orb is red for keyboard and blue for controller.
An ambiguous orb gives UNKNOWN and cannot authorize a key or click.
Distinguish the keyboard sheet and stash by their title strokes. Discovery requires the
full pinned list with one selector. Require at least 35 warm samples
and three bright stroke samples in each half of the selector. At least five
of six centre samples must be dark. Require paired warm strokes directly
above and below the channel in at least five of nine columns. Two complete
selectors still fail, even when one matches the requested page. Background
fire through the translucent gutter can satisfy the warm count alone. Check dedicated page controls first, including
the seven currency illustrations, four gem category icons and active section
buttons. The lower free area of Currency cannot verify a Quad page.
For ordinary tabs sample three full-width strips inside fixed slot positions.
Match the local relief of regular or quad artwork with a brightness offset.
When items cover the artwork require the selected plain or premium icon
or the four-square Quad icon with a contrasting cross, loaded item evidence
in all three strips and no conflicting motif. Without a type icon require
independent interior motifs. Inconclusive evidence stays UNSUPPORTED.
Read the title, HUD, pinned selectors, type icons and all requested
signatures in one native batch. Discovery uses eleven rectangles totaling
62,592 pixels. Bounds include only the column of type icons next to the
pinned selectors, excluding player-supplied tab names. A missing, shifted
or truncated rectangle invalidates the batch. Every later verification
needs its own fresh frame.
Section numbers identify active buttons
on the three- and five-section layouts.
The waystone tier overview counts as one section. Unsupported layouts have no
implied item count. UNKNOWN never authorizes input.

Use {} for unrestricted discovery. For an expected HUD or character sheet
use verifyPanel, reading only the title and life orb. Require the requested
panel. An unexpected stash cannot be classified using this smaller sample.

On a pinned page the navigator may supply expectedTab with index and count.
Read every selector through the expected bottom border, with the full title,
HUD and required layout signatures. Reject a missing or premature bottom
border, wrong selection or duplicate selector. When checking grid type, read
the selected row's complete icon separately in the same batch. The coordinates
are sampling hints only. Never accept tab identity from the request.

Only for a known
currency, gem or special page that has stayed selected, verifyLayout checks
the specific signature again without probing unrelated layouts. These
checks read only the first 32 pixels of the index strip, which contain
the complete selection and frame tests. Without expectedTab, discovery
and normal/quad checks retain the full 52 pixels, including the quad mark. A missing
signature fails. Still read the title, fresh signature and pinned list,
then require the caller to compare the PID, row and tab count.

Only a pinned GEMS_VISIBLE verification may request gemViewport. Keep
the four category icons in the same frame. Each packed group starts with
a gem. Use two interior colour samples and a centre artwork sample inside
that first item to locate the vertical extent of the occupied backing.
Require 60–61 pixels of height, all 61 at a clipping boundary, and
contrasting icon content. Consume each confirmed span once. A patch inside it cannot start a
second row with a fragment from the next group. Reject unaccounted interior backing, gaps and
steps outside 64 or 107 pixels with one pixel of raster rounding.
Return the measured
native centres in gemRows. The grid must independently verify them before
any hover or wheel input. This mode stays within the discovery pixel limit.

The single-page scanner can explicitly verify NORMAL or QUAD, including
when the index is closed. A closed index returns zero for both selected
and tabCount and requires independent slot artwork. A visible but
ambiguous index is an error. A different type fails before any hover.

Pinned failures retain SNAPSHOT_TAB_CHANGED. The message records the frame
time, expected index/count, observed selector and count, reason and row.
TOP_RAIL, SIDE_RAIL and BOTTOM_RAIL identify missing rail evidence. The
first side gap or second selector is reported in row. Zero means unavailable.
DUPLICATE_SELECTOR reports the first candidate in selected. NO_SELECTOR,
WRONG_SELECTOR and TAB_COUNT distinguish a missing marker, a different
marker and an early bottom. A missing bottom within the bounded crop cannot
establish how many more tabs exist. Partial measurements never verify a tab.

Only gemViewport may opt into probeSideRail. With a visible top rail,
a broken side rail, no bottom and exactly one matching selector candidate,
return UNKNOWN with obstructedRow, zero selected and tabCount, and no gemRows.
This result cannot authorize input or supply grid geometry. All other pinned
checks remain strict. Each invocation reads one resident WGC frame.

entryPatch=true is an entry-only fallback when the personal deck is
hidden or unavailable. Require six 6×6 header patches to agree with the
panel classification. Ambiguous evidence cannot establish a HUD.
