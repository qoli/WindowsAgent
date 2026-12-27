# PoE2 simulator CLI

Use macOS, Bash and Python 3.10+ from the checkout root. The [synthetic
example](simulate.json) works offline after setup. No current foreground,
GGG login or trade session is needed. Keep private files outside the checkout.

```sh
p=Rules/PathOfExileSteam.exe
"$p/Tools/harness.sh" simulate-setup
"$p/Tools/harness.sh" simulate < "$p/Skills/poe2-simulator/references/simulate.json"
```

## Input

Send a single JSON object on stdin, at most 2 MiB. JSON booleans and
numbers retain their types. Pick one `baseline` form.

* `{"character":{"name":"Example"}}` reads that character's saved
  [GGG export](../../poe2-player-profile/SKILL.md) locally.
* A complete matched export containing `selector`, `roster` and `profile`
  requires equipment, skills, linked children, passive data and jewels.
  It is the export saved by the profile reader, before composition.
* `{"xml":"..."}` takes a trusted PoB 2 save with a PathOfBuilding2 root
  and the pinned engine's `targetVersion="0_1"`.
  `{"code":"..."}` takes the actual base64url/zlib share code. Expanded XML
  is bounded to 2 MiB. URLs, file paths, PoE 1 saves and unknown trees fail.

For GGG input supply `skill.name` using the exact PoB English name.
For XML or share codes omit `skill` to keep the saved selection. Optional
`skill.group` is the one-based PoB socket group for duplicate names.
Optional `skill.part` selects the exact stat set label, e.g. `Arrow` or
`Shards`. Read `skillOptions` to see selectable groups and parts such as
`Herald of Ice` → `Explosion` or `Snipe` → `Icy Blast`. Optional
`skill.weaponSet` selects 1, 2 or 3 if available and usable by this skill.
Check the returned set. A GGG import starts on PoB's default set. Supply
a saved build to preserve passive loadouts and settings. The CLI imports native XML through
PoB and recomputes it. Pre-recorded PlayerStat values are not the result.

```json
{
  "baseline": {"character": {"name": "Example"}},
  "skill": {"name": "Ice Shot", "part": "Arrow"},
  "config": {"enemyIsBoss": "None", "enemyDistance": 80, "resistancePenalty": 0},
  "compare": {"support": {"socket": 0, "name": "Ice Bite II"}}
}
```

Use `config` for explicit PoB configuration variables. PoB validates checks,
list values and numbers against [ConfigOptions.lua](https://github.com/PathOfBuildingCommunity/PathOfBuilding-PoE2/blob/e149e23ace8f0af29a50b385d0703c28b3b74701/src/Modules/ConfigOptions.lua).
An unset option inherits the imported state or upstream default. Include
every material encounter assumption when comparing different snapshots.
Conditions still depend on skill eligibility in PoB.

| Key | Meaning |
| --- | --- |
| `enemyIsBoss` | `None`, `Boss`, `Pinnacle` or `Uber`. Inspect the returned default. |
| `enemyDistance` | 10 units per metre. 80 represents 8 metres. |
| `enemyLevel` | Override between 1 and 85. Set the same value for snapshots of different levels. |
| `conditionEnemyFrozen`, `conditionEnemyChilled` | Boolean flags for a specific encounter. |
| `resistancePenalty` | Explicit 0, −10, −20, −30, −40, −50 or −60. Verify before quoting defences. |

### Campaign rewards

Reimport the original GGG snapshot after upgrading from v0.26.0. Quest
rewards now come from passive hashes and `skill_overrides`. Old XML may
lack the nodes. Retire manual quest bonuses (including extra Spirit and
defences) when their nodes are allocated. Recheck `resistancePenalty`
separately. Removed `questAct` request keys fail with `POB_UNKNOWN_CONFIG`.

For [same-name quest choices](https://github.com/PathOfBuildingCommunity/PathOfBuilding-PoE2/issues/2980)
the GGG adapter requires exactly one matching set of displayed stat lines
after expanding bracketed links. It selects the native effect before
recalculation. Ambiguous or unmatched lines fail with
`POB_AMBIGUOUS_QUEST_CHOICE`. A missing or unapplied named choice fails
with `POB_QUEST_NOT_APPLIED`. Both identify the node in `field`. Native
XML and codes retain their saved choices. Check `VariantOverride` in
exported XML when auditing an effect.

### Comparisons

Use either one `compare` object or an ordered `variants` array of up to
32 cases (4 with exports). Each case starts from the same original build.
An optional unique `label` names the case. A change can include both of
the following, or a single `snapshot` containing another matched export or
saved character selector for the same subject.

* `items` maps slot to complete GGG item or projected
  [market item](../../poe2-market/SKILL.md). Slots are `Weapon`, `Offhand`,
  their numbered set 2/3 equivalents, `Ring`, `Ring2`, `Ring3`, `Helm`,
  `BodyArmour`, `Boots`, `Gloves`, `Belt`, `Amulet`. Use active slots only.
  The item needs typeLine, ilvl, rarity or frameType, and its real mods.
  Projected market rows lose some metadata. The adapter restores GGG value
  pairs and distinct local IDs, discards market metrics and passes modifiers
  to PoB. Never send the enclosing listing, account, price, or ticket.
* `support` changes a linked support in the selected single-active group.
  For GGG, `socket` is the zero-based physical support socket. It can fill
  an empty socket only when the parent lists that gem socket. For native
  PoB, `socket` replaces an existing support in zero-based group order.
  `name` is the exact base name. The new instance starts at level 1,
  quality 0. PoB decides applicability. Use native XML for advanced groups.

The optional booleans `allStats` and `exportBuild` request all finite
numeric top-level player outputs and PoB's own serialized XML plus share
code respectively. The latter can include private names, notes and gear.

## Output and limits

On success read one JSON object with `id=poe2.simulator`, version, engine
identity, request digest, source, baseline and variants. Result fields include
the native skill and stat set, applied supports, character, weapon set, active
gear, encounter settings, `stats`, `shortfalls`, `warnings` and `coverage`.
The selected equipment includes its own `active` flags from the calculation.
An attempted replacement in an inactive slot fails. Each variant has a
label and numeric deltas from the baseline. A snapshot variant also reports
its own source time and digest. Numeric percent is null
for a nonpositive base. An omitted metric is unavailable or unchanged in
the delta. Inspect both sides. CombinedDPS and FullDPS have PoB's own
semantics. FullDPS can be zero without included groups. Never sum overlapping
attacks, shatters, shards or burst phases without their event rates.

The default summary includes these native fields when available.

* `stats.FreezeBuildupAvg` is average freeze buildup per hit in percent.
  A value of 71 means 71%. A mean of 100 does not guarantee a freeze on
  every hit. For this metric, `delta.difference` is in percentage points
  and `delta.percent` is relative change. Compare the same skill part,
  actual `enemyLevel`, enemy type, distance and temporary conditions.
* `stats.ProjectileSpeedMod` is a multiplier (1 is unchanged).
  `stats.AreaOfEffectRadiusMetres` is the primary radius in metres.
  Do not treat a missing radius as zero.

* The engine is a model. Report its DPS separately from observed game UI.
  Inspect listed passive IDs that are missing, unallocated or incompletely
  parsed, skipped items and unresolved modifier lines. Imported missing
  IDs cannot be recovered by exporting the resulting build. Retain the
  original export and report. Native XML can only describe its own contents.
* Check `skill.disabled`, resource reservation, level and attribute deficits
  before suggesting a purchase. `shortfalls.Level` uses PoB's active item
  and enabled gem requirements, including `requiredGemLevel`. Empty
  shortfalls alone cannot prove in-game eligibility. PoB
  may omit quest rewards or default to a different resistance penalty or
  enemy. Its GGG importer does not parse utilityMods. Inspect costs, mana
  regeneration, gear requirements and skill links independently.
* Compare the same selected skill, part and encounter. PoB can default to
  an enemy scaled to the character. A `differentEncounter` warning means
  enemy level, distance or boss setting changed. Do not attribute this
  delta to gear. Set explicit common values first. Each candidate is
  isolated. One failing case rejects the batch. On nonzero exit use the
  single stderr JSON error, including phase and caseIndex when present
  (0 means baseline). Codes distinguish missing setup, integrity, source,
  skill, configuration, import, timeout, process and protocol errors. No
  fallback calculator, network fetch or game action runs in response.

## Runtime

[Lock](runtime-lock.json) pins [PoB 2 v0.28.0](https://github.com/PathOfBuildingCommunity/PathOfBuilding-PoE2/releases/tag/v0.28.0).
Setup requires Apple's command line tools, curl and GitHub access. It reads
only SHA-256-verified byte ranges from the official portable zip, including
its central directory, using a temporary sparse file. It extracts all Lua
files and LICENSE.md. HeadlessWrapper.lua and _SimpleGraphic.def.lua come
from the same tag's commit. The complete extracted tree is hashed. Native
Windows binaries and textures are excluded. Source-pinned
[LuaJIT](https://github.com/LuaJIT/LuaJIT) and
[luautf8](https://github.com/starwing/luautf8) are compiled privately and
their notices retained. Nothing is written to the Windows installation.

The private cache lives below `$XDG_CACHE_HOME/windowsagent/poe2/simulator`
(default `~/.cache`) with a lock and architecture specific directory.
Setup publishes only after verification. Repeating setup verifies that
installation. Unexpected content or binary changes fail closed. Inspect a
failed installation and move the affected version aside before reinstalling.
No dependency is installed by a simulation. Each CLI call verifies the
runtime and runs a fresh LuaJIT process. Only the two SimpleGraphic #@
headers are removed in memory. The adapter uses upstream startup, import,
item, skill and calculation routines. No damage formulas are ported.
Keep the lock, reference fixtures and parity tests together on upgrades.
