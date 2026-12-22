---
name: poe2-exchange
description: Check PoE2 Currency Exchange (通貨交易所) reference prices, trading volume and trends on poe.ninja. Convert and total quantities in Divine, Exalted and Chaos Orbs for one league.
---

# Currency Exchange

Use [the read-only client](scripts/run.mjs) from the checkout root with Bun
and internet access. It queries public poe.ninja statistics. No sign-in,
browser or game is required. It places no orders and writes no files.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh exchange <<'JSON'
{"league":"Conquerors of Wraeclast","items":[
  {"type":"Currency","name":"Orb of Extraction"},
  {"type":"Runes","name":"Greater Storm Rune","quantity":2}
]}
JSON
```

Supply exactly one of the requested league or `"character":"CharacterName"`.
The latter reads the matching saved league from
`$XDG_STATE_HOME/windowsagent/poe2/userProfile/<name>/data/poe_profile.json`
(default state root `~/.local/state`). Only the league and category go online.
Check the saved profile date. Never guess a league from the example.

Request 1–100 entries. Use an exact English name (case insensitive) or
poe.ninja item ID in `name`. Quantity defaults to one positive whole unit.
Use the exchange category key for `type`, including `Currency`, `Runes`,
`Essences`, `Ritual` (omens), `Abyss` (bones), `Forgemarks`, `SoulCores`
and `Delirium`. The same item can appear multiple times and counts each time.

Report league, source and retrieval time. Prices are estimates, with no
guarantee of immediate execution, order depth or gold fees. Each row gives
unit and subtotal values. Volume is poe.ninja's traded value in Divine,
a liquidity indicator. Change is the source sparkline's percentage change.
Unknown metrics stay null. Use the first category's exchange rates throughout.

Read JSON on stdout. If any item is absent, ambiguous or unpriced, report
the gap and only the priced subtotal. The full total stays null. Invalid
requests, unavailable profiles, empty categories, network failures and
invalid source data exit nonzero with a JSON error on stderr.
For offline questions use only supplied reports and preserve their dates.
