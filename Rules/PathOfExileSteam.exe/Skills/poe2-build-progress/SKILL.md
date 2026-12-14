---
name: poe2-build-progress
description: Compare a confirmed Path of Exile 2 character and observed materials with the player's chosen guide and stage. Use to prioritize the next support, skill or gear check. The bundled checklist covers Ice Shot Act 1 only.
---

# Decide the next upgrade

Confirm the selected guide, variant, stage and goal (clearing or boss).
Keep guide targets separate from facts about the character. Never infer a
guide from the character class or the cleanup policy.

1. Start with [profile evidence](../poe2-player-profile/SKILL.md). Use
   [skill links](../poe2-skill-links/SKILL.md) for actual supports. Require
   matching identity and current, scoped evidence for materials. Unknown
   equipment, slots or stacks remain unknown.
2. Use the [reviewed checklist](scripts/poe2_build_progress.py) only for
   the chosen [Ice Shot guide](https://mobalytics.gg/poe-2/builds/ice-shot-deadeye-leveling-guide)
   at Ranger levels 1–13. It covers the first four support links, Frost
   Bomb at level one and basic currency checks on the two equipped hand
   slots. It does not parse a live guide. Check the source again after
   balance changes. A different variant or stage needs its own evidence.
3. Add `"build": "ice-shot-act1"` to the profile request and run the
   existing offline CLI from the repository root with Python 3.10+.
   It uses the standard library and makes no PC, account or market call.

   ```sh
   Rules/PathOfExileSteam.exe/Tools/harness.sh player-state < request.json
   ```

4. Read `build` in the JSON result. Report `next` first when present.
   Explain the target skill, current link, resource, outstanding checks
   and any temporary boss option separately. Check for an existing cut
   gem before recommending a new one. A missing equipped gem is weak
   evidence about storage. Preserve higher-level gems outside this plan.
5. If `next` is null, distinguish blocked requirements from missing evidence.
   For `outside-stage`, `skills-unknown` or `UNSUPPORTED_BUILD`, state the
   gap. Never substitute this checklist for another guide. If the player
   supplies a different stage, identify any manual comparison as such.

Stop at advice. A recommendation grants no permission to fetch, cut,
equip or consume anything in game.
