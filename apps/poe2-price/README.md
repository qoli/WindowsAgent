# PoE 2 controller price overlay

This standalone Windows companion draws a click-through, non-activating price card over the game. It runs in the signed-in user's session. It has no game process access beyond foreground identity, no controller driver and no startup task. The optional Mac companion uses the existing WindowsAgent SFTP and screen capture tools and the local read-only PoE 2 market client.

## Controls

Bind controller buttons in Steam Input with one regular press each. Start `PoE2Price.exe --with-f8` to enable the relay. Both hotkeys are released when the game loses focus. A key that is already registered elsewhere does not block the other.

| Key | Result |
| --- | --- |
| F7 | Acknowledge immediately and request one fresh OCR frame. No game keystrokes and no clipboard dependency. |
| F8 | Acknowledge immediately and request one advanced item copy. If enabled, the same uninterrupted press can request one OCR frame after a verified chord and 700 ms without a clipboard change. |
| Item copy | The foreground clipboard listener also works on its own, without the relay. |
| Right-click the price tray icon | Exit both programs. `PoE2Price.exe --quit` has the same effect. |

In the stash, some controller screens route the letter C to search. F7 avoids C completely. If exact text is needed, the player can open the in-game chat panel before using F8. The application never opens or closes chat, search or inventory. Point at one item until the name appears. A successful lookup is visible for 80 seconds after the final quote. Changing focus dismisses the card. A new lookup supersedes the previous one.

## Data and accuracy

- A fresh PoE item copy is preferred for F8. A focus change, failed chord or intervening clipboard write disarms the timeout. Both clipboard and OCR paths label their source. Failed recognition clears the previous quote, shows a short notice and issues no market query.
- With `PriceCache` enabled, the first request after identification reads the Mac's SQLite store. A hit shows its previous display time during refresh. Every check still runs the pricing path, including provider table expiry. A failure can leave a clearly labelled historical quote on screen. A cached display never extends the lifetime of the underlying price.
- OCR supports the Traditional Chinese controller interface at 2560 × 1440 on `PathOfExileSteam.exe`. It uses one native PNG from the maintained capture helper, validates the foreground process, matched Rule and Windows capture timestamp, and runs the local pinned PP-OCRv6 small model on CPU. No periodic screen reads are needed. The image lives in a private temporary directory for the request. The service never puts OCR text on the clipboard.
- Equipment requires an actionable tooltip. It checks titles twice, validates the base against the translated index, and checks the corruption marker. A comparison panel alone is insufficient. For currency, the service double-checks the stack numerator. A recipe needs the selected marker, reward row and matching tooltip. A ground currency needs a focused pickup label and a matching tooltip. An uncut gem needs its level in the name. Unknown or ambiguous images can be rejected. OCR cannot recover hidden rolls, item level or every modifier.
- Stackable currency, alloys, supported runes and level-specific uncut gems use [poe.ninja PoE2 Exchange](https://poe.ninja/poe2/economy). The app requests the league and category, then calculates the stack total from the exact local match. Rates are cached for up to three minutes. The displayed D amount excludes gold fees. A Radar category can identify the corresponding exchange table. Radar prices are never used for currency.
- For supported uniques and gems, [Radar](https://www.poe2-radar.abrdns.com/) gives an early reference when an unambiguous recent match exists. The authenticated Mac client then queries the official market. Normal, magic and rare gear go straight to the market. Only the validated type, unique name if applicable, identification, corruption and selected numeric conditions are sent. The market sample shows asking prices from up to five matching listings.
- Rare and magic jewels can use supported single-integer percentage modifiers. The pinned Traditional Chinese stat index resolves these to explicit stat IDs. Advanced copies require a prefix or suffix section. The Mac checks the jewel base and stat ID independently. Quest items stay separate from similarly named tradeable items.
- Up to three numeric filters are selected. Most equipment metrics use a floor of 85% of the observed value. Normal bases can use observed item level and quality. Only a successful, complete zero-match response can drop the lowest-priority condition and then the remaining numeric conditions. Unique searches can relax corruption while retaining the exact base and name. The card labels broader matches. A partial response, expired login, rate limit or network failure cannot widen a query. No trade, whisper or travel operation is issued.

## Build and configure

Run from the repository root. The data preparation script verifies the pinned archive entries and includes the upstream licenses in `NOTICE.txt`.

```bash
out=.build/poe2-price
mkdir -p "$out"
curl -fL https://codeload.github.com/Hsiung-Shao/exile-appraiser/zip/7df7e0d468a8b220b6aaeb7d6af0507bb4c1290d -o .build/price-refs.zip
python3 -B apps/poe2-price/prepare.py .build/price-refs.zip "$out"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -H=windowsgui" -o "$out/PoE2Price.exe" ./apps/poe2-price
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -H=windowsgui" -o "$out/PoE2CopyF8.exe" ./apps/poe2-price/copykey
for exe in "$out"/*.exe; do python3 scripts/verify-windows-pe-subsystem.py --expect gui "$exe"; done
```

Place both binaries, `bases.json`, `variants.json`, `jewels.json`, `NOTICE.txt` and the following local settings in a writable directory such as `%LOCALAPPDATA%\PoE2Price`. Set `copy-binding.txt` to `CTRL_ALT_C` on a standard keyboard. Use `WIN_CTRL_C` only where Right Win + Left Ctrl + C maps to logical Ctrl + Alt + C. The relay verifies the logical chord and releases held keys in reverse order.

Example `settings.json` for a paired installation. Match the league and Radar slug to the game. Enable only the features you want. Starting the main executable without `--with-f8` leaves both shortcuts unregistered.

```json
{
  "League": "Conquerors of Wraeclast",
  "RadarSlug": "conquerorsofwraeclast",
  "OfficialMarket": true,
  "DirectOCR": true,
  "TooltipOnTimeout": true,
  "LogItems": true,
  "PriceCache": true,
  "LogQuotes": true
}
```

On the Mac, create a private `~/.local/state/poe2-price` directory with mode 0700. Copy the same three JSON indexes there. Set `connection.json` to mode 0600 and supply the Windows installation directory in SFTP syntax. Enable quote logging on both machines for the price cache.

```json
{
  "folder": "/C:/Users/PLAYER/AppData/Local/PoE2Price",
  "league": "Conquerors of Wraeclast",
  "directOCR": true,
  "tooltipOnTimeout": true,
  "logItems": true,
  "priceCache": true,
  "logQuotes": true
}
```

The Mac requires the configured `use-windows-pc` tools, the sibling `gameGuide` capture helper, the repository's pinned local OCR model and Python dependencies, plus a configured market profile for official lookups. Use the Python environment that runs the repository's OCR reader. Keep credentials on the Mac. The bridge connects outward, opens no listener and holds a single-instance lock. The official market worker allows a fresh F7 observation during an earlier listing request while retaining the market rate gate.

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

```bash
python3 -B apps/poe2-price/history.py --last 5
python3 -B apps/poe2-price/history.py --last 5 --summary
python3 -B apps/poe2-price/history.py --quotes --last 5 --summary
python3 -B apps/poe2-price/history.py --quotes --misses --last 5
```

The first command includes raw text and linked quotes. Adjacent identical copies are folded for this view unless `--repeats` is passed. The quote view includes F7 and successful timeout observations. `--misses` adds displayed failures. Operational diagnostics use `status.log` and the Windows relay's `F8.log`.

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
| `price_queries`, `responses`, `offers` | Search filters, widening attempts, responses and individual sample prices |
| `exchange_rates`, `latest_rates` | Observed and most recent conversion rates, partitioned by league |
| `valued_snapshots`, `price_cache` | Per-check estimates and most recent successful displays by content |
| `latest_items`, `item_prices` | Most recent observation by content and comparable prices for each observation |
| `stash_slots`, `stash_values`, `stash_totals` | Confirmed positions, estimates and partial totals by tab |

Official estimates are medians of up to five sampled asking prices using the latest known exchange rates. The sample is sorted by lowest ask, so this can understate the value of unusual rolls. A partial sample or missing conversion leaves the estimate empty. Currency stack values use the source rate and quantity at the time of the quote. Divine Orbs can also be counted at face value, labelled `denomination`. Check `display_at`, `conversion_at` and `value_method` before comparing old observations. Unknown positions do not contribute to stash totals. Unpriced positions appear in the `unpriced` count.

## Verification

```bash
go test -race ./apps/poe2-price/...
python3 -B -m unittest discover -s apps/poe2-price
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./apps/poe2-price/...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o .build/PriceQA.test.exe ./apps/poe2-price
```

For an authorized interactive Windows test, place the test binary beside the configured applications. Use `PriceQA.test.exe -test.run=TestPassiveOverlay -test.v -overlay-sample=alloy`. An optional `-overlay-brief` closes the sample after six seconds. `-overlay-sample=F7` exercises the overlay's message handler with a real one-frame observation, without injecting keys. Only the user's physical hotkey can confirm Steam Input routing. Keep the test binary out of release ZIPs.

`-overlay-sample=jewel` exercises two explicit stats. The opt-in cache scenarios require `-overlay-cache-key` for the stated stack on the test host. The separate `TestItemClipboardFormats` diagnostic requires `-clipboard-formats-for` with the exact digest of the current game copy. It prints only format IDs after checking foreground identity, item shape and digest. Neither diagnostic emits keys or writes the clipboard.
