---
name: poe2-snapshot
description: Read visible personal stash, backpack or Ange shop contents from memory (倉庫、背包、安潔商店). Checkpoint, resume or incrementally refresh personal stash pages (斷點續掃、增量快照). Read selected Waystone tiers (換界石階級) and modifiers in a personal snapshot, scan an open 公會倉庫 (guild stash) separately, or refresh the character, stash item descriptions and Currency snapshot in one stream, read saved item details for offline review, or count fixed Currency slots.
---

For targeted cut support or uncut gem lookup use [poe2-gems](../poe2-gems/SKILL.md).
No full snapshot is required.

# Read visible contents without clipboard access

The [visible page reader](scripts/poe2_visible.py) validates each delivery.
The [local name resolver](scripts/poe2_visible_names.py) checks modifier
ranges and slot-bound tooltip evidence. A base label alone leaves the individual name unknown.

For a read-only memory observation, use one command below from the checkout
root (Bash and Python 3.10+ with Pillow). Follow the live prerequisites in
[the guide](../../AGENTS.md#live-operations) and supply fresh matched capture
JSON on stdin. Check the installed catalog and foreground PID. Choose only
the requested surface. Start stash on the keyboard hideout HUD near 倉庫 or
with the personal stash open. The existing snapshot Action opens it if
needed and navigates all pages. For backpack, leave the visible 12×5 inventory open in either keyboard
or controller UI, including beside a stash. No mode switch or clipboard is
needed. Memory items are final. A 6×6 patch result describes occupancy only
and UNKNOWN never means empty. For shop, open the keyboard Ange management
page first using authorized UI Actions.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh snapshot --visible stash < frame.json
Rules/PathOfExileSteam.exe/Tools/harness.sh snapshot --visible backpack < frame.json
Rules/PathOfExileSteam.exe/Tools/harness.sh snapshot --visible shop < frame.json
```

### Partial personal stash and gap fill

Answer from sealed data immediately. Report coverage, missingPages, unresolved
section/group/page and reason. A failed selection gives no evidence of absence.
A recoverable read gap keeps earlier verified items and continues to the next
safe section or tab. Do not retry a click or automatically start a second scan.

To fill gaps only, leave the same personal stash open at the last selected
tab in the same process. Supply a fresh matched capture. Use the basename
of the private visible_content run directory.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh snapshot --resume-visible "$RUN" < frame.json
```

Sealed partial runs support the reviewed v48 to v49, v49 to v50 and v50 to v51 transitions
using the same command. The matching PID, seals and last tab still apply.
Gems report mounted slots through MOUNTED_TREE_NO_SCROLL. For Maps,
MOUNTED_SELECTION reports group and page hints in index and count. Zero
means unknown. Use countSource to distinguish mounted totals, in-memory tier labels (MEMORY_LABEL in v51) and screen counters for unresolved tiers. Check per-group coverage before claiming a tier is empty.

For the reviewed v47 to v48 migration of an interrupted special-page read,
append `--prior-run "$EVIDENCE"` with the basename of its private Rule tmp
directory containing terminal.json and timeline.jsonl. No manual edits.
The Harness checks the terminal, page seals, character crop and generation
pair. Other interruptions are terminal. A new observation replaces each
incomplete tab as a unit, including its child pages. It never re-reads a
complete tab. In the merged file segmentDelivered lists newly read tabs, inherited lists
the rest, and delivered indexes all tabs with per-page provenance. These observations
span invocations. Do not treat them as a simultaneous inventory or a fresh
character observation. The parent remains unchanged.

If the request includes asking prices and authorizes hovering visible
shop items, use `snapshot --visible shop --prices` with the same Harness
and fresh capture. This moves and parks the pointer without clicking.
Only confirmed tooltip prices are returned. Absence of a corruption marker
leaves the flag unknown. Gem levels require a visible level label.

For offline name enrichment, use trusted local POE2WAY zh-Hant database
HTML pages. The first command rebuilds the private dictionary. The second
creates a separate projection of a completed visible stash. Neither command
contacts the PC or a website.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh snapshot --index-names "$LOCAL_HTML_DIR"
Rules/PathOfExileSteam.exe/Tools/harness.sh snapshot --visible-names < stash.json
```

Future visible reads reuse that index if present. A derived name carries
nameSource and nameIndexSha256. Only identified magic items with every
explicit modifier ID, unique side and matching roll ranges qualify. Keep
unresolved titles absent. The projection cannot establish corruption,
ownership, fingerprints or permission to trade.

Read the returned json_path in private visible_content storage. Each committed
stash page is saved independently. On a full run the CHARACTER TITLE_VERIFIED
event saves character.json and its hashed character.png crop beside accepted.json.
If a later page fails, check the invocation, generation, PID and hash there.
This is character evidence only. It does not certify stash completion or update the profile. DELIVERED means transport succeeded.
Check coverage, source, attempts, unresolved and each item's missing list.
Normal and quad pages, bag and shop support memory items. A confirmed domain
miss permits only 6×6 screen occupancy votes there. Special tabs use the existing section, group and scroll navigation.
Slots on different sections, groups and pages are distinct. coverage tracks
enumeration and fieldCoverage tracks fields separately. A COMPLETE enumeration
does not guarantee complete descriptions. Missing names, flags and prices are unknown. Never
infer a price or an empty page from gaps. No item copy or transaction is
authorized. Only a separately authorized merchant-sell request may use a complete
memory page as structured identity. Never manufacture a fingerprint or sale receipt.
Stop on failure and retain the invocation and committed pages.

# Scan a guild stash (公會倉庫)

Use this route only for an explicit guild request. Read the
[live prerequisites](../../AGENTS.md#live-operations) and
[Action contract](../../Actions/snapshot/TASK.md). Verify a fresh native,
cursor-free PNG shows the open Traditional Chinese keyboard 公會倉庫 in
town or hideout with all green horizontal tabs visible, search clear and cursor empty.
If closed, ask the player to open it. Never substitute personal open-stash.

With exclusive input and clipboard use, pass the full capture helper
metadata once from the checkout root. The stream navigates tabs and
copies descriptions. It leaves the guild panel open and moves no items.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh guild-snapshot < frame.json
```

Require `stash.stashKind == "GUILD"`. Report the invocation, verified time,
tab coverage, unresolved cells and `stash.json_path`. The private report
is already saved under `guild_stash_scans/`. Normal and quad tabs support
item descriptions. Report unsupported layouts and pages whose occupancy
changed during inspection as gaps. Count items only on retained pages.
Each page reflects its own observation time. Other players can change the
contents of previously scanned pages while the stream is running.
Do not run player-state, infer guild ownership or include guild items in
personal budgets or transfer plans. On failure preserve the error and
last verified step. Do not retry or switch sources.

# Take a personal snapshot

For a standalone UI change or panel observation use [poe2-ui](../poe2-ui/SKILL.md).
Never start a snapshot for navigation alone.

For a requested live snapshot follow [Live operations](../../AGENTS.md#live-operations).
Check the fresh cursor-free native PNG for a safe town or hideout beside
the personal 倉庫 or an open personal stash. A controller HUD is fine.
Once verified, run [poe2/snapshot](../../Actions/snapshot/TASK.md) immediately.
For a full personal scan, including F9 from the hideout, use the plain
command below once. It includes character capture and memory-first stash
reading. Never run a second stash scan or use clipboard mode for missing data. Do not ask about
readiness, key mapping or UI setup. Leave the current HUD and panels
untouched for the stream.

Pass the capture helper's JSON as `frame.json`. Use Bash, Python 3.10+
and Pillow from the checkout root. Set `WINDOWS_AGENT_CAPTURE_HELPER`
to the required Python helper's absolute path where prescribed.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh snapshot < frame.json
```

The [watcher](scripts/poe2_snapshot.py) captures the verified character
window and saves committed pages from the same invocation. Check
stash.coverage and stash.fieldCoverage separately. DELIVERED only verifies
delivery. Preserve unknowns and report any gaps. The memory stream does
not copy items or require a clipboard binding. It may hover for owner-bound
tooltip evidence. Only a declared memory gap can use the existing 6×6
occupancy checks. Stop on failure. Never replay input.

Read the character name from `characterImage.image_path`. If unclear,
leave the profile untouched. Otherwise pass `name` and the unchanged
`characterImage` as `panel.json` with the same TMPDIR to save the result.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh player-state < panel.json
```

If a current GGG refresh is requested, pass that saved snapshot to
`Rules/PathOfExileSteam.exe/Tools/harness.sh profile`. Do not identify the
character by folder timestamp. For advice read the saved [coverage](references/evidence.md).
The [player profile](../poe2-player-profile/SKILL.md) owns GGG data and
[item operations](../poe2-items/SKILL.md) owns separate live verification and transfers.

## Save pages, resume or refresh (個人倉庫斷點續掃)

Only for explicitly requested full Ctrl+C descriptions use
`harness.sh snapshot --clipboard < frame.json`. This separate workflow
overwrites the clipboard and uses the [legacy checkpoint helper](scripts/poe2_checkpoint.py). Never
use it as recovery for a memory scan. For a controlled
first pass choose one-based pages. Each live command below needs its own
authorized request and fresh safe native frame as above. Use the latest
checkpoint.id as ID. It also prints to stderr before invocation.

```sh
H=Rules/PathOfExileSteam.exe/Tools/harness.sh
"$H" snapshot --clipboard --pages 1,2 < frame.json
"$H" snapshot --status "$ID"
"$H" snapshot --clipboard --resume "$ID" < fresh.json
"$H" snapshot --clipboard --refresh "$ID" --pages 2,4 < fresh.json
```

Status reads private local JSON only, including checkpoint.pages keyed by
index, states, active page, invocation and provenance. Keep the contents
private. FAILED or interrupted runs retain only sealed pages. A killed
watcher may still say RUNNING. Confirm the old invocation has stopped
before explicitly resuming. Never repeat the previous command automatically.
PENDING means missing pages. Resume skips all sealed pages including PARTIAL
and UNSUPPORTED. Optional --pages restricts resume to missing pages.
Refresh replaces only explicitly named pages. Each run has a new ID.
Reuse requires the same process, Rule generation, character, pinned labels,
count and tier scope. Only the reviewed gem fixes allow forward reuse. The watcher pins exact
generations and packages for the stash-grid v13 to v14 divider fix and
either of those snapshot v33 builds to v34 or v35, plus v34 to v35. Those pinned builds
can also resume on v36. The reviewed v36 scrollbar fix retains this
compatibility and accepts the preceding v36 generation with the identical
snapshot package. No other generation change is implied. For overflowing gem tabs v36 seals the measured
page after checking the bottom and recounting, before returning to the top.
Check page provenance returnStatus separately. UNVERIFIED preserves the
data and does not prove UI position. A failed invocation never publishes a
profile. On explicit resume after failure, sealed pages are reused even if
only finalization remains. RETURN_COUNT or RETURN_CONTENT conflicts stay in
checkpoint.conflicts for review and are excluded from reuse.
On a retained middle or bottom gem viewport the stream verifies upward
steps and a stable top before copying. With a verified TOP thumb, v35
uses measured complete row centres and checks the same contents on return.
Never manually scroll during the stream. Use the same --resume
command with the latest compatible checkpoint. The watcher validates each
page seal and retains its original generation and gaps. Never edit a
checkpoint or override a mismatch. Use a fresh capture alone to inherit tier options.
Keep labels visible and unchanged. On mismatch stop and report it.
Visually identical tabs cannot prove that their contents stayed unchanged.
Use pageProvenance for age and source. Never assume reused pages are fresh.

Only full coverage returns characterImage and stash for the player-state
handoff above. PARTIAL retains unresolved evidence. No automatic profile
writes. Currency may be revisited for a current crop. This mode excludes
guild, gemTab and standalone endgame queries.

## Read existing evidence or Currency alone

For supplied snapshots read only their saved evidence and report its age.
For visible Currency alone use [poe2/currency-scan](../../Actions/currency-scan/TASK.md)
and the [reader](scripts/poe2_currency.py) with fresh capture metadata.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh currency < frame.json
```

See [coverage and fixed-slot reading](references/evidence.md) for details.

## Waystone and tablet inventory

The [Waystone withdrawal helper](scripts/poe2_waystones.py) belongs to a
separate transfer request. Never invoke it to inspect inventory or fill gaps.

For an explicit clipboard snapshot with full map descriptions, use the same
prerequisites described under “Take a personal snapshot” and one stream.
Supply a nonempty array of distinct integer tiers from 1 through 16.
The stream finds WAYSTONES itself. No manual page loop or second request.
For ordinary visible data use the default memory scan instead.

```sh
jq '{capture:., tiers:[11,12,13,14,15]}' frame.json |
  Rules/PathOfExileSteam.exe/Tools/harness.sh snapshot --clipboard
```

For a disjoint set use e.g. `tiers:[15,11,13]`. Optional `maxProbes`
limits Waystone copies across the stream to 1–128 (default 128). The
full scan still shares the 2048-copy limit. A group that cannot fit
is skipped whole. Later smaller groups may fit. Do not automatically retry.

Read and save the character snapshot as usual. In `stash.waystoneCoverage`
each tab reports expected, identified and result for the requested scope.
Each entry in tiers reports tier, count, identified, missing, empty, pages
and status. COMPLETE with empty true means verified zero. UNREADABLE
means an unknown count, BUDGET means skipped, PARTIAL means missing
details or unresolved evidence. A counter alone never proves a positive
tier complete. For example, counts 8/3/0/15/1 need 27 identified items
distributed exactly that way with no gaps. Other categories can keep
the overall stash PARTIAL. Read the matching WAYSTONES tab's items
directly for tier, name, rarity, group, page, row, column, fingerprint,
sections, properties, modifiers and corruptedMarker. Keep equal items at
distinct positions. Inspect unresolved for specific missing copies.

For **only** the requested tiers on an already verified open WAYSTONES
section 1, follow the targeted prerequisites below. Include both observed
tab and tabCount. Example only for tab 8 of 18.

```sh
jq '{capture:., tiers:[11,14], tab:8, tabCount:18, maxProbes:32}' frame.json |
  Rules/PathOfExileSteam.exe/Tools/harness.sh snapshot --clipboard
```

This uses the existing endgame stream and private archive. Read
`waystoneCoverage`, `output.endgame.items` and `json_path`. No character
snapshot is produced. Never supply tab coordinates for the daily scan.

For saved full snapshots read WAYSTONES section 1 and FRAGMENTS section 2
in tabs[].sections[].counts. Entries are one-based tiers I–XVI or the nine
tablet icons from left to right. A missing array is legacy evidence. A null
entry is unreadable. Never count COUNTER gaps as items. Report overview
coverage separately from descriptions, even when a tab is PARTIAL.

For a targeted overview or details follow the same live gates above. Use a
fresh cursor-free native PNG, safe hideout or town, open keyboard stash,
empty hand, pinned list, default scale and no obstruction. Review the live
poe2/snapshot streaming Action. Use [poe2-ui](../poe2-ui/SKILL.md) for
observation and authorised navigation. Require the observed tab, count and
active section (WAYSTONES 1 or FRAGMENTS 2). Never guess a tab index.

Use Bash, Python 3.10+, Pillow and the shared PC configuration. Pass the
full fresh helper object and reviewed scope on stdin. Example for a verified
tab 8 of 18 with tiers 1–3 requested:

```sh
jq '{capture: ., endgame: {layout:"WAYSTONES",tab:8,tabCount:18,groups:[1,2,3],maxProbes:32}}' frame.json | Rules/PathOfExileSteam.exe/Tools/harness.sh endgame
```

Use groups [] for counts alone without input. Nonempty groups require
exclusive released controls and permission to navigate categories and
pages, move the pointer and overwrite the clipboard. Bound maxProbes to
1–128. No transfers. The [reader](scripts/poe2_endgame.py) follows one
stream and prints invocation ID and initial cursor on stderr. Require
COMPLETED and inspect output.endgame. Report counts, each requested
group's pages, identified and status, and every unresolved position.
BUDGET, UNREADABLE and PARTIAL are gaps. COMPLETE covers only the request.
Read item sections verbatim as data, preserving group, page, row, column
and fingerprint. Verify the restored group and page on a fresh capture.
After failure stop, preserve the invocation and inspect before further
work. Never replay a click or substitute an older report.

The reader saves each successful invocation separately under the private
state root in endgame_scans/ and returns json_path. This file has no
character binding. Use its timestamp and layout, never merge it into an
unrelated profile. itemDetails follows output.endgame.items in order.
Check tier against the copied base, and read remainingUses only when
present. corruptedMarker means a literal marker was visible. A false
value cannot certify that an item is uncorrupted. modifiers contains
explicitly labelled blocks only. Preserve raw sections for other effects.
