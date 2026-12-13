# PoE2 Harness tools

Run these optional local tools from the WindowsAgent source checkout.
They use the [configured PC](../../.agents/skills/use-windows-pc/references/pc-env.md).
The portable PC Skill ships separately. Its catalog lists only Remote Skills
served by the Companion. The Currency tab command needs no Companion.

## Read player state

Check the verified Remote Skill guide first. The Companion provides roster
and detail reads. The local Harness owns character selection, evidence
matching and Build advice. Only the roster and selected profile requests go
to the Companion. Screenshots, clipboard data, scan reports and Build
preferences stay on the Harness host. Neither command sends game input.

```sh
.agents/skills/use-windows-pc/scripts/companion.sh discover --skill poe2.profile@1.0.0
```

For a character selected by the user, supply one or more exact fields from
`name`, `league`, `class` and `characterRef`. A class alone is appropriate
only if it uniquely identifies the requested character. The selector never
chooses the highest-level or last-played character automatically.

```sh
echo '{"selector":{"class":"Ranger"},"build":"ice-shot-act1"}' |
  tools/poe2/harness.sh player-state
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
  TMPDIR="$work" tools/poe2/harness.sh currency < "$work/frame.json"
```

The reader accepts capture metadata JSON on stdin, invokes the
[finite Action](../../Rules/PathOfExileSteam.exe/Actions/currency-scan/TASK.md)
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
   2 MiB. Do not persist game data in the repository. The following skeleton
   uses synthetic fields. Replace the empty scans array with the original
   invocation objects when available.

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

- Every call requests fresh GGG data. Its fetch time does not establish when
  the game synchronized. Identity and screen readings are Harness attestations.
  Never accept untrusted files as proof of game state.
- One backpack and one view per stash layout can be included. Scans preserve
  layout, invocation ID, times, coverage, row, column and reported stacks.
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
