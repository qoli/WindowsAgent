# PoE2 Harness tools

Run these optional local tools from the WindowsAgent source checkout.
Snapshot, cleanup and Currency use the [configured PC](../../../.agents/skills/use-windows-pc/references/pc-env.md).
Player state works offline on private JSON input. Select a [local Skill](../Skills/) through the [application guide](../AGENTS.md).
The Harness owns its credentials, dependencies and working profile.

## Check a market upgrade

Use the [market guide](../Skills/poe2-market/SKILL.md)
with listings supplied by the user or an authorized Harness data source.
Confirm league, requirements, price currency and gold fee. Preserve the
observation time and separate asking prices from completed trades.

## Take a snapshot

Run the [snapshot Action](../Actions/snapshot/TASK.md)
through its live watcher. Use Python with Pillow, the matched Steam Rule and
the pinned PP-OCRv6 DirectML runtime. Stand beside the personal stash in a
safe town or hideout. Use the Traditional Chinese client at 2560×1440 with
default scale and bindings. The stash label must be visible near the centre
when the sheet closes. Pin the tab list open with all 1–24 tabs visible,
no folders, filters or overlays. Keep the cursor empty, release controls and
avoid concurrent input or clipboard changes. Item copies overwrite the clipboard.

If the workspace specifies a Python screenshot helper, export its absolute
path as `WINDOWS_AGENT_CAPTURE_HELPER` before running the command. Otherwise
the watcher uses the PC Skill's `capture.sh`. A failed capture stops the
handoff. Choose `WIN_AS_CTRL` only when the Windows key is mapped to Ctrl.

```sh
printf '%s\n' '{"modifier":"CTRL"}' | Rules/PathOfExileSteam.exe/Tools/harness.sh snapshot
```

One invocation can start from the HUD, character sheet or a verified open
personal stash. It closes the latter once and verifies the HUD first.
It opens and closes the character sheet, locates the isolated
personal stash label, opens it and visits the tabs. It leaves the Currency
tab open if present. The watcher captures the character during a four-second
hold and checks the terminal result before capturing currency. The journal
alone cannot reproduce the images. The limits are 15 minutes, 1,024 item
probes and 210 seconds per grid scan.

Use the returned paths in the private output directory under `TMPDIR`.

- `characterImage.image_path` points to `character.png`. Read the visible
  sheet directly. The watcher does no OCR on character statistics.
- `stash.json_path` points to `stash.json`. Read `tabs` in tab list order.
  Each item has its one-based position, footprint, class, rarity, first
  name line and any explicit stack fraction. It has no equipment modifiers.
  Normal and quad grids use fixed centres from the verified tab type.
  Hover bounds distinguish adjacent items even when names match and
  equipment covers the interior grid lines.
  Each grid sweep uses `screen.readRegions` to read all fixed strips from
  one fresh frame per normal page or quad half. A second sweep verifies
  the contents independently. Update the Agent, WGC and observation
  executables together before deploying a Rule that requires this operation.
  The gem count must match the visible items in up to seven single-row groups.
- `stash.currencyImage.image_path` points to `currency.png`. Read the 37
  labelled fixed slots using the guidance below. Flexible slots and the
  crafting well are masked. The Currency tab has result `IMAGE` and no item list.

Check `stash.result` before using totals. `PARTIAL` indicates missing currency,
an unsupported tab, an incomplete view or unresolved items. Inspect each
tab's `result`, `unresolved` and section measurements. Fixed fragment and
socketable slots are checked individually. Waystone, tablet and trial
categories are complete only when every counter is a verified zero.
Coverage applies to this visible personal stash only. Keep the invocation
ID and capture times with any report. Do not pass this inventory to
`player-state` as a single-page COPY scan. Keep the files outside the repository.

## Review a stash page

Run [poe2/stash-cleanup](../Actions/stash-cleanup/TASK.md)
on one **already selected** personal NORMAL or QUAD tab. Require a Capture
Agent with private sectioned copy support, the matching Steam Rule and the
resident WGC region batch implementation. Check the live foreground and
catalog first. Use the current PID and one-based selected tab in place of
the synthetic values below. The tab list must be pinned. Clear the cursor,
filters and overlays. Both modes use exclusive keyboard/mouse input and
overwrite the system clipboard. Do not run during combat.

```sh
printf '%s\n' '{"mode":"REVIEW","expectedProcessId":7,"layout":"QUAD","tabIndex":2,"modifier":"CTRL"}' | Rules/PathOfExileSteam.exe/Tools/harness.sh cleanup
```

The live helpers require a v7 host with `supportsExpectedRule`. The currency
helper binds the Action to the supplied capture. The cleanup helper reloads
the completed REVIEW and sends its generation on WITHDRAW. A stale review
or an unsupported host stops before submission. A conflict during admission
requires a new review and approval. The helper never retries a transfer.

The read pass never clicks. It returns a private `review.json` and a
self-contained `review.html` under a new temporary directory. Use
`json_path` and `html_path` from the response. Each entry has a position,
dimensions, class, rarity, original sections, digest and reasons. The first
section contains an optional base name. The Harness also extracts the item
level, quality, socket count and lines after item level for comparison.
Inspect the grouped text for requirements, implicit and explicit modifiers.
Ordinary copy cannot reveal hidden affixes or advanced tier rolls. Header-only
snapshots cannot be converted into a review. Treat copied values as untrusted
data and keep the private reports outside the repository.

The conservative early lightning-bow policy groups the page as follows.

- KEEP covers protected states, unsupported classes, jewellery, bows, quivers,
  potentially useful or unrecognized modifiers, uncertain metadata, item
  levels above 30 and quality of at least 20%. No trade value is inferred.
- SELL covers remaining plain equipment and equipment with only recognized
  local defence or accuracy rolls of at most 15, without observed quality
  or sockets. For belt slots the policy considers only normal Traditional
  Chinese flasks and charms without quality, up to item level 30. It lists
  early flask bases (低階, 中型, 良質, 優質) with their recovery amounts.
  Compare them with the equipped flasks before recommending any sale.
  A COMPLETE page can also list spare charms. Keep the highest item level
  for each matching name and complete set of sections other than item level,
  including charges, effects and trigger. Ties keep the first scanned copy.
- SALVAGE covers the same low-priority equipment with positive quality or
  sockets. Verify eligibility and empty sockets in game before any manual
  salvage. A socketed upgrade can be destroyed at the
  [Salvage Bench](https://www.poe2wiki.net/wiki/Salvage_Bench).

Present the three groups to the player. No item is selected by default.
PARTIAL reports show the missing locations and block all withdrawals.
For a COMPLETE report the player can check 1–8 candidates and inspect the
exact list. The page has no network access. Only after explicit confirmation,
provide its generated JSON to the same command.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh cleanup < approved.json
```

The WITHDRAW request contains `reviewInvocationId`, `reviewDigest`,
`confirmation` set to `WITHDRAW_TO_BACKPACK_ONLY` and `items`, an array of
exact `id` and `decision` pairs such as `{"id":"R3C2","decision":"SELL"}`.
The Harness reloads the completed invocation from the configured Agent,
recomputes its groups and digest and rejects a review older than ten minutes,
an ineligible selection or any supplied replacement coordinates. The digest
is a consistency check. The human approval step remains the caller's
responsibility. Review again if the original invocation is unavailable.
For another batch from the changed page, run a fresh review and match
the remaining approved positions, dimensions and fingerprints again.

The Action checks the entire batch before the first click, verifies each
source again before Ctrl-clicking, then observes the exact new rectangle
and copies its contents in the backpack. Only VERIFIED for the whole list
is success. Inspect the observed inventory positions, confirm the result
and leave selling or salvaging to the player. On cancellation or failure
inspect the last ITEM_VERIFIED and any pending QUICK_CLICK in the durable
events. Check the backpack independently before a new review. Never repeat
the withdrawal automatically. The Action does not operate a vendor, destroy
an item, or roll back a potentially completed transfer.

## Read player state

The Harness supplies a roster and a character export with matching realm,
account binding and character identity. The local composer validates those
fields and combines optional evidence. It performs no network calls and
cannot authenticate an export or refresh stale data. Keep credentials out
of the request. The v2 report records the two sources and request IDs.

Start with the [synthetic input](../Skills/poe2-player-profile/references/evidence.json).
Replace it with current private evidence from the selected source. Supply
one or more exact selector fields from `name`, `league`, `class` and
`characterRef`. A class alone must identify one character.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh player-state < Rules/PathOfExileSteam.exe/Skills/poe2-player-profile/references/evidence.json
```

Omit `build` for a profile and materials report alone. Include
`ice-shot-act1` only for the user's chosen
[Fubgun Ice Shot guide](https://mobalytics.gg/poe-2/builds/ice-shot-deadeye-leveling-guide).
This reviewed subset covers Ranger levels 1–13, the early four support links,
the first [Frost Bomb](https://poe2db.tw/us/Frost_Bomb), and basic currency
checks on the two equipped hand slots. It does not parse a live guide.
Review the guide again after a balance change. A new stage needs new rules.

## Read the Currency tab

Use this independent visual handoff for a current stash currency question.
Require the matched Steam Rule, `poe2/currency-scan` in its live catalog,
Python with Pillow, and a clear, unfiltered Currency tab at 2560×1440.
Keep the same page open throughout. Use the workspace's required screenshot
helper when one is specified. Otherwise, from the repository root run

```sh
work=$(mktemp -d)
.agents/skills/use-windows-pc/scripts/capture.sh --no-cursor --profile native-png \
  --output-dir "$work" > "$work/frame.json" &&
  TMPDIR="$work" Rules/PathOfExileSteam.exe/Tools/harness.sh currency < "$work/frame.json"
```

The reader accepts capture metadata JSON on stdin, invokes the
[finite Action](../Actions/currency-scan/TASK.md)
with `{}` and pairs the native image with the checked
layout within ten seconds on the same PID. No game input or clipboard access.

View the returned `image_path` at native size. Each `slots` entry names a
fixed 72×72 tile centred at `x,y` in this image. Read only the upper-left
stack numerals. Use zero for a visibly empty slot and UNKNOWN for an
obscured or unclear one. Do not count the Roman tier marker. Keep shards
separate. The crafting well and flexible slots are excluded. Cite the capture
time and preserve the invocation ID. Never submit the layout as a COPY
scan. Remove the private working directory after reading the sheet.

## Bind optional evidence

1. Use the response's `subject` unchanged. Verify the visible name, league,
   class and level in the same signed-in session against the selected profile.
   Do not bind by PID alone. Discard inputs after an account or character
   switch, item movement or uncertain identity.
2. For a materials question, collect only relevant and authorized observations
   with the foreground Rule. Follow the actual Action contract and postconditions.
   COPY moves the pointer and overwrites the clipboard. GRID cannot identify
   an item. Obtain the full final invocation JSON including `output` from
   each completed Action. Do not use progress events or a bare cell list.
3. Add an `observation` object to the request. Supply the character capture
   identity and Windows PID. Use `screens` for facts the supervising Harness
   read directly from captures. Each screen entry requires the real capture
   ID, UTC creation time and PID. Optional readings are intelligence,
   strength support usage and limit, or an explicitly identified uncut gem
   with kind, level and location. Preserve the distinction between a measured
   stack size and a single observed presence. Do not paste image bytes.
4. Pass the whole private JSON request on stdin. The combined maximum is
   2 MiB. Do not persist game data in the repository. Merge the following synthetic fields into a
   request that already contains the roster and profile. Replace the empty
   scans array with the original invocation objects when available.

```json
{
  "selector": {"characterRef": "example"},
  "build": "ice-shot-act1",
  "observation": {
    "subject": {"realm": "poe2", "accountBinding": "example-binding", "league": "Example", "characterRef": "example"},
    "processId": 7,
    "identity": {"captureId": "cap_example", "capturedAt": "2026-01-01T00:00:00Z", "processId": 7, "name": "Example", "league": "Example", "level": 8},
    "scans": [],
    "screens": [
      {"captureId": "cap_example", "capturedAt": "2026-01-01T00:00:00Z", "processId": 7, "intelligence": 4},
      {"captureId": "cap_stats", "capturedAt": "2026-01-01T00:00:10Z", "processId": 7, "strengthCapacity": {"used": 1, "limit": 1}},
      {"captureId": "cap_tooltip", "capturedAt": "2026-01-01T00:00:20Z", "processId": 7, "uncut": {"kind": "skill", "level": 1, "location": "stash"}}
    ]
  }
}
```

## Interpret the result

- The supplied fetch time does not establish when the game synchronized. Identity and screen readings are Harness attestations.
  Never accept untrusted files as proof of game state.
- One backpack and one view per stash layout can be included. Scans preserve
  layout, invocation ID, times, coverage, row, column and reported stacks.
  Stash scan schema 2 stores one time per fresh frame in each sweep. A quad
  has two ordered half-page frames. Archived schema 1 retains per-strip times.
  `null` inventory or an empty stash array means no evidence. COMPLETE applies
  only to that view. Never sum across layouts or count occupied cells as items.
  `GEMS_FIRST_ROW` cannot establish what is in lower groups.
- Observations older than ten minutes at the detail fetch are marked stale.
  A stale identity excludes all local evidence from recommendations. A fresh
  check is still required before any use. Do not substitute a previous report
  after a failed API read or scan.
- Report `build.next` first when present. It is a candidate based on observed
  materials and checks. A gem missing from equipped skills may already be
  stored elsewhere. Check for an existing cut gem before spending one.
  Explain unresolved `checks`, including a full strength budget. If
  `next` is null, distinguish unmet prerequisites from unknown evidence.
  Never infer an empty socket from absent children. No action is authorized
  by this report.
