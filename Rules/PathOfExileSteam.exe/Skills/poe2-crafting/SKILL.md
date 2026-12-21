---
name: poe2-crafting
description: Experimental (實驗版) Craft of Exile PoE2 integration. Check the latest upstream engine and data, inspect legal affix pools, compare Exalted Orb odds and simulate a single addition on an existing rare item.
---

# PoE2 crafting · 實驗版

Use this for virtual crafting only. Label results 實驗版. For character impact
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
current versioned engine, data and localization directly, including same-patch
updates. Only these public assets are requested. No daemon or offline cache.
QuickJS runs the scripts in memory with a 128 MiB heap limit and a 120-second
execution budget. The guest has no network, file or shell bindings. The helper
tests a synthetic import, three orb variants and export round trips before
analysis. It discards the guest on exit.
This uses internal JS interfaces. Breaking changes require adapter review.
On a nonzero exit report the JSON error and upstream metadata if available.
Stop on mismatch or outage. Never substitute cached results or guessed odds.

## Input and interpretation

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
