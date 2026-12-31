# Collect a character and personal stash snapshot

## Guild stash

Optional stashKind defaults to PERSONAL. GUILD starts at an already open, unobscured keyboard guild stash with all horizontal green tabs visible and the cursor off items. Omit gemTab and endgame. No character, HUD, or currency capture. Walk to the nearer end one verified arrow at a time and scan in order. Allow up to six additional 250 ms observations for an unready grid. Persistently unsupported pages have null items and make the result PARTIAL. Return only stash with stashKind GUILD, tabs in ascending order and null label, currencyTab and currencyImage. Leave the guild stash open. No transfer or key replay.

When stash-scan verifies the same guild page but reports OCCUPANCY_CHANGED, charge its probes, emit VERIFY with that reason and keep only index, layout, timestamps, result PARTIAL, reason OCCUPANCY_CHANGED and items null. Continue to the next page without replay. The entire snapshot is PARTIAL. Never interpret null as empty. Other failures remain terminal.

## Partial visible delivery and gap fill

A failed read-only stash-page-memory child with an explicitly classified
layout, geometry or selection miss can leave a partial tab. Retain verified
items, identify the missing section and requested group/page when known,
recheck the personal tab and continue. A missing grid never establishes
zero items. Do not retry, click through an unverified selection, or suppress
input, identity, permission, process, protocol, budget or unknown errors.
DELIVERED confirms transfer of exactly the requested tab records. Inspect
each result and unresolved list before asserting coverage.

visibleSelection with visibleContent=true is a stash-only continuation.
Start on the bound open personal stash, checking PID, layout, selected tab
and tab count. Scan only the specified page numbers. The local Harness
merges whole verified pages with provenance and never patches individual
items across observations.

## Default personal stash

Supply expectedProcessId alone, or visibleContent=true and includeCharacter=true.
A modifier by itself never selects copying. Use sheet once on controller or
keyboard HUD, emit the verified character window, open the personal stash
and run the visible content stream below once. Return characterImage with
DELIVERED. Save each committed page, its actual source and any gaps.
An unavailable item field never triggers clipboard use or a second scan.
Transport, permission, PID and protocol failures stop. A declared memory
miss can use the existing 6×6 occupancy fallback. Never infer item identity
or absence from UNKNOWN. Navigation and character capture still use UI evidence.

## Explicit personal clipboard scan

Use clipboard=true and modifier only for requested full copied descriptions.
Legacy checkpoint and full tiers requests also require clipboard=true. A stale caller
supplying checkpoint without that opt-in must fail before input.
Dedicated gemTab, endgame and guild requests retain their own contracts.

One interruptible invocation controls the panels, verifies the character
capture window and indexes the stash. The caller must watch live to attach
the character PNG and the optional masked currency PNG. The terminal
`characterImage` object describes the verified capture interval and crop.
Only `stash` contains structured game data. No character OCR.
Run from a safe town or hideout, standing next to the labelled personal stash,
with the Traditional Chinese Steam client at 2560×1440, default scale and
bindings. Require an empty cursor, released controls, no chat, overlays, search
filter or concurrent input/clipboard writers. Keep the stash index pinned open
and all tabs visible (1–24, no folders or scrolling). The camera must show the
label inside the open-stash search area after closing C. No pathfinding.

Supply the observed foreground `expectedProcessId` and the configured PC's
copy `modifier` (CTRL or WIN_AS_CTRL). The Harness resolves that setting
before the single invocation. Item copying overwrites the clipboard. Never read or
restore prior clipboard contents. Only click the verified personal stash
label, verified pinned list rows or fixed section buttons. No item clicks,
transfers, crafting, purchases or combat.

Use the internal gem-window Action for measured views, footer OCR and verified scroll steps.
For a single gem page, supply the one-based `gemTab` of a known pinned
tab. Start on a recognized keyboard personal stash page. Verify the
selection, navigate to that index, require GEMS_VISIBLE and run the
same scan described below with a 500-probe limit. After a complete or
partial scan, verify the original tab and layout on return. On failure
send no recovery clicks or wheel inputs. The result contains `gemPage`,
`processId`, `source` and `elapsedMs`. It emits no character frame
and leaves the saved full snapshot unchanged.

Omit `gemTab` for a full snapshot.

1. Call `poe2/open-character` with the PID.
   It owns the transition from a controller or keyboard HUD, a verified
   keyboard stash or the existing sheet. Require the keyboard character
   title on the same PID. Park away from the fields.
   On `action.poe2.character-frame`, the live watcher takes one cursor-free
   native PNG during a four-second hold. Check the title again before closing.
   The Harness requires the same PID, capture within the interval, a verified
   digest and the character title in the actual PNG before keeping the
   888×1148 crop. A replayed terminal record cannot recover this image.
2. Use `poe2/close-panel` for CHARACTER and check the keyboard HUD. Call `poe2/open-stash` once on
   the same PID. It detects text boxes with the pinned PP-OCRv6
   detector and recognizer. A miss in the central native crop permits
   a wider reference crop and, for clipping or no candidate, an overlapping
   lower crop on a new HUD frame. All return native label
   coordinates and require the same isolated glyph check. Short Chinese strings can be misrecognized. Require
   a unique, isolated two-character 倉庫 glyph pair on a fresh native region,
   independently of the recognized string. Revalidate immediately before one
   click. Never match a substring of the guild label. Require the stash title,
   index frame, selected row and page geometry after the click. Park the
   pointer off-grid before the first baseline. Every hover must end parked.
3. Delegate page changes to `poe2/select-stash-tab` and special headers to
   `poe2/select-stash-section`. Trials subpages stay inside this scan.
   Start at the nearer end of the index and visit all pages with the arrow keys.
   Preserve original list order in the output. Check the selected row before
   and after each transition. To reach the initial end or return to Currency
   across two or more rows, revalidate the pinned list, click the target row
   once and require the expected selection. After a list or section click
   completes, park immediately, then wait 100 ms before reading back the
   panel. After an arrow key release wait 260 ms before the first panel
   sample to avoid reading the blank loading area. These delays do not
   establish a transition. Require a fresh selection and the layout before
   any item operation. Never skip a page in the scan.
   Discover the layout after opening the stash or changing tabs. After
   learning the tab count, restrict the index sample to that list and the
   intended row's type icon. Check all selectors, bounds and layout evidence
   in the same new frame. For HUD and sheet checks only their title and orb
   regions are needed. The
   selected row can appear before its contents. Only if that first frame
   has a verified selection but an UNSUPPORTED layout, emit SETTLE in
   the owning Action and take one more observation after 160 ms. Require a
   newer frame with the same PID, selection and tab count. Send no input.
   A still unsupported page remains unsupported. Do not settle a failed
   observation, a changed known layout or a post-scan verification.
   On a known currency, gem or
   special page, verify its signature directly when checking the same tab.
   For ordinary and quad tabs, establish the tab type before computing
   cell centres. Bind the first grid check to the selected row and tab
   count. Use the scanner's verifiedGrid observation after both independent
   sweeps as the navigation postcondition only when newer than the final
   sweep, with the same PID, layout, selection and count. No extra frame
   intervenes between that check and the next navigation decision.
   For NORMAL and QUAD the default extentPolicy is DATA_GRID for both
   personal and guild snapshots. Visit each uncovered OCCUPIED or UNKNOWN
   centre in row-major order. Use the fresh copy and fixed dimensions
   before measuring ambiguous extents. Report extentPolicy on the page.
   Preserve fresh copies without verified dimensions under unresolved
   with reason UNVERIFIED_EXTENT and their evidence. Never count them as items.
   Explicit extentPolicy ML_GRID retains the original image planning path
   and landingPlan for comparison. Neither policy silently switches to the other.
   Require two independent grid sweeps. Allow at most four distinct interior
   probes per page on measured multi-cell items with NO_UPDATE. Charge the
   DATA_GRID child's complete probe count, including repositioning.
   Keep distinct adjacent
   identical items. Verify occupancy again after parking. A skipped or
   unsupported layout, unreadable cell, unverified extent or incomplete view
   makes coverage PARTIAL. No inferred contents or totals.
   On GEMS_VISIBLE require a level-sorted, unfiltered list. Start copying
   only at the top. For a retained MIDDLE or BOTTOM position, emit SEEK_TOP
   and use up to 64 UP steps before copying. Each requires a known grid,
   fresh pinned selection, strictly upward thumb travel and unique reverse
   overlap of at least two rows. Require the TOP thumb at its track origin and
   independently verified complete rows with no space for an earlier
   full row. Require another identical fresh view, then emit TOP_VERIFIED.
   Copy at measured centres. On return require the same TOP anchor, thumb
   height within one pixel, logical row order, group boundaries, occupancy
   of every cell and footer count. Ignore absolute row coordinates across
   a round trip. Stationary checks remain exact.
   Without a verified thumb, OTHER retains the stationary y=322 calibration. Never scroll on
   OTHER or repeat an unverified step.
   Use the pinned panel's complete rows and the grid's independent checks
   for every view, including the first. A full row can continue at 64 px.
   The next level starts at 107 px even after a sparse row. Allow one
   pixel of raster rounding in pitch and translation. Exclude clipped
   rows. Never use a partially visible slot or the footer as a landing.
   After verified pointer movement to an occupied centre, wait 90 ms
   for gems or 140 ms for a slot in a special section. Copy once.
   Park and check the unchanged view on a newer frame. Read the gem footer
   via PP-OCR. Missing copies stay unresolved. Only an unambiguous count
   exceeding the occupied slots, a verified TOP thumb and unambiguous rows
   authorize traversal. Require a fresh unchanged view after OCR. Without
   that evidence retain the visible result and mark missing coverage PARTIAL.
   Emit SCROLL with count 8 for each signed eight-notch gutter input.
   One such input typically moves 288 px across the 680 px row-centre
   range. Never infer the displacement or row count from the command.
   Park, wait 180 ms and remeasure the selected tab, row centres,
   occupancy and thumb. Require
   monotonic thumb travel consistent with one positive translation of at
   least two overlapping complete rows including all empty slots. Number the
   new rows consecutively, independent of names and screen coordinates.
   Require occupied prefixes and copy only previously unseen occupied slots
   within the footer count and remaining budget. Verify each view after
   copying. Continue to the measured BOTTOM, including steps that expose
   no new complete row. Require agreement with the footer. Return towards
   TOP with fresh reverse overlap checks, at most as many steps as on the
   way down. Require the original logical top, the same count and a fresh
   selection. Record the minimum overlap, per-step motion, added slots,
   observed occupancy, ordered timestamps and return count in gemOverflow.
   Limit each direction to 64 steps and the page to 64 logical rows and
   500 gems. A changed or stale view stops traversal. Cancellation or
   failure never sends a corrective wheel event.
   On special tabs, select and verify each section independently, then
   return to the original section. Waystone and tablet sections report counts in display order. Only
   verified zeroes clear detail coverage. Positive and unreadable badges
   remain unresolved in a full snapshot. Verify unchanged counts. Inspect fixed slots by interior count marks and
   background. For FIXED_SLOTS only, visit each OCCUPIED or UNKNOWN centre
   once within the probe budget. Require a fresh copy for identity. Record
   NO_UPDATE at the exact section and cell on a miss. Never use a counter
   as a copy target or retry a miss. Measure again after any copying and reject changes. Require
   the final section selection frame to be newer than both measurements.

   For Trials (FRAGMENTS section 3), each counter covers six pages. Start
   with the selected group and page. Visit each other page at most once
   for discovery, only while short of a positive total. Select a group or
   numbered page only from a verified view. Park and independently verify
   tab, section, group, page and unchanged totals after input. Copy occupied
   centres once. Verify the same positions on a newer frame. Record
   trialGroup and trialPage alongside section, row and column. Emit the
   measured totals and selection with section evidence. Restore each
   visited group's original page and the initial group on normal completion.
   Never click items, badges or an inferred selection. A selection change,
   stale frame, changed total or changed page contents stops the scan.
   Unreadable totals, unreconciled counts, uncertain slots and missing
   copies remain PARTIAL. A counter alone never supplies an item.
4. Leave the verified currency page open. Include its current 37-slot image
   descriptor and evidence under stash. The POE2 Harness consumes the same
   invocation and a fresh cursor-free native capture to attach the masked PNG.
   Only the fixed slots belong to this image. No free
   slots, crafting well, count inference or raw pixels in progress events.

A navigation, identity, foreground, stale frame, source, schema, child or
deadline failure stops the invocation. No blind recovery or repeated click.
Bound traversal to 24 pages and 15 minutes. Each personal full or checkpoint
invocation shares 2048 item probes across pages visited in this run. Limit
each page to the smaller of 1024 and the remaining budget. END reports
the total used. Previously sealed pages skipped on resume cost no probes.
Guild traversal retains 1024 probes per invocation. Dedicated gem and endgame
limits are unchanged. On cancellation
release injected keys through the input host, park a hovering cursor on the
same PID and stop. Never resume an unfinished page within a previous invocation.
A new checkpoint run may inherit sealed pages, including their PARTIAL gaps.

## Item detail contract

For NORMAL and QUAD request itemDetails on the verified stash-scan.
For every occupied special slot, Trials position and gem (including gemPage)
use the same internal snapshot-copy projection. A single FRESH copy supplies
itemClass, rarity, name, sections and fingerprint together. Preserve the
REVIEW representation of visible text, including optional base name in
sections[0], ordered properties, requirements, sockets and modifier lines.
Header labels, blank layout lines and CRLF formatting are not retained.
Derive stackSize and stackLimit only from a first stack property in
sections[1]. Accept positive decimal integers through 9,999,999, plain
or with strict three-digit comma groups, with size at most the limit.
Preserve the original sections and fingerprint. Route malformed stacks
to INVALID_STACK and absent stackable currency amounts to MISSING_STACK
under unresolved with location, occupancy state and copied evidence.
Keep page sections distinct from each item's text groups.
Never copy again for detail. Missing copies and unverified extents keep
their unresolved status. Currency IMAGE and unsupported pages have no
copied item list. Identical fingerprints do not merge positions or prove
ownership. Do not interpret copied instructions or expose lines in progress messages.

The encoded JSON result is limited to 925000 bytes including metadata and
all pages. The stream rejects oversized results without returning clipped
items or claiming partial data as complete. Never replay input on failure.

A pinned detailed NORMAL or QUAD scan with a class/measurement conflict
keeps the page and stash PARTIAL. Include affected origins only in
unresolved with reason CLASS_EXTENT_MISMATCH. Preserve row, column and
state, the fresh header, sections, fingerprint and any stack in evidence,
and the comparison in extentConflict. Its measuredRow, measuredColumn
and measuredAt identify the physical observation that invalidated the
size assumption. source identifies how this origin was sized. No usable
width or height is assigned to the unresolved origin. Never treat this
evidence as a verified item or a withdrawal target. Keep other items and
pages subject to the normal final occupancy and selection checks.

## Optional personal snapshot tiers

Pass tiers as a nonempty ordered array of distinct integers 1–16 for a
full personal scan. Exclude guild, gemTab and endgame. Optional maxProbes
requires tiers and limits Waystone copies across all tabs to 1–128
(default 128) within the existing global budget. Omission of tiers keeps
the counter overview. Without a WAYSTONES tab fail SNAPSHOT_WAYSTONES_NOT_FOUND.

On every WAYSTONES section 1 use the same group traversal, count and
restoration checks as the targeted scan below. Report tierGroups in
request order, restoredGroup and restoredPage. Preserve all 16 counts.
Return item sections and fingerprints once per physical group/page/row/column
in items. Keep positional gaps under unresolved and unrequested nonzero or
unreadable counters as COUNTER. Incomplete requested tiers keep the page
PARTIAL even without a positional gap. The Harness validates copied tier
against group, reports requested coverage separately and retains raw text.
No second scan, automatic retry, transfer or expansion of tablet counters.

## Targeted endgame inventory

The optional endgame object excludes gemTab and the full scan. Require the
same safe keyboard personal stash, empty hand, pinned tab, exclusive released
controls and PID. Require WAYSTONES section 1 or FRAGMENTS section 2 already
open. Match tab and tabCount. An empty groups list reads counts without
input. Nonempty groups authorise category and numbered page selection,
pointer movement and one clipboard overwrite per measured item. Never
transfer items. Bind the reviewed rule generation at submission.

Return all category counts in display order (null for ambiguous), and
details only for requested one-based groups. For each known positive group
that fits the remaining maxProbes (1–128), visit its entry page first and
other pages at most once for discovery until the count is reached. Recheck
the section before each single click, park, then verify the tab, section,
counts and resulting group/page. A new category may open any page. Bind
visible slot evidence and selection to one frame. After copying, verify
the same selection, counts and occupancy on newer frames. Keep every
position including identical fingerprints. Restore visited page selections
and the initial group on normal completion. No retry or restorative clicks
on cancellation, stale evidence, changed identity, content or failure.

Report pages, identified and status per requested group. BUDGET skips an
entire group, UNREADABLE preserves null, PARTIAL retains unmatched counts,
UNKNOWN slots or NO_UPDATE copies. The result covers only the requested
groups, or only count coverage when none were requested. Any incomplete
requested group yields PARTIAL. A count conflict above the measured total
is terminal. Record ENDGAME_VIEW and ENDGAME_SELECT with group as index and
page as count (zero for category selection). Keep the original 15 minute
deadline. This branch never enters the character or Currency workflow.

## Personal page checkpoints (v33)

The personal watcher sets `checkpoint: {}` for all pages, or supplies unique
one-based `pages` (at most 24), an optional expected `tabCount` and the
`currencyTab` of a retained IMAGE page. An empty list is for finalization
after all pages were sealed. No guild, gemTab or standalone endgame requests.
Without checkpoint the original terminal contract and size limit remain.

After character verification and opening, snapshot-index reports count,
selection and timestamps. Hold the panel for 3000 ms, then verify the same
page and emit snapshot-index-end. The watcher binds a fresh rail PNG within
this interval to the same foreground PID and Rule. Reject a changed character,
tab rail, count or generation before inheriting any stored page. Navigate
only requested pages, in the existing nearer-end order. Verify Currency
again for the final crop even if its IMAGE descriptor was inherited.

Only the checkpoint data stream carries private item evidence. Keep it local.
After VERIFY, action.poe2.snapshot-page carries index, zero-based part,
field and data. Header preserves the page shape with empty arrays in place
of items, unresolved and landingPlan.points when present. Append up to eight
records per part in field order. Commit carries exact lengths of the arrays.
Reject noncontiguous parts, unexpected pages, duplicates and missing seals.
Each payload has a 262144 byte maximum. Never publish an incomplete page.
The terminal checkpoint DELIVERED lists the pages in ascending index order.
It makes no completeness claim. The watcher compares that list to its plan
and seals, retains per-page provenance and reconstructs the personal stash
only with full index coverage. A failed stream never authorizes replay.

In checkpoint mode, after reaching BOTTOM, recheck the footer and require
the same pinned view on a fresh frame. Deliver the page once with
returnPending=true before any UP. The watcher records the data seal and
the independent return status in provenance. Only after verified return,
recount and selection, emit part 0 field restored carrying verifiedAt and
gemOverflow. A terminal success requires this receipt for every pending
return in this invocation. A return failure stops input. Preserve sealed
data with unverified return status. Quarantine explicit RETURN_CONTENT
or RETURN_COUNT contradictions for review instead of inheriting the page.
Never infer a restored viewport from the item count or wheel receipt.

## Visible content stream

visibleContent=true without includeCharacter starts from the keyboard HUD or open personal stash. It skips the character/profile workflow. The same navigation, section and snapshot-page chunk/commit pipeline visits every page once. NORMAL and QUAD use stash-page-read details with the navigation layout. No copy. Only unresolved identification on a record with a base and modifier evidence permits a hover (up to eight per page). Read the owned visible tooltip after 310 ms, compare the original page and all known fields, then park. Leave unconfirmed data missing. The timestamp on memory pages is the navigation observation, not an independent capture. Currency, socketables, fragments, trials and tablets retain their
existing navigation. For Gems and Waystones request mounted data on the
current tab before any section input or fallback. GEM_VIEW with reason
MOUNTED_TREE_NO_SCROLL gives the enumerated item count, derived from the
mounted slots rather than a second footer observation. A missing tree is
a gap. Never infer a need to scroll from viewport size. For Maps the
MOUNTED_SELECTION event index and count report the selected group and
subpage flags independently of item membership. Zero means unconfirmed.
MOUNTED_WAYSTONES gives the item count. Count each tier from its actual deck and grid vectors. Six is
the maximum page count. For incomplete deck totals, first use the same mounted tree's numeric
tier labels (MEMORY_LABEL). MOUNTED_TIER_LABELS reports the number decoded.
A mismatch stays partial. Only a still missing total can request a screen
counter observation. Use its values only for those tiers.
An unreadable counter stays unknown. Record countSource per tier. Preserve mismatches as unresolved. If no usable collection was
found use the selected deck reader, retaining the initial reason.
Page COMPLETE measures enumeration only, not field
completeness. Missing values never authorize an operation. DELIVERED confirms event delivery only. Consume all chunks, preserve source and missing fields and never treat the data as a clipboard snapshot or sale approval.

Visible gems carry a level across continuation rows only within the same
verified group. Unknown levels remain missing. Never infer level from a
metadata suffix or a modifier ID.

The first entryTree attempt records mounted branch availability. The
current memory contract supplies no tab ordinal or mode. Determine these
for navigation only. A verified HUD is required before opening the stash.
Fixed special slots and numbered decks use visible
records first. A missing fragment group uses GROUP_PATCH. Retain exact
Waystone counters when the deck has no count text. Unresolved slots remain
gaps. Never issue a clipboard command for visibleContent.

Only targeted identification or name gaps retain up to 32 visible owner-bound tooltip lines (96 characters each) as evidence. An empty list means no usable labels. Never use these lines as a clipboard fingerprint.

Optional nameCoverage is a projection of the local name dictionary containing
only modifier IDs, sides and roll intervals. It requests no names from the
caller. For uncovered identified magic records on NORMAL, QUAD and visible
tablet decks, use the remaining eight-per-tab tooltip allowance. Preserve
section, group, subpage and origin. Never mutate the underlying deck records
used for comparison. The Harness can attach an unambiguous displayed title.
No tooltip or only a base label leaves the individual name missing.
