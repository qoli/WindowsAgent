# Read item containers and owner-bound tooltips from memory

Bind the current Rule process and expected PID to a unique state reference
in the mapped x64 executable. For stash and backpack read the two fixed
keyboard and controller paths. A missing branch is not a failed memory read.
A complete branch needs no visibility proof. If both are populated, use a
unique layout hint to distinguish them. Reject unresolved ambiguity.
Check self references, child bounds, unique membership and up to 576 slots.
Recheck the container, entity, geometry and metadata before returning.
Never emit addresses, raw bytes or clipboard identities.

A read can describe retained data while the UI is closed. It cannot prove
the current selection or authorize input. The NO_VISIBLE_ITEMS status means
no bound items were found, including when no supported path is present.
NO_SIGNATURE and AMBIGUOUS_SCALE are also domain misses. Invalid pointers,
inconsistent results and Observer failures are terminal. No retries.
One modules call, bounded PE headers, one scan of at most 300 MiB of executable
code, one RIP resolution and bounded batched reads within 1 MiB additional
budget. This profile is structural and requires live validation after updates.

## Visible surfaces and optional fields

Reject changes in membership, geometry, entity and metadata key. Page ordinal and ownership remain the navigation caller’s responsibility. Explicit layout uses its pitch. Automatic scale remains conservative. details=true follows only the bound entity’s component directory, Base localized display row, Stack, Quality, socket kind vector length and Mods. No socket child, unrelated UI subtree or unconfirmed modifier list is followed. Without an attached tooltip only verified identification value 1 permits implicit, explicit and enchant IDs and signed raw rolls. Read names from confirmed display words or literal labels only. Never infer tiers. Unread fields are missing. There is no atomic game lock. The 512-call, 301 MiB and 18 s limits apply across all reads and terminate on exhaustion.

Special pages bind to a single selected container. Currency and socketable
items use fixed slot centres in visual order. Fixed decks (including the
first fragment section) follow only active root, panel, slot and item nodes.
Require exactly one matching panel and recheck its identity after decoding.
PAGE_FIXED_PANEL reports visible child and matching panel counts.
Legacy selected-window reads filter inactive children before inspecting their bounds or
contents, including singleton groups and pages. Keep original child indices.
PAGE_SPECIAL_SELECTION gives the stage, requested index, visible and matching
counts. Never infer an empty page from missing or ambiguous selection. A
verified empty grid retains its own group and page. Recheck the selected
deck, page and grid identity even when no items are present. For legacy gem reads snapshot supplies an internal window from the
measured top and contiguous overlap. Read layout bounds to intersect that
window before following slot children. The canvas position alone does not
encode scrolling. Reject pitch, count or membership disagreement.  Read only bounded decimal counter text
for the visible fragment category bar.

For an explicitly requested SHOP quote, follow only the attached tooltip
owned by the requested slot. Validate ownership again after reading.
A missing corruption marker does not prove an uncorrupted item. Read gem
levels from explicit localized base labels or fully visible group headings.

entryTree reads the current personal stash branch twice without an ancestor
visibility probe. TREE_PRESENT proves structural membership only. TREE_MISSING
does not authorize opening anything. Neither supplies a tab ordinal.

mounted=true requests the current stash page's mounted collection. Do not
follow another cached stash page. For GEMS_VISIBLE enumerate the canvas
groups, their grids, slot owners and level headings including scrolled rows.
Use collection-local positions and require contiguous slots within each
group. Ignore viewport clipping and scroll position. For WAYSTONES retain
the original one-based tier and page indices of mounted grids. Report the
number of mounted grids per group in mountedPages. For each actual deck
with a grid for every page, mountedCounts totals its slot vectors, including
zero for an explicit empty deck. Missing decks or grids yield null.
Only when a total is missing, read the sibling tier bar's 16 quantity labels
as bounded decimals. Report tierCounts separately from the deckSizes and
mountedPages. Selection flags never supply a quantity. Report unique selection
flags separately as group and page, with zero for unknown. They never filter
items. Check for duplicate entities, membership or metadata drift. An
unpopulated collection alone does not prove an empty tab.

surfaceOnly=true checks only the selected surface chain twice. End at
a hidden ancestor without descending or reading any item. SURFACE_VISIBLE
does not imply input mode, tab ordinal or authorization. Multiple visible
decks, broken ancestry or a changed chain fail. NO_SIGNATURE remains a
domain miss. An empty special deck may retain its verified page counters.

For inspectFocused on a stash or backpack grid, read the grid's focus
reference at byte 832. Compare it only with slot nodes in this same vector.
Skip null entities while retaining each unbound row for drift checks.
Never follow a focus reference outside membership. Recheck the focus after
the read. For an unresolved focus do not guess from retained attachments.
The focusedAt coordinate describes memory focus, not evidence of rendering.
Raw tooltip lines can include inactive labels and alternate detail text.

For inspectAt on a NORMAL or QUAD slot, bind the tooltip to that
slot and reject changes. Only an exact visible base, two distinct signed
stat lines, the matching localized title and no unidentified warning can
resolve an ambiguous identification word. Recheck the word and visible
labels after decoding. A corruption marker is positive evidence only.
This observation does not authorize a transfer.

inspectAt returns up to 32 owner-bound tooltip lines of 96 characters each. Read labels twice and reject drift. An empty list means no usable labels. Never use these lines as a clipboard fingerprint.

inspectAt also accepts a backpack owner and a tablet owner
(FRAGMENTS section 2). Backpack resolution uses the same binding and
identification proof as stash. For identified magic items and tablet slots
return only bounded visible label evidence alongside the original records.
Recheck membership and metadata. No probing of other pages or item types.

With details, read the bound item's Base corruption status bit before
and after decoding. The current layout uses bit zero of byte 199, checked
against independent corrupted, unmarked and fractured examples. A changed
bit or conflict with an explicit status label fails ITEM_CORRUPTION_CHANGED.
Never infer corruption from fracture, identification, mod colour or a missing
label. Without Base, only an explicit standalone positive label in an already
requested owner-bound tooltip can resolve the field. Otherwise leave it missing.
No additional hover or visual observation is required. Revalidate this layout
when the game build changes.

visibleBag remains accepted for compatibility. Both backpack paths are
available for all content requests. No read needs a keyboard mode check.

For a BACKPACK surfaceOnly probe with visibleBag, report sideBag only
when the unique visible container matches the side frame twice. Read no
item vectors. This alone does not establish a stash on the left.
