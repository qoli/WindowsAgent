# DPS request and model

Use `Rules/PathOfExileSteam.exe/Tools/harness.sh dps` with one JSON request
(up to 2 MiB). The [complete synthetic example](example.json) has two linked
supports and an empty third socket. Its unmodified bow deals 30 DPS. Adding
Rapid Attacks II changes the modelled arrow from 80.488485 DPS to 95.122755
DPS. The rate increases by 18.181818% because the gloves already add 10%.

## Inputs

- `baseline` is exactly one of the following.
  - `{"weapon": ITEM}` for weapon DPS alone, using a GGG or projected market
    item. Use the displayed ranges, APS and critical chance. Each property
    uses GGG pairs such as `[["10-30", 1]]` or market strings such as
    `["10-30"]`. Unlabelled elemental ranges require GGG colour identifiers.
    A seller's calculated metrics alone cannot supply these inputs.
  - A complete saved [player export](../../poe2-player-profile/SKILL.md)
    with `selector`, `roster` and `profile`. The player reader matches the
    roster and detail. Missing sections retain unknown coverage.
  - `{"character":{"name":"Example"}}` to read that character's
    `data/poe_profile.json` from the existing private working profile.
    Archive the export to make a calculation reproducible across refreshes.
- `skill` and `scenario` are optional together. Omitting both selects weapon
  DPS on the first weapon set. A skill requires a character.
- `compare` is optional. Pick one mode.

| Mode | Value | Meaning |
| --- | --- | --- |
| `snapshot` | A second matched export | Requires the same subject and name. Review level, class, passive, jewel and skill changes in `changedEvidence`. |
| `items` | Map of active slot to complete item | Replace only the named items in memory. Market input is `listings[i].item`. |
| `support` | `{"socket":2,"name":"Rapid Attacks II"}` | Replace or fill one existing zero-based socket on the selected gem. |

Gear slots are `Weapon`, `Offhand`, `Gloves`, `Helm`, `BodyArmour`, `Boots`,
`Ring`, `Ring2`, `Amulet` and `Belt`. Hand slots refer to the selected set.
Simulations assume the item can be equipped and the specified supports
can be used. They do not spend currency or validate attribute costs.
Use a complete item including all mods. For a standalone weapon only
`compare.items.Weapon` is applicable.

## Skill and scenario

```json
{
  "baseline": {"character": {"name": "Example"}},
  "skill": {"name": "Ice Shot", "part": "Arrow", "weaponSet": "set1"},
  "scenario": {
    "metric": "direct-hit-dps",
    "distanceMetres": 8,
    "hitChance": 1,
    "activeBuffs": ["Herald of Ice"],
    "temporaryBuffs": [],
    "enemyAilments": [],
    "enemyMitigation": "excluded",
    "killRate": 0
  }
}
```

Use `set1`, `set2` or `set3` with evidence for the corresponding weapon.
For duplicate gems supply `skill.index`, the zero-based index within
`profile.sections.skills.items`. Link evidence comes from the selected
parent's `socketedItems`, typed sockets and support flags.

| Skill | Part | Per-second assumption |
| --- | --- | --- |
| Ice Shot | Arrow | Continuous attacks at 90% of weapon rate before global speed |
| Ice Shot | Shards | Supply shard opportunities against this target per second |
| Bow Shot | Bow Shot | Continuous attacks at weapon rate before global speed |
| Snipe | Arrow, Explosion or Icy Blast | Supply releases or eligible explosions of the selected type per second |
| Herald of Ice | Explosion | Enable the Herald, set hit chance to 1 and supply shatter explosions reaching the target per second |

Use `scenario.eventsPerSecond` only for parts without an automatic rate.
For example, one eligible Icy Blast every four seconds uses 0.25.
Without this value the result is per hit. Optional `killRate` is a consistency
check for Herald explosions. A kill alone establishes no trigger or overlap.
An Icy Blast consumes Freeze. Do not add both explosion variants together.
Each part excludes other hits, secondary projectiles, Frozen Spite fragments,
damage over time, resource limits, cooldown rotations and attack downtime.

- `distanceMetres` is travel distance for Point Blank. `hitChance` is an
  externally specified probability from 0 to 1. Account for accuracy changes
  separately. This model does not infer accuracy from enemy level or evasion.
- `activeBuffs` permits Herald of Ice. `temporaryBuffs` permits Ice Bite I
  or II and Innervate if linked. Conditions are held throughout the sample.
- `enemyAilments` is a set represented as a list of Ignite, Chill, Freeze,
  Shock or Electrocute. It controls conditional damage per ailment type.
  Shock magnitude or other additional damage-taken multipliers are excluded.
- `enemyMitigation` is `"excluded"` or an object with a supplied effective
  `physicalReductionPercent` (0–100) and `resistancePercent` for all four
  keys `Cold`, `Lightning`, `Fire` and `Chaos` (−200 to 100). Values are
  after target debuffs and before penetration. Ordinary elemental penetration
  stops at zero and does not raise negative resistance. No armour curve is inferred.

## Model and limits

The skill uses [GGG character fields](https://www.pathofexile.com/developer/docs/reference),
the [official tree](https://github.com/grindinggear/poe2-skilltree-export/blob/1.0.0/data.json)
and numerical coefficients for levels 1–40 checked against
[Path of Building's skill data](https://github.com/PathOfBuildingCommunity/PathOfBuilding-PoE2/tree/3d6df1a6600976d50131baa5698e606f31e51db5/src/Data/Skills).
The rules implement a bounded direct-hit model, independent of a running
PoB client or an observed game tooltip.

1. Sum mean final weapon rolls by type and multiply by displayed APS for
   weapon DPS. Weapon quality, local speed, local critical chance and rune
   ranges are already reflected in those properties.
2. For skill damage add global attack rolls. Resolve the actual gem level
   including applicable level mods, the selected weapon specialisation,
   character overrides, quest stats and supported equipment modifiers.
   Apply conversion and gains before scaling by resulting damage type.
3. Add applicable increased percentages. Multiply separate more factors,
   damage effectiveness, Point Blank and supplied mitigation by type.
   Expected damage per successful hit includes the [critical damage bonus](https://poe2db.tw/us/Critical_Damage_Bonus).
   Multiply by hit probability and event frequency for expected DPS.
4. Arithmetic uses decimal precision 40. Report numbers to six decimal
   places at most. Compute differences and percentages before display
   rounding. A zero denominator yields a null percentage.

Read `baseline` and optional `candidate` independently. Each side includes
`evidenceSha256` over the selected gear, simulated support change and, for
skill requests, the relevant character, skills, passives and jewels.
Keep the scenario and rule versions alongside this digest. `weapon.totalDps`
includes chaos. A selected skill reports `calculated`, `per-hit`,
`unavailable` or `partial-estimate`. Keep the scenario and `rules` metadata
with the report. The `issues` list distinguishes missing links, stages,
unsupported modifiers, jewel effects and unresolved tree IDs. Review
`unsupported` for source locations and `excluded` for conditional events.

The model supports the English modifiers in the [reader](../scripts/dps_items.py)
and the [listed supports](../scripts/dps_rules.py). It assumes standard
quality, inactive flasks and charms, no bonded rune bonuses, no attribute
stacking or extra weapon sets contributing to one hit. Unsupported
mechanics suppress the skill result. Item and build suggestions cannot
fill missing evidence.

`allowPartialEstimate` defaults to false. Setting it to true permits a
separate `skill.estimate` only when unmapped passive IDs are the sole
unresolved inputs. The ordinary skill DPS remains null. Compare estimates
only for identical unresolved ID sets. Report `delta.estimate` separately.
Never infer that unknown nodes cancel in a comparison.

## Install the passive tree

Only this setup step needs the public tree file. A reviewed copy can be
piped directly to the installer. This command downloads GGG's tagged file
and installs it after checking the exact SHA-256 in the [tree reader](../scripts/dps_tree.py).

```sh
set -o pipefail
curl --fail --silent --show-error --location https://raw.githubusercontent.com/grindinggear/poe2-skilltree-export/1.0.0/data.json |
  python3 -B Rules/PathOfExileSteam.exe/Skills/poe2-simulator/scripts/dps_tree.py
```

The installer writes atomically under
`${XDG_CACHE_HOME:-$HOME/.cache}/windowsagent/poe2/dps/` outside the checkout.
Calculation never downloads or repairs it implicitly. Missing data for
allocated nodes reports `PASSIVE_TREE_REQUIRED`. A corrupt cache reports
`DPS_TREE_DIGEST_MISMATCH` and stops. No other version is loaded. A version
change requires reviewing the formula tables and tests together.
