---
name: poe2-market-radar
description: Estimate Traditional Chinese PoE2 uniques from a saved personal stash using public Radar prices, 24-hour changes and sweep signals. Compare original and Runemastered variants before considering crafting.
---

# Review saved uniques

Use Python 3.10+ with its standard library. From the checkout root run the following with the supplied personal stash.json and exact league name or Radar slug.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh market-radar --stash "$STASH" --league "Conquerors of Wraeclast"
```

For offline review append `--offline "$DATA"` where the directory contains `status.json` and `<slug>/items.json`. Never fetch missing files in offline mode. The [CLI](scripts/radar.py) otherwise downloads only [public league metadata](https://www.poe2-radar.abrdns.com/data/status.json) and the selected public export on that host. All stash matching happens locally. No Windows session, game input, account, cookie or official trade request is needed. Keep stdout private. Errors exit nonzero with stderr. Never substitute another league or treat an error as an empty stash.

Report snapshotAt, latestAt, per-item quote.at and coverage. Check differences in age before using a quote. A PARTIAL result can contain useful matches. Inspect gaps and each item status. Coverage concerns 傳奇 entries only. The join requires name_tw, base_tw from the copied header and exact corruption state. Keep every position even when fingerprints repeat. Never price missing or ambiguous identities by name alone. Estimates count priced positions once per currency. Divine and exalted totals are alternatives.

Interpret change24h and listingsChange24h as ratios (multiply by 100 for percent). The separate trend label is Radar's general signal. Use swept24h for the history-based 被掃貨 tag, with null indicating insufficient evidence. See the [public window format](https://www.poe2-radar.abrdns.com/static.js). A signal cannot establish who purchased anything.

For an original item, CANDIDATE means a same-name Runemastered counterpart exists with the corresponding English base and corruption state. Check variant and upgrade.status. The runemasteredMinusOriginal spread excludes material costs. No recipe or eligibility has been verified. Do not include hypothetical upgrades in stash totals. For current asking prices use [official market lookup](../poe2-market/SKILL.md) separately when requested. This report grants no permission to trade, craft or move items.
