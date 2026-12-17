---
name: poe2-simulator
description: Run the pinned Path of Building 2 Lua engine offline on macOS. Compare GGG snapshots, PoB XML, share codes, gear and gems. Check upstream PoB2 releases, issues and pull requests for import gaps and calculation discrepancies.
---

# Simulate a PoE2 build

Use Bash and Python 3.10+ on the Mac from the checkout root. This local
Skill needs no game input, Windows, browser, credentials or live trade
access. Never send private builds to a website. Keep inputs and outputs
outside the checkout. For a requested refresh use [player profile](../poe2-player-profile/SKILL.md)
first. Preserve the old export before refreshing for a snapshot comparison.

## Check upstream

Check the public [PoB2 repository](https://github.com/PathOfBuildingCommunity/PathOfBuilding-PoE2)
when asked about updates or known bugs, and when investigating unexplained
import gaps or differences from the game. Routine simulations stay offline.
Use only public version numbers, mechanics, field names and symptoms in
queries. Keep character data, exports and logs local.

1. Read `release` and `revision` from the [lock](references/runtime-lock.json).
   For an existing result also check `engine.release` and `engine.revision`.
   Compare with the [latest stable release](https://github.com/PathOfBuildingCommunity/PathOfBuilding-PoE2/releases/latest)
   and [dev](https://github.com/PathOfBuildingCommunity/PathOfBuilding-PoE2/commits/dev/).
   Record the check date, tag, commit IDs and relevant changes since the pin.
2. Search both open and closed [issues](https://github.com/PathOfBuildingCommunity/PathOfBuilding-PoE2/issues)
   and [pull requests](https://github.com/PathOfBuildingCommunity/PathOfBuilding-PoE2/pulls).
   For missing passives, quest rewards or ascendancy effects, revisit
   [#2835](https://github.com/PathOfBuildingCommunity/PathOfBuilding-PoE2/issues/2835),
   [#2836](https://github.com/PathOfBuildingCommunity/PathOfBuilding-PoE2/issues/2836),
   [#2866](https://github.com/PathOfBuildingCommunity/PathOfBuilding-PoE2/pull/2866)
   and [#2825](https://github.com/PathOfBuildingCommunity/PathOfBuilding-PoE2/pull/2825).
   Follow linked fixes and check the actual diff for the affected mechanic.
3. Link relevant reports and give their current status. Distinguish closed
   without merge, merged into dev, released and present in the local engine.
   Verify inclusion against the target revision before claiming a fix.
   Separate upstream reports from locally reproduced results. If GitHub is
   unavailable, mark upstream status unverified and retain offline results.

Keep the pinned runtime, lock and cache unchanged during a review. If asked
to test a candidate, isolate its source, lock and cache from production.
Compare identical requests with the same LuaJIT, CLI, skill parts and
encounter settings. Report changes in stats, coverage and warnings.
Only change the production pin on an explicit upgrade request.

## Run

1. Select the exact character by name, the matched export, or the user's
   PoB 2 XML or share code. Use the skill and effect the player wants.
   Check the [JSON contract](references/simulator.md) for fields, settings,
   import gaps, comparisons and native exports. Do not infer the player's
   allocations from a guide. For other skills or subskills, use the
   returned `skillOptions` for their exact group, name and part.
2. Set the same encounter for all cases. State the enemy, distance, quest
   assumptions and temporary conditions. Only supply settings supported by
   this PoB version. For [market](../poe2-market/SKILL.md) results pass only
   each row's `item`. Exclude prices, seller data and travel references.
3. Pass one request to the [launcher](../../Tools/harness.sh). For an offline
   synthetic equipment and support example use exactly this command from
   the repository root.

```sh
p=Rules/PathOfExileSteam.exe
"$p/Tools/harness.sh" simulate < "$p/Skills/poe2-simulator/references/simulate.json"
```

4. Read the version, source time, active skill and part, actual settings,
   coverage, warnings and shortfalls on **each** result. Compare native
   `stats.TotalDPS`, `AverageDamage`, life, defences and resource costs
   independently. Use the same metric throughout. Report skipped effects
   or missing IDs even for equal gaps on both sides. Exclude a disabled
   skill or a setup with a level, attribute or reservation deficit.
   Recompute the whole combination and each step in the purchase order.
   A simulation grants no travel, purchase, or inventory permission.

On nonzero exit preserve the JSON error on stderr and stop. No retry or
substitution of a different calculator. If `POB_SETUP_REQUIRED` is returned,
the separate one-time installation uses `"$p/Tools/harness.sh" simulate-setup`
without stdin. It downloads pinned public dependencies and compiles them
in a private cache with Xcode command line tools. See
[runtime details](references/simulator.md#runtime).

For an explicitly requested standalone weapon DPS calculation or to
reproduce the previous direct-hit model use the
[legacy contract](references/legacy.md) and its separate `dps` command.

## Local components

The [installer](scripts/pob_runtime.py) verifies the [release lock](references/runtime-lock.json).
The [CLI](scripts/poe2_simulator.py) validates the request and calls the
[headless adapter](scripts/pob_cli.lua) in an isolated process. The old
[entry point](scripts/poe2_dps.py), [item reader](scripts/dps_items.py),
[model](scripts/dps_model.py), [rules](scripts/dps_rules.py) and
[tree reader](scripts/dps_tree.py) only serve the explicit legacy command.
