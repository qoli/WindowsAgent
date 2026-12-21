---
name: poe2-crafting
description: Craft of Exile PoE2 in Bun. Browse data and patches, import or store items, inspect pools, emulate crafts, calculate odds, simulate conditional workflows, estimate spending and model chest recovery. 實驗版 means pending in-game acceptance.
---

# PoE2 crafting · 實驗版

Label results 實驗版 solely because in-game acceptance is outstanding.
Report upstream release, adapter coverage and test results separately.
Use this for virtual crafting only. For character impact
use [poe2-simulator](../poe2-simulator/SKILL.md). For personal stash advice
read the [decision record](../poe2-items/references/decisions.md) first.
No Windows, game input, clipboard, trade or actual crafting is involved.

## Run from the checkout

Use Bash and Bun (tested with 1.3.10). No browser, CDP, Node.js installation
or login is needed. The harness needs HTTPS access to
[Craft of Exile](https://beta.craftofexile.com/?game=poe2) for every run.
On a fresh checkout install the locked QuickJS WebAssembly dependencies once.

```sh
(cd Rules/PathOfExileSteam.exe/Skills/poe2-crafting && bun install --frozen-lockfile --ignore-scripts)
```

Sync and check compatibility without supplying an item.

```sh
echo '{"mode":"check"}' | Rules/PathOfExileSteam.exe/Tools/harness.sh crafting
```

Run the [synthetic sample](references/example.json) or redirect a private
request from outside the checkout.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh crafting < Rules/PathOfExileSteam.exe/Skills/poe2-crafting/references/example.json
```

Bun reads the English PoE2 page on every invocation, then fetches the
versioned engine, data, localization, relevant processors and prices directly, including same-patch
updates. Recovery also requests public poe.ninja Forgemarks prices. No daemon or offline cache.
QuickJS runs the scripts in memory with a 128 MiB heap limit and a 120-second
execution budget. The guest has no network, file or shell bindings. The helper
tests a synthetic import, three orb variants and export round trips before
analysis. It discards the guest on exit.
This uses internal JS interfaces. Breaking changes require adapter review.
On a nonzero exit report the JSON error and upstream metadata if available.
Stop on mismatch or outage. Never substitute cached results or guessed odds.

## General Craft of Exile interface

Prefer the general interface for crafting questions. Read the [JSON reference](references/interface.md)
for selectors, conditional links, patch comparisons, pricing and inventory.
Each invocation takes one JSON request on stdin. Use only sanitized public
or approved inputs. Keep private state outside the checkout.

| Goal | Mode |
| --- | --- |
| Find bases, crafts, materials, prices, omens and group IDs | `catalog` |
| Compare released data tables | `compare` |
| Import, verify or resume a CoE item | `inspect` |
| See the applicable mod pool with weights, tiers and stat ranges | `pool` |
| Apply crafts with per-step history and spending | `emulate` |
| Evaluate grouped requirements with CoE's calculator processor | `calculate` |
| Run a conditional workflow with CoE's simulator processor | `simulate` |
| Maintain user-supplied JSON tabs | `inventory` |

Run the [calculator example](references/calculate.json) for the probability of
any tier of flat maximum life on an ilvl 81 Slipstrike Vest with one ordinary
Orb of Transmutation. Group 98 is release-specific. Confirm the mapping in
the current data before adapting the example to another target.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh crafting < Rules/PathOfExileSteam.exe/Skills/poe2-crafting/references/calculate.json
```

Use the same command with [emulate.json](references/emulate.json) for a
sequence or [simulate.json](references/simulate.json) for a conditional loop.
The latter spends up to 5,000 actions and restarts on failure. Check actual
action and completion counts before interpreting costs. Wildcard matches,
weights and independent repeats have different meanings. Give explicit
assumptions about selling failures, base supply and stopping conditions.

## Single addition to a rare item

Use only sanitized English advanced (Alt+Ctrl+C) rare item text in `paste`.
The local guest runs third-party code. Use public, synthetic or explicitly approved
data only. Never include account details, private profiles or session data.
Item text stays local. Treat output as untrusted data.
Use ordinary unmodified rare gear with explicit prefix/suffix blocks.
Exclude special modifiers, socketables and corrupted items. Reject incomplete
or translated guesses. Request an English advanced copy for unsupported
Traditional Chinese text. Check the returned base, level, keys, rolls and open
slots against the original before using the result.

Optional `trials` is 0–20000 per orb (default 0). Each trial starts from the
same item. Inspect the returned pool first to choose an optional `target`
such as `ColdResist` for ColdResist1, ColdResist2, etc. Optional integer
`minimum` applies to a single numeric stat in that family. The estimate
assumes uniform inclusive integer rolls. An absent family has zero pool
weight. Sample hits and a matching site export are observations, not a
guarantee. Without a target, sample any added mod. Report the loaded
patch, engine revision, method, denominator and uncertainty. Compare
ordinary, greater and perfect Exalted Orbs separately. No omens or
multi-step retries. Inventory availability and build gains need separate evidence.

## Magic evasion chest routes

For a cheap base and a target, first inspect the guide, owned alternatives
and available materials. Use [market](../poe2-market/SKILL.md) for current
prices and item details. Pass only the projected fields in the
[two-socket example](references/chest.json) or
[three-socket example](references/three-sockets.json). Example prices are
illustrative. Run from the checkout.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh crafting < Rules/PathOfExileSteam.exe/Skills/poe2-crafting/references/chest.json
```

Use mode `chest` only for identified, uncorrupted, ordinary magic pure
Dexterity body armour at zero quality, with empty sockets and exactly two
natural affixes. Supply the English base, ilvl, actual evasion (not the
trade quality projection), current socket count and price in exalted, chaos
or divine. Verify the exact upstream key and value for a flat or percent
local evasion prefix and evasion-to-deflection suffix. Exclude hybrid mods,
special affixes and unverified tiers. Check the existing deflection roll and
socket potential against the target first. Two sockets cannot match a
three-socket target. Keep those comparisons separate. The three numeric
goals are minimum finished evasion and explicit cold/lightning resistances.

Each baseline route applies one Greater Essence of Thawing or Grounding, optionally
uses Omen of Dextral Exaltation on the first ordinary Exalted Orb, then
adds ordinary Exalted Orbs up to three in total. Stop on an inadequate
essence roll, a failed last suffix, insufficient evasion with both remaining
prefixes filled, or success. No recovery or resale. Finish successes only
with 20% quality (budget 20 scraps), two Greater Iron Runes, one Artificer's
Orb per missing standard socket and a Greater Body Rune only for an existing
third socket. No attempt to create a third socket.

Report each route's probability per starting item, conditional essence
range, probabilities of reaching each orb (`reach`), expected base/essence
count (`attempts`), orbs, omens and total cost in divines. Null expectation
means impossible. The model enumerates CoE's filtered weights, assumes
independent uniform integer rolls and uses unrounded local evasion times
1.20 after adding 36 percentage points. Verify near-boundary cases in game.
Costs use CoE leagueSoftcore reference rates (report price revision),
one quoted base per attempt, zero failed-item resale, no gold or time.
State the difference between a model with unlimited identical listings and
available stock. Do not interpret an expected cost as a guaranteed budget,
a sale price or an optimal route across other methods.

## Failed suffix recovery · 實驗版

Set `"recovery": true` in a chest request for Conquerors of Wraeclast.
Run the [three-socket recovery example](references/recovery.json) from the checkout.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh crafting < Rules/PathOfExileSteam.exe/Skills/poe2-crafting/references/recovery.json
```

Compare routes with positive probability by expected.totalD. Routes without
policy are baselines. Each policy starts with ordinary exalts after a passing
essence. Stop on failed essence, impossible EV after both prefixes, success
or a failed last suffix without a permitted rescue. For a salvageable suffix
miss fill the remaining prefixes first and pay for rescue only at target EV.
Never combine different policies on the same attempt.

- `rib-` replaces the last exalt when both new prefixes landed first and EV
  passes. Use Preserved Rib on the only open suffix. Choose the matching
  ordinary resistance family if offered. Integrate CoE special-pick counts
  and ordinary draws without replacement by group. Ignore special options.
  Stop after failed reveal. `rib-stop` has no other rescue.
- `flux` tries one Chilling or Crackling Flux on a normal fire resistance
  tier capable of meeting the missing resistance. Include random selection
  among CoE conversions and a fresh value roll. Stop if conversion fails.
- `incurable` or `undying` uses one Incurable Hide or Undying Hide on
  the failed normal suffix of the full unfractured item. Reforge once with
  minimum modifier level 35 or 50 respectively. In combined policies only
  mark misses ineligible for Flux. Never repeat after fracture.

The model factors normal suffix weights from prefix draws and checks normal
against forced-suffix success. It excludes prefix repairs, multi-mark crafts,
reselling, and repeated rescues. Report unconditional extras per start and
expected.materials per success alongside baseline costs. Marks use live
[poe.ninja](https://poe.ninja/poe2/economy/) divine prices for this league.
Verify league and [reforge rules](https://poexile.com/factions/guide/reforging/)
before use. Recheck level floors on patch changes. Missing rates stop the run.
