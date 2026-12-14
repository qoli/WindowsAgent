---
name: poe2-snapshot
description: Collect a Path of Exile 2 snapshot, read the character name from the panel and store the panel, personal stash index and Currency image together. Interpret existing snapshots or count currency from a visible tab.
---

# Read the character panel and personal stash

For existing evidence, read only the supplied artifacts and report their
times and limits. Never describe them as a live refresh. For a saved or refreshed
GGG character use [player profile](../poe2-player-profile/SKILL.md).
For detailed equipment modifiers use [stash review](../poe2-stash-cleanup/SKILL.md).

Before any live request follow the [Live operations](../../AGENTS.md).
Run [harness.sh](../../Tools/harness.sh) from the repository root using
Python 3.10+, Pillow and the configured PC. Use the required native PNG
capture helper. A capture, digest, Rule generation, time or PID mismatch
stops the handoff. Never substitute old images or retry a failed stream.

## Read only Currency

Prefer this path when the required tab is already open. Keep the 2560×1440
default-scale view clear, unfiltered and stationary with the pointer away.
Check the live catalog for [poe2/currency-scan](../../Actions/currency-scan/TASK.md).
Take one fresh cursor-free native PNG with the required helper. Supply its
metadata JSON (including the image path and digest) immediately. Where no
other helper is prescribed the PC Skill provides this command.

```sh
work=$(mktemp -d)
.agents/skills/use-windows-pc/scripts/capture.sh --no-cursor --profile native-png \
  --output-dir "$work" > "$work/frame.json" &&
  TMPDIR="$work" Rules/PathOfExileSteam.exe/Tools/harness.sh currency < "$work/frame.json"
```

The [currency reader](scripts/poe2_currency.py) pairs that capture with a
finite Action on the same PID within ten seconds. No input or clipboard
access. The Action supplies the layout. The reader checks the actual image
and masks everything except the 37 fixed slots.

View `image_path` at native size. Each `slots` entry names a 72×72 tile
centred at its image-relative `x,y`. Read upper-left stack numerals. Only
a visibly empty slot means zero. Use UNKNOWN for obscured or unclear counts.
Ignore Roman tier markers, flexible slots and the crafting well. Keep shards
separate. Retain the capture time and invocation ID with the reading.
Discard after any input, tab or character change.

## Take a full snapshot

Use one [poe2/snapshot](../../Actions/snapshot/TASK.md) invocation with
the [live watcher](scripts/poe2_snapshot.py). Obtain permission for exclusive
input, navigation and clipboard overwrite. Require the Traditional Chinese
keyboard UI, default scale and bindings, 2560×1440 and the pinned PP-OCRv6
DirectML runtime. Stand beside the personal stash in town or the hideout.
The label must be near the centre when the sheet closes. Pin the tab list
with all 1–24 tabs visible. No folders, filters, chat or overlays. Start
on the HUD, character sheet or verified personal stash. Require an empty
cursor and released controls. Select WIN_AS_CTRL only for that mapping.

```sh
printf '%s\n' '{"modifier":"CTRL"}' | Rules/PathOfExileSteam.exe/Tools/harness.sh snapshot
```

If the workspace requires a Python capture helper, set
`WINDOWS_AGENT_CAPTURE_HELPER` to its absolute path before starting.
Otherwise the watcher uses the PC Skill's capture.sh. The Action controls
panels, navigation, copying, page verification and cancellation. The
watcher pairs the character frame during the four-second hold and captures
Currency after completion if present. It cannot recover images by replay.
The Action leaves Currency open if found. Never reconstruct a partial
scan with manual input or another invocation.

## Finish a new snapshot

The watcher stages files in TMPDIR. Complete the handoff in the Harness
before reporting success. Open `characterImage.image_path` and read the
name on this panel. If it is unclear, report the gap and leave the
profile untouched. Never guess a name from earlier data.

Pass two fields to the offline command below using the same TMPDIR.
Use the name you read as `name` and the watcher's original `characterImage`
object as `characterImage`. The player need not type a name. No second
capture or account request is needed.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh player-state < panel.json
```

Return `character.name` and the saved paths. The private directory is
`$XDG_STATE_HOME/windowsagent/poe2/userProfile/<name>/` with
`~/.local/state` as the default state home. Each new snapshot updates
`snapshot.json` after saving the matching files. The latest panel reference
and stash are in `data/poe_character.json` and `data/poe_stash.json`.
Each dated `stash_scans/` folder holds its own index, stash, panel and any
Currency image. A missing image stays absent. Keep the chosen
[build.json](../poe2-build-progress/SKILL.md) in the same character folder.
Preserve errors and never import previous runs.

- `characterImage.image_path` contains the panel PNG. Read visible stats
  directly and flag anything unclear.
- `stash.json_path` contains tabs in list order with positions, footprints,
  class, rarity, names and explicit stack fractions. Check `result` for
  the whole index and each tab. Preserve unresolved positions and special
  section counts. A nonzero or unreadable category counter cannot identify
  its contents. Do not derive full modifiers or count cells as items.
- For each gem tab report `stash.gemCoverage` separately. Give the footer
  `reportedCount`, the number `identified` by fresh copies, and the
  remaining `unidentified` count. For older snapshots read each
  `GEMS_VISIBLE` tab in the saved stash. Compare `reportedCount` with the
  length of `items`. If the footer is missing or below the identified count,
  report the discrepancy and leave the difference unknown. An empty
  `unresolved` list describes only the checked slots. For PARTIAL coverage,
  never claim a gem type or level is absent, or assign one to the gap.
- `stash.currencyImage.image_path`, when present, uses the Currency rules
  above. The tab has result IMAGE and no item list.

Report invocation ID, times and observed coverage. Missing currency,
unsupported pages and unresolved items can make the result PARTIAL.
Never extrapolate to account totals, replace a failed scan with cached
data or submit the index as a single-page COPY scan.
