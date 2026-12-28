# PoE 2 controller price overlay

This standalone Windows companion shows up to three click-through price notifications over the game without taking focus. It runs in the signed-in user's session. It has no game process access beyond foreground identity, no controller driver and no startup task. The optional Mac companion uses the existing WindowsAgent SFTP and screen capture tools and the local read-only PoE 2 market client.

## Controls

Bind one controller button to **F8** as a regular press in Steam Input. Keep the key down for the duration of the physical press. Leave turbo, pulse sequences and custom double-press or hold activators off. The relay classifies the gesture locally and releases F8 on focus loss.

| Gesture | Result |
| --- | --- |
| Tap F8 once | Wait 250 ms after release for a second press, then acknowledge and request one advanced item copy. |
| Tap F8 twice | Press again within 250 ms of the first release. Releasing the second tap requests one fresh OCR frame when `DirectOCR` is enabled. This gesture sends no copy chord. |
| Hold F8 | At 420 ms on either press, dismiss all notifications and cancel the pending lookup immediately. Releasing the button does nothing. |
| Item copy | The foreground clipboard listener also works on its own, without the relay. |
| Right-click the price tray icon | Exit both programs. `PoE2Price.exe --quit` has the same effect. |

`TooltipOnTimeout` enables one OCR attempt after a verified single-tap copy leaves the clipboard unchanged for 700 ms. It is independent of double-tap OCR. Enable the corresponding settings on the Mac as well. A double tap with direct OCR disabled sends no copy chord.

In the stash, some controller screens route the letter C to search. Double-tap F8 to avoid typing C. For exact text, open the in-game chat panel before a single tap. The application never opens or closes chat, search or inventory. Point at one item until the name appears.

## Notifications

The newest result appears in full above two shorter summaries. Each result expires **80 seconds after its own final quote**. A fourth result removes the oldest. Summaries keep their original price, name, source, comparison context and remaining time. For smart pricing they show the selected round or a labelled loose reference.

A new lookup cancels any unfinished request. The acknowledgement, cache preview, Radar estimate and live rounds all update the same front slot. During capture, earlier results briefly move out of the way so that OCR can read the next tooltip. A failed read shows a short notice, then restores any unexpired results with their original deadlines. Restoration creates no new lookup or history entry. Holding F8, leaving the game window or starting a stash scan clears the whole stack.

## Automatic startup

The optional [Rule-linked application manager](../../docs/design/rule-linked-applications.md) starts `PoE2Price.exe --with-f8` the first time the approved game process is in the foreground. Approve the main executable and `PoE2CopyF8.exe` together. They stay alive across Alt+Tab and exit with the game. Quitting the main app prevents automatic relaunch for this game instance. When updating a linked installation, remove the binding first, wait for both processes to exit and update both hashes before enabling it again. The Mac bridge has an independent lifetime.

To run manually, start `PoE2Price.exe --with-f8`. Starting it without the flag enables clipboard listening alone. The manager leaves existing independent instances alone.

## Automatic stash scans

The overlay recognizes the WindowsAgent `poe2/snapshot` Action for `PathOfExileSteam.exe`. On entry it dismisses all notifications and cancels any lookup, pending OCR and public table prefetch. During the scan, pending F8 gestures are dropped, the relay skips its copy chord and clipboard notifications bypass the price cache and all markets. Completion, failure and cancellation release the overlay. The next manual request works even for the identical item. Nothing is replayed or shown at the end.

The Windows companion reads the existing loopback Event Stream pending Action index on port 8788 using the signed-in user's `%LOCALAPPDATA%\gameGuide\windows-capture-agent\event-api.token`. It verifies each candidate with `GET /v1/action-invocations/{id}` on loopback port 8787. Only a matching streaming invocation in `RUNNING` or `CANCELLING` can renew quiet mode. The token stays on the Event Stream connection. This needs no Rule changes, game input, Mac connection or external listener.

The app checks on startup, before new input and before displaying delayed results. While a card, prefetch or scan is active, a separate timer checks every 200 ms. Each probe has a 100 ms budget. A lost connection releases quiet mode two seconds after the last confirmed active state. If the local services or token are unavailable, automatic suppression cannot be guaranteed. Manual checks remain available. `status.log` records signal loss, recovery and transitions without clipboard text.

With `LogItems` on Windows and `logItems` on the Mac, the overlay can archive observed item text separately. It lets the scanner read first and only accepts the same clipboard sequence with the game still in the foreground. Very fast changes, clipboard contention and a full queue can skip copies. The snapshot Action owns the inventory and positions. The archive is supporting evidence only.

## Data and accuracy

- A single tap prefers a fresh PoE item copy. A focus change, failed chord or intervening clipboard write disarms the timeout. Both clipboard and OCR paths label their source. Failed recognition shows a short notice and issues no market query.
- With `PriceCache` enabled, the first request after identification reads the Mac's SQLite store. A hit shows its previous display time during refresh. Every check still runs the pricing path, including provider table expiry. A failure can leave a clearly labelled historical quote on screen. A cached display never extends the lifetime of the underlying price.
- OCR supports the Traditional Chinese controller interface at 2560 × 1440 on `PathOfExileSteam.exe`. It uses one native PNG from the maintained capture helper, validates the foreground process, matched Rule and Windows capture timestamp, and runs the local pinned PP-OCRv6 small model on CPU. No periodic screen reads are needed. The image lives in a private temporary directory for the request. The service never puts OCR text on the clipboard.
- Equipment requires an actionable tooltip. It checks titles twice, validates the base against the translated index, and checks the corruption marker. A comparison panel alone is insufficient. For currency, the service double-checks the stack numerator. A ground currency needs a focused pickup label and a matching tooltip. An uncut gem needs its level in the name. Unknown or ambiguous images can be rejected. OCR cannot recover hidden rolls, item level or every modifier.
- In 符形組合, double-tap F8 with the selected row and its reward panel both visible. OCR checks the selection arrow, row and matching title. For a skill gem it reads the gem's own level separately from the character requirement. The official search checks each uncorrupted listing for the same gem and level, leaving quality and sockets open. A missing or conflicting level stops the search. A support gem without a level uses its name. For 奇術熔劑, both panels must agree on the level before the app looks up the exact Expedition exchange entry.
- Stackable currency, alloys, supported runes and level-specific uncut gems use [poe.ninja PoE2 Exchange](https://poe.ninja/poe2/economy). The app requests the league and category, then calculates the stack total from the exact local match. Rates are cached for up to three minutes. The displayed D amount excludes gold fees. A Radar category can identify the corresponding exchange table. Radar prices are never used for currency.
- Djinn Barya and Inscribed Ultimatum use one official Instant Buyout search at the exact area level. The bridge checks each listing for the trial count and any Victorious, Cowardly or Deadly tag. It examines the first five low asks, or ten for a tagged ticket, and keeps up to five matches. The total shown is for the area level before checking individual tickets. A complete five-match sample uses the middle three converted prices. Sparse or incomplete samples and missing rates cannot create a numeric stash estimate. Missing properties never trigger an unrestricted lookup. OCR requires both visible properties and a selected panel. Quest items remain unpriced.
- For supported uniques and gems, [Radar](https://www.poe2-radar.abrdns.com/) can give an early reference when an unambiguous recent match exists. Official searches use the authenticated read-only Mac client. No trade, whisper or travel operation is issued.
- The standard search uses up to three numeric filters, including supported single-integer jewel percentages. Most metrics use 85% of the observed value. Only a complete zero-match response permits widening. Normal bases can use item level and quality. The standard unique lookup can relax corruption while retaining base and name. Quest items stay separate.

## Smart equipment comparisons

With `SmartPricing` and `OfficialMarket` enabled on Windows and the paired bridge configured below, identified magic, rare and unique weapons, armour, accessories and jewels use a [local Qwen4 review](research/qwen4/README.md). Tap F8 once for the full advanced rolls. When a unique has no visible roll ranges, the card can show a labelled Radar reference and prompt for a single tap. Double-tap OCR relies on independently confirmed visible lines. Currency, uncut gems, maps, flasks and normal bases keep their existing paths.

1. Windows sends a bounded projection of the item. The Mac verifies its base, variant, rarity, corruption, numeric values and modifier templates. Qwen4 sees translated item fields and chooses local row numbers. A separate review accepts or rejects each candidate group, even on items with three or fewer modifiers. The model receives no raw copy, market prices, credentials, seller data or trading capability.
2. The bridge constructs up to three distinct searches for a single use case. It starts at the observed integer minima, then relaxes continuous rolls. A later group may omit a reviewed secondary condition. Skill levels, movement speed and protected combinations stay constrained. The local model cannot supply search IDs, values or prices. No acceptable group or model failure produces a review notice. The app never substitutes an unfiltered base for a rejected plan.
3. Each row shows the changed condition and the sample size against total matches. The official client requests the first five low asks. Known stronger outliers, such as a jewel with additional movement speed, are flagged. With five comparable offers and complete rates, the card shows the second through fourth prices after conversion. Values below one Divine use Exalted Orbs when possible. Sparse samples and missing rates retain original currencies. These are asking prices. The screen does not establish realized sale value.
4. The primary row preserves the most conditions. Ties favor five comparable listings, then three or four, then one or two. Ties within a group favor the earlier, closer search. A dropped-condition row alone is marked as a loose reference and cannot value an item. A rate limit, partial response or timeout stops further rounds and preserves earlier complete results. A new lookup, scan or loss of focus cancels unfinished rounds.
5. The lookup has a 22-second budget and spaces successive rounds by at least 3.8 seconds. With price caching enabled, the Mac can reuse a complete per-round sample for five minutes or a complete empty result for 45 seconds. The key covers the strategy, dictionary, source, full normalized market request and observed comparison rolls. The card keeps the original sample time. Historical cards remain separate, with an explicit warning for old search results.

## Build and configure

Run from the repository root. The data preparation script verifies the pinned archive entries and includes the upstream licenses in `NOTICE.txt`. The printed modifier count describes the narrower jewel index. Use the number of keys in `appraisal.json` under `modifiers` to verify the smart template count in the Windows log.

```bash
out=.build/poe2-price
mkdir -p "$out"
curl -fL https://codeload.github.com/Hsiung-Shao/exile-appraiser/zip/7df7e0d468a8b220b6aaeb7d6af0507bb4c1290d -o .build/price-refs.zip
python3 -B apps/poe2-price/prepare.py .build/price-refs.zip "$out"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -H=windowsgui" -o "$out/PoE2Price.exe" ./apps/poe2-price
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -H=windowsgui" -o "$out/PoE2CopyF8.exe" ./apps/poe2-price/copykey
for exe in "$out"/*.exe; do python3 scripts/verify-windows-pe-subsystem.py --expect gui "$exe"; done
```

Place both binaries, `bases.json`, `variants.json`, `jewels.json`, `appraisal.json`, `NOTICE.txt` and the following local settings in a writable directory such as `%LOCALAPPDATA%\PoE2Price`. Set `copy-binding.txt` to `CTRL_ALT_C` on a standard keyboard. Use `WIN_CTRL_C` only where Right Win + Left Ctrl + C maps to logical Ctrl + Alt + C. The relay verifies the logical chord and releases held keys in reverse order.

Example `settings.json` for a paired installation. Match the league and Radar slug to the game. Enable only the features you want.

```json
{
  "League": "Conquerors of Wraeclast",
  "RadarSlug": "conquerorsofwraeclast",
  "OfficialMarket": true,
  "SmartPricing": false,
  "DirectOCR": true,
  "TooltipOnTimeout": true,
  "LogItems": true,
  "PriceCache": true,
  "LogQuotes": true
}
```

On the Mac, create a private `~/.local/state/poe2-price` directory with mode 0700. Copy the same four JSON indexes there. Set `connection.json` to mode 0600 and supply the Windows installation directory in SFTP syntax. Enable quote logging on both machines for the price cache.

```json
{
  "folder": "/C:/Users/PLAYER/AppData/Local/PoE2Price",
  "league": "Conquerors of Wraeclast",
  "smartPricing": false,
  "directOCR": true,
  "tooltipOnTimeout": true,
  "logItems": true,
  "priceCache": true,
  "logQuotes": true
}
```

For intelligent comparisons, use the same generated `appraisal.json` on both hosts. Add the lowercase SHA-256 from `shasum -a 256 "$out/appraisal.json"` as `appraisalSha256` to the private Mac configuration, and set the integer `qwenPort` to the local server port. Run the exact `qwen4-35b-a3b-ud-iq4_xs` model with the loopback chat completions endpoint and structured output. The bridge neither starts the model nor follows redirects. Keep the shared `research/qwen4` Python module and prompt files alongside the bridge. Set `smartPricing` on the Mac first and verify the index and SFTP startup messages in `status.log`. Then enable `SmartPricing` on Windows. The example settings keep the feature disabled until both hosts are ready.

The Mac requires the configured `use-windows-pc` tools, the sibling `gameGuide` capture helper, the repository's pinned local OCR model and Python dependencies, plus a configured market profile for official lookups. Use the Python environment that runs the repository's OCR reader. Keep credentials on the Mac. The bridge connects outward, opens no listener and holds a single-instance lock. The official market worker allows a fresh double-tap observation during an earlier listing request while retaining the market rate gate.

```bash
source "$HOME/.agents/skills/use-windows-pc/scripts/resolve-pc.sh"
export WINDOWS_AGENT_HTTP_ORIGIN
python3 -B apps/poe2-price/market_bridge.py --start
```

Omit `--start` to run the bridge in the foreground. After a settings or catalog change, restart the companions. If the Mac is offline, Windows can still perform public exchange and Radar lookups. OCR and official market lookups report failures, and enabled journals queue locally.

## Private records

`~/.local/state/poe2-price/prices.sqlite3` is the primary database. The Mac creates a separate snapshot per check, retaining its observed item, complete attempt sequence, original offers and final display state. Each snapshot points to the response used for its valuation. The bridge imports existing JSONL on first use and tracks durable file offsets for incremental recovery. The SQLite transaction commits before appending and syncing the JSONL mirror. A retry uses the same event ID. Back up the live database with the SQLite backup API so committed WAL pages are included.

The lookup key combines the league, source and a digest of the observed content. All item rolls and stack counts participate. Only Windows line endings and trailing newlines are normalized for clipboard keys. OCR uses its own digest including the visible stats. The app waits up to 1.15 seconds for a cache response before continuing. Quotes older than 48 hours are excluded from the overlay cache. The database keeps them for historical analysis.

`items.jsonl` holds only accepted item text with its original line endings. `quotes.jsonl` holds the source, request ID, observed identity, conditions, provider responses, quoted amounts and display or cancellation events. Each event has its own ID. A clipboard lookup's `checkId` matches its raw item ID. OCR never creates a raw copy. Files stay in the private Mac state directory. Windows holds up to 512 pending records, removed after a durable append. If this queue fills, the app reports the failure in `status.log`. Do not publish the state directory or pending files.

On the next bridge start with logging enabled, SQLite upgrades existing ledgers to schema version 4 in a transaction. Scanner copies use a separate Windows `scan-pending` folder capped at 1,024 entries. The bridge processes the manual queue first and acknowledges each scanner event after SQLite commits it. A repeated delivery of the same event ID is idempotent. Scanner rows carry `source='poe2/snapshot'` and `outcome='copy_only'`. They stay out of the manual JSONL journals, recent checks, price cache and stash totals. To count observed copies by run, use a read-only connection.

```sql
SELECT invocation_id, league, COUNT(*) AS observed_copies
FROM scan_copies
GROUP BY invocation_id, league
ORDER BY MAX(copied_us) DESC;
```

```bash
python3 -B apps/poe2-price/history.py --last 5
python3 -B apps/poe2-price/history.py --last 5 --summary
python3 -B apps/poe2-price/history.py --quotes --last 5 --summary
python3 -B apps/poe2-price/history.py --quotes --misses --last 5
```

The first command includes raw text and linked quotes. Adjacent identical copies are folded for this view unless `--repeats` is passed. The quote view includes direct OCR and successful timeout observations. New direct requests are recorded as `F8-double`. Older records keep their original trigger. `--misses` adds displayed failures. Operational diagnostics use `status.log` and the Windows relay's `F8.log`.

## Investigating prices and stash contents

The clipboard cannot establish ownership or position. Ordinary and advanced copies supply item text. Neither contains a tab name, coordinates or an instance ID. An OCR action label can sometimes identify a stash panel. It cannot identify an individual cell. Two physically different items can produce identical text. A merchant offer, equipped item, and owned stash item can all have a price.

The following commands run locally on the Mac. Reads use a read-only SQLite connection. `--name` matches name, base, class or recorded modifier. The default list deduplicates identical clipboard contents within one league. Use `--ocr` to inspect recognized items separately.

```bash
python3 -B apps/poe2-price/portfolio.py --hours 24 --limit 20
python3 -B apps/poe2-price/portfolio.py --kind currency --ids
python3 -B apps/poe2-price/portfolio.py --name 閃電傷害 --json
python3 -B apps/poe2-price/portfolio.py --ocr
python3 -B apps/poe2-price/portfolio.py --stash
```

Only assign a position after confirming the tab, slot and corresponding check ID. A slot can be a grid coordinate or a named currency pocket. The same slot has one current entry per league. To move or sell an item, clear its old slot. Use `--replace` alongside `--assign` to replace an occupied slot. These commands update the local ledger only. They never operate the game.

```bash
python3 -B apps/poe2-price/portfolio.py --assign "$tab" "$slot" "$check_id"
python3 -B apps/poe2-price/portfolio.py --unassign "$tab" "$slot"
```

| SQLite objects | Contents |
| --- | --- |
| `snapshots`, `records`, `copies`, `modifiers` | One check, its ordered evidence, original item text and recorded modifiers |
| `scan_copies` | Optional scanner text, grouped by invocation, with no price or inferred position |
| `price_queries`, `responses`, `offers` | Search filters, widening attempts, responses and individual sample prices |
| `reviewed_rounds` | Plan and sample identity, time, reuse, comparable count, converted count and frozen low, median and high values |
| `exchange_rates`, `latest_rates` | Observed and most recent conversion rates, partitioned by league |
| `valued_snapshots`, `price_cache` | Per-check estimates and most recent successful displays by content |
| `latest_items`, `item_prices` | Most recent observation by content and comparable prices for each observation |
| `stash_slots`, `stash_values`, `stash_totals` | Confirmed positions, estimates and partial totals by tab |

Smart displays link to the selected request within the same check and plan, including when events arrive out of order. Only five complete, comparable and converted asks produce a numeric estimate. Each reviewed round uses its original conversion table. The raw offers remain in official order. An individual comparison can be inspected with this read-only query, binding the desired check ID.

```sql
SELECT p.attempt, q.conditions, p.match_count, a.comparable, a.sampled_at, a.reused,
       a.low_d, a.median_d, a.high_d, p.event_id = s.response_id AS selected
FROM snapshots s JOIN responses p USING (check_id)
JOIN reviewed_rounds a ON a.response_id = p.event_id
LEFT JOIN price_queries q ON q.check_id = p.check_id AND q.request_id = p.request_id
WHERE s.check_id = ? ORDER BY p.attempt;
```

Standard official estimates are medians of up to five sampled asking prices using the latest known exchange rates. The sample is sorted by lowest ask, so this can understate the value of unusual rolls. A partial sample or missing conversion leaves the estimate empty. Currency stack values use the source rate and quantity at the time of the quote. Divine Orbs can also be counted at face value, labelled `denomination`. Check `display_at`, `conversion_at` and `value_method` before comparing old observations. Unknown positions do not contribute to stash totals. Unpriced positions appear in the `unpriced` count.

## Verification

```bash
go test -race ./apps/poe2-price/...
python3 -B -m unittest discover -s apps/poe2-price
python3 -B -m unittest discover -s apps/poe2-price/research/qwen4
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./apps/poe2-price/...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o .build/PriceQA.test.exe ./apps/poe2-price
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o .build/RelayQA.test.exe ./apps/poe2-price/copykey
```

In an isolated Windows test directory, run `RelayQA.test.exe` with `POE2_PRICE_GESTURE_QA=1` to verify gesture delivery to a private, hidden window. This test takes no hotkey and sends no game input. Run `PriceQA.test.exe -test.run=^TestHoldCancelsPendingOverlay$ -test.count=3` to check cancellation, including late OCR and price responses.

For an authorized interactive Windows test, place the test binary beside the configured applications. Use `PriceQA.test.exe -test.run=TestPassiveOverlay -test.v -overlay-sample=alloy`. An optional `-overlay-brief` closes the sample after six seconds. `-overlay-sample=F8-double` exercises the overlay's message handler with a real one-frame observation, without injecting keys. Only the user's physical hotkey can confirm Steam Input routing. Keep the test binary out of release ZIPs.

`-overlay-sample=jewel` exercises two explicit stats. The opt-in cache scenarios require `-overlay-cache-key` for the stated stack on the test host. The separate `TestItemClipboardFormats` diagnostic requires `-clipboard-formats-for` with the exact digest of the current game copy. It prints only format IDs after checking foreground identity, item shape and digest. Neither diagnostic emits keys or writes the clipboard.
