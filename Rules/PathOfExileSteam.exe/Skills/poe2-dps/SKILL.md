---
name: poe2-dps
description: Calculate PoE2 weapon DPS and individual bow skill hits offline. Compare matched GGG character exports, simulate market item swaps or compare support gems. Report missing passive IDs separately from conditional estimates.
---

# Compare DPS

Use the [launcher](../../Tools/harness.sh) from the checkout, Bash and
Python 3.10+ with the standard library. No game, browser, login, PC or
trade request is involved. Calculation reads one JSON object on stdin and
writes one report on stdout. Keep private inputs and reports outside the
checkout. Never supply credentials, travel references or an entire listing.

1. Select the [saved character export](../poe2-player-profile/SKILL.md)
   by the supplied character name. For current data use that Skill's
   refresh only when requested. Preserve the earlier export before refresh
   for a before/after comparison. A Build describes targets, not allocations.
2. For weapon DPS alone use `{"baseline":{"weapon":ITEM}}` with the full
   item object in place of `ITEM`. For a character use `baseline` containing
   the matched export or `{"character":{"name":"Example"}}`. Add one
   `skill` and `scenario` for skill damage. Distinguish arrows, shards and
   explosions. Use the [input and model contract](references/contract.md).
3. For a comparison use exactly one of `compare.snapshot`, `compare.items`
   or `compare.support`. For [market](../poe2-market/SKILL.md) candidates
   project only each selected row's `item`. Preserve the original weapon
   set, hit chance, buffs and enemy conditions. Disclose every assumption.
4. Run once. A synthetic example needs no external data or passive cache.

```sh
p=Rules/PathOfExileSteam.exe
"$p/Tools/harness.sh" dps < "$p/Skills/poe2-dps/references/example.json"
```

Report the source time, selected part, conditions, changed slots, weapon
DPS and skill result separately. Compare `delta` before display rounding.
A per-hit result needs an observed or explicitly modelled event rate to
yield DPS. Never multiply shards or extra arrows by a presumed target count.
An item simulation cannot establish equipability or authorize a transaction.

On success inspect `skill.status`, `issues`, `unsupported` and
`passives.unresolved` inside each side. Missing evidence leaves the affected
number null. Set `allowPartialEstimate` only for a requested, clearly labelled
estimate excluding unresolved passives. Never promote `estimate` to measured
or complete DPS. On nonzero exit preserve stderr's `error.code` and stop.

## Rules and dependencies

The [calculator](scripts/poe2_dps.py) calls the [property and modifier reader](scripts/dps_items.py)
and [single-hit model](scripts/dps_model.py) with [pinned skill rules](scripts/dps_rules.py).
The [tree reader](scripts/dps_tree.py) verifies GGG's public data locally.
Only its separate [setup command](references/contract.md#install-the-passive-tree)
writes the operator cache. Never change source or rule version on a mismatch.
