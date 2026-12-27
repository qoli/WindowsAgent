---
name: poe2-price-history
description: Read recent local PoE2 observations and successful historical quotes, including timestamps, providers, samples and conditions. Match clipboard descriptions to a personal stash snapshot within one league.
---

# Review local price history

Use this for previously seen items and historical evidence. For fresh official asking prices use [market](../poe2-market/SKILL.md) separately. For public aggregate estimates use [Radar](../poe2-market-radar/SKILL.md). History never proves possession or a sale. A stash match describes a saved position at snapshotAt only.

Use Python 3.10+ with standard SQLite on the Mac. The [reader](scripts/price_history.py) opens `~/.local/state/poe2-price/prices.sqlite3` in read-only mode with a consistent transaction, including committed WAL content. Do not copy the database alone, checkpoint it, run migrations or start the price service. No PC, network, login or game input. Keep JSON output private.

From the checkout root supply the exact league. Select one command per request.

```sh
Rules/PathOfExileSteam.exe/Tools/harness.sh price-history --league "Conquerors of Wraeclast" --limit 30
Rules/PathOfExileSteam.exe/Tools/harness.sh price-history --league "Conquerors of Wraeclast" --stash "$STASH"
```

Recent mode groups identical clipboard descriptions, newest observation first. Optionally filter name or base by substring with `--name` and set `--limit` from 1 to 500. Other sources stay separate. The latest observation can have failed even when an earlier successful quote exists. Report observedAt separately from quote.responseAt and quote.displayedAt. Include provider, price, conditions, sampleCount, samples, partial and cachedFrom when available. Null sample counts and estimates mean unavailable. An estimate is historical and may cover the whole stack.

For a personal stash.json supply `--stash`. Inspect coverage, gaps and each tab, page, row and column. EXACT compares all copied fields and section lines after line-ending and header parsing. VISIBLE_AFFIXES compares the visible description after projecting advanced modifier annotations and roll ranges, preserving actual rolls and corruption. Explain this lower evidence level. AMBIGUOUS, NAME_ONLY, UNMATCHED, MISSING_EVIDENCE and NO_SUCCESSFUL_QUOTE carry no price. Never transfer OCR or name-only prices to stash entries. Repeated positions with identical content can share historical evidence without establishing separate trades. PARTIAL retains usable results. An empty league history means no evidence. Never substitute another league.

For synthetic validation only, append `--db fixture.sqlite3` for a supplied local schema-compatible database. Errors exit nonzero with stderr. Stop on an unavailable or incompatible database.
