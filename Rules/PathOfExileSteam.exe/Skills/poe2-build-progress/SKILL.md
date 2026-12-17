---
name: poe2-build-progress
description: Save the player's chosen Path of Exile 2 Build as structured JSON alongside a character snapshot. Resume that Build and recommend the next upgrade from the saved guide and available character evidence.
---

# Use the character's working profile

Read `character.name` from the [snapshot](../poe2-snapshot/SKILL.md) or
[matched character export](../poe2-player-profile/SKILL.md). Use the
evidence already available to the Harness. Do not ask the player to repeat
a visible name or infer one from a class, level or previous conversation.

Use Bash and Python 3.10+ from the checkout. For a saved character look in
`${XDG_STATE_HOME:-$HOME/.local/state}/windowsagent/poe2/userProfile/`.
Set `profile` to the folder matching `character.name` in the saved snapshot.
With multiple characters use the matching panel or export. Never use the
newest folder as a character selector. Pass `snapshot.json` directly on
stdin. The panel handoff returns the same object. The command also accepts
its `character` object. No PC, login or web request is needed.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh build-progress < "$profile/snapshot.json"
```

Read `build.guide` on stdout. For `unbound` report that this character has
no saved Build. Never borrow another character's guide or collection selection.

## Compare owned gear before shopping

Read the [decision record](../poe2-items/references/decisions.md) for
reserved items, crafting goals and changes since the last snapshot.

For equipment advice, read the matching snapshot's `stash.json_path`
and [item coverage](../poe2-snapshot/references/evidence.md) first. Check
the actual descriptions for compatible upgrades, including items on sale
and combinations that preserve attribute and resistance requirements.
Compare against equipped gear and the selected stage. Report tab index,
row and column for useful candidates. Use [PoB2](../poe2-simulator/SKILL.md)
for supported comparisons with complete inputs. Never invent missing stats
or pass clipboard text as a GGG item. State the snapshot age and gaps,
including legacy headers. Missing evidence cannot rule out owned upgrades.
Recommend purchases only after considering available owned alternatives.
Do not withdraw, delist or sell items as part of a recommendation.

## Save a chosen guide

When the player chooses or changes a Mobalytics [Build](../poe2-build-search/SKILL.md),
review the rendered guide and its selected stage. Keep the browser reader's
JSON in a private file named by `reviewed`. Pass its complete `guideSource`
along with the snapshot. Stop on a reader error or missing tree. A bookmark,
list of notable names or written ascendancy order cannot supply node IDs.

```sh
python3 - "$profile/snapshot.json" "$reviewed" <<'PY' | Rules/PathOfExileSteam.exe/Tools/harness.sh build-progress
import json, sys
snapshot, page = [json.load(open(path, encoding="utf-8")) for path in sys.argv[1:]]
print(json.dumps({**snapshot, "guideSource": page["guideSource"]}))
PY
```

Optional `notes` on the request can record reviewed stage bounds, gameplay
goals, gear priorities and rotation. Keep these separate from source data.
For a manually authored plan use `build` with structured skill targets
or equipment priorities. Never use this route to save a Mobalytics summary.

The active report is `build.json` in the character folder. Each imported
guide has a dated `GuideReport/` directory with the source projection and
the normalized report. `metadata.source_file` is relative to the profile.
New snapshots leave the chosen Build intact.

- Read `passive_tree.active_spec.allocated_node_ids` and `node_groups`
  for main, weapon sets and ascendancy. Keep author priorities separate.
  These IDs describe guide targets. Player allocations require independent
  evidence. Do not interpret the combined count as the number of points spent.
- Read `skills.active_skill_groups`, `skill_targets` and
  `items.active_item_interpreted_details` for the active setup. Match other
  stages by ID across `loadout_sets.variants`, `passive_tree.other_specs`,
  `skills.other_sets` and `items.other_sets`.

Use the snapshot's dated panel, stash and optional currency image for advice.
For an automated [link comparison](scripts/poe2_build_progress.py), pass the
full matching player-state request instead of the panel name. Use one skill
target per link. Optional `minLevel`, `maxLevel`, `gearSlots`, gem requirements
and priorities come from the saved guide. Check [links](../poe2-skill-links/SKILL.md),
missing evidence and `next` before advising. Treat saved files as historical
evidence. Report stderr error codes on failure. No item operations are authorized.
