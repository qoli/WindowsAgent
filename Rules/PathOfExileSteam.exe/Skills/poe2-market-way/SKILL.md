---
name: poe2-market-way
description: Check POE2WAY public reference prices in Exalted Orbs for Chinese or English names, white bases by item level and exceptional variant, uniques by corruption and roll groups, exchange items, or one or all pages of a saved personal PoE2 stash. Supports offline SQLite comparisons.
---

# Compare POE2WAY references

Use this local Skill for POE2WAY行情. Use [poe2-market](../poe2-market/SKILL.md) for official listings, [poe2-market-radar](../poe2-market-radar/SKILL.md) for Radar trends or [poe2-price-history](../poe2-price-history/SKILL.md) for prior personal checks. A reference never authorizes a transfer, listing or disposal. Do not infer a destination or current ownership.

Run [the CLI](scripts/way.py) via Bash from the checkout on Mac. It needs Python 3.10+, the prepared price app dictionaries `bases.json`, `variants.json`, `appraisal.json` in `~/.local/state/poe2-price` or `--state DIR`, and the exact league. Snapshot projection also needs Go 1.23+ with the module dependencies already cached. It compiles [the local adapter](scripts/project.go.txt) with the price app via a temporary build overlay. It never starts the running app, contacts Windows or uses GGG credentials.

## One item

```sh
H=Rules/PathOfExileSteam.exe/Tools/harness.sh
"$H" market-way --league "$LEAGUE" --name '崇高石'
"$H" market-way --league "$LEAGUE" --query '{"kind":"unique","name":"Svalinn","base":"Crucible Tower Shield","variant":"standard"}'
"$H" market-way --league "$LEAGUE" --query '{"kind":"base","base":"烏鐵護手","level":80,"variant":"q24"}'
"$H" market-way --league "$LEAGUE" --query '{"kind":"base","base":"Blacksteel Gauntlets","level":83,"variant":"socket","sockets":2}'
"$H" market-way --league "$LEAGUE" --query '{"kind":"unique","name":"史瓦林","base":"磨煉塔盾","variant":"standard","rolls":[{"kind":"explicit","template":"#最大符文保護","value":55,"min":50,"max":100}]}'
"$H" market-way --league "$LEAGUE" --query '{"kind":"exchange","base":"Exalted Orb"}'
```

Resolve an exact Traditional Chinese or English name. For example, `--name Svalinn` returns AMBIGUOUS when both the original and Runemastered (符煉) entries share the name. Use the observed base as shown above for the original. The standard/corrupted flag alone cannot distinguish their bases. Disambiguate using kind and, for a unique, base. A unique by name defaults to standard edition without roll matching. Use `corrupted` for the corrupted edition. Supply only observed implicit or explicit ranges. Each template needs one # and an entry in the app vocabulary. Base level is item level 1–100. Use normal by default, q24 for exceptional 24–26%, q27 for 27–30%, or socket with a count of 1–6 for the exceptional socket table. Keep these groups separate. For a confirmed lineage support use kind lineage and its exact base. Never guess a missing level, edition or roll.

## Saved personal stash and offline comparison

```sh
"$H" market-way --league "$LEAGUE" --stash "$STASH" --tab 1 --db "$WAY_COPY"
"$H" market-way --league "$LEAGUE" --stash "$STASH" --db "$WAY_COPY"
```

Use the personal stash.json itself and the one-based tab index. Omit --tab for all pages. Compare snapshotAt (whole snapshot) with pageAt (selected tab's verifiedAt). Each position also records its own pageAt for all-page reports. Missing timestamps remain null. Confirm league independently if the snapshot omits it. Positions remain separate even for identical fingerprints. The app's parser reconstructs item evidence from the saved header and sections. Missing sections, unresolved entries, unsupported items and incomplete pages stay visible. This reads saved tab.items only. Counters do not supply item details.

Append --db to any command for offline-only lookup against a specified stable POE2WAY SQLite copy. The helper copies the database and any committed WAL to temporary storage, rejects changes during copying and never refreshes missing or stale references online. Without --db the price app's MarketData uses a separate cache in `~/.cache/windowsagent/poe2-market-way`. Only the public table selector, exact league and optional catalog unique key reach POE2WAY. Never upload private snapshots, coordinates, raw text or rolls. Run sequentially within the app's request limits. The lookup budget is 120 seconds across the report and at most nine seconds per distinct query. Keep stdout private.

## Read the result

Check result, source, league, snapshotAt, generatedAt, coverage, gaps and every item's status, query and quote. PARTIAL can include useful references. A null quote is unknown. Never substitute zero. Invalid input or storage failure exits nonzero. Do not switch leagues or providers on error.

- **孔數以 observedSockets 為準。query.sockets=0 只代表不限孔數。** For example, observedSockets=2 with query.sockets=0 means a two-socket item compared against all socket counts. If observedSockets is absent, report the count as unknown. Never infer zero sockets from the query or a missing observation.
- Report WHITE_BASE_ONLY as 僅白裝底材，未計詞綴 for magic or rare gear. Never present it as the price of the finished item.
- For bases and uniques quote.rows[0] gives low, ex and high in E (25th percentile, median and 75th percentile), n listings and first/last sample dates. Check day, band, variant, fetched (Unix seconds), cached and exPerDiv. The app checks the 14-day base or 7-day unique window, at least three listings and three-hour cache validity.
- Only groups MATCH supplies additional rows. Conditions reference zero-based query.rolls indices. Each group covers only its matched conditions. Do not infer the presence, absence, value or price contribution of any other affix. These rows require at least five listings and may overlap. Do not add them. A groupGap leaves the edition reference available. NO_ROLLS is edition-only.
- Exchange rows give ex per unit, hour as UTC hour end in Unix seconds and volume over 24 hours. The cache lasts one hour. Stack size is separate. Do not invent percentiles for exchange data.
