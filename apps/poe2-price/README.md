# PoE 2 controller price overlay

This standalone Windows companion shows up to three click-through price notifications over the game without taking focus. It runs in the signed-in user's session. An optional single-tap mode reads the selected item in the foreground Steam client. It uses no controller driver or startup task. The optional Mac companion uses the existing WindowsAgent SFTP and screen capture tools and the local read-only PoE 2 market client.

## Controls

Bind one controller button to **F8** as a regular press in Steam Input. Keep the key down for the duration of the physical press. Leave turbo, pulse sequences and custom double-press or hold activators off. The relay classifies the gesture locally and releases F8 on focus loss.

| Gesture | Result |
| --- | --- |
| Tap F8 once | Wait 250 ms after release. With `MemoryTooltip` enabled, read the highlighted stash or backpack item once without sending any keys. The default setting requests an advanced item copy. |
| Tap F8 twice | Press again within 250 ms of the first release. Releasing the second tap requests one fresh OCR frame when `DirectOCR` is enabled. This gesture sends no copy chord. |
| Hold F8 while a lookup or result is visible | At 420 ms on either press, dismiss all notifications and cancel the pending lookup. Pricing stays enabled. |
| Hold F8 with no lookup or result visible | Pause pricing. The next hold resumes pricing, even while the short pause notice is still visible. Releasing the button does nothing. |
| Item copy | The foreground clipboard listener also works on its own, without the relay. |
| Right-click the price tray icon | Exit both programs. `PoE2Price.exe --quit` has the same effect. |

In copy mode, `TooltipOnTimeout` enables one OCR attempt after a verified single-tap copy leaves the clipboard unchanged for 700 ms. It is independent of double-tap OCR. Enable the corresponding settings on the Mac as well. A double tap with direct OCR disabled sends no copy chord.

Pause and resume each show a 2.5-second status notice. Hover over the price tray icon to check for a pause. The setting lasts across focus changes and clears on process restart. While paused, tapping F8 skips game memory, item copies and OCR. Manual clipboard updates are skipped without reading the text, logging items or replaying them later. Independent stash scans keep their own copy-only records and suppress all gestures during the scan. Update the overlay and F8 relay together so the relay can distinguish a pause from a scan.

In copy mode, some controller screens route the letter C to stash search. Double-tap F8 to avoid typing C. In memory mode, neither tap sends a copy chord, even if a read fails. The application never opens or closes chat, search or inventory. Point at one item until the name appears.

## Optional controller memory read

The Windows x64 price executable has an explicit `--read-tooltip` mode for the Steam client. This mode reads the foreground game's memory directly. [GGG's third-party policy](https://www.pathofexile.com/developer/docs) prohibits direct game interaction and warns of immediate account termination. Read-only access still carries that risk. The same risk applies when you set `MemoryTooltip` to `true` on Windows. The default is `false`. Update the Mac bridge, overlay and F8 relay together. A mismatch between the relay and overlay blocks taps.

In memory mode only a completed single tap triggers a read. The overlay checks the current game window, reads the selected item once, then closes its handle. No Rule, Action, screenshot or clipboard is needed for item identification. The Windows app uses the same market pipeline and separate `memory` cache keys. A missed read gives a short notice. Double-tap to request OCR separately. Quest cards are identified by their typed label and never priced. Manual clipboard copies and scanner archival keep their existing behavior.

Both paths resolve the current gamepad highlight in the stash or backpack grid, match it to one item, then check the card's ownership, displayed labels, base, rarity and corruption twice. Old cards can still have their visibility bit set after focus moves. A missing or ambiguous highlight cannot authorize a price. No window activation, keyboard input, clipboard access, OCR, Rule call, persistent log, market request or bridge connection occurs in the diagnostic mode.

The diagnostic writes a single JSON record to redirected standard output and exits. Only `status=ITEM` contains an item. `EMPTY_CELL` means a highlight without a matching item, `NO_SELECTION` means no recognized grid highlight, and `NO_TOOLTIP` means the selected slot lacks a usable bound card. Changed, unsupported and ambiguous observations return no item. Metrics use the overlay parser. A requirement level does not establish an item level. The visible card does not establish advanced roll ranges or affix sources. Other layouts, client updates, hidden details and comparison panels require separate validation.

## Notifications

The newest result appears in full above two shorter summaries. Each result expires **80 seconds after its own final quote**. A fourth result removes the oldest. Summaries keep their original price, name, source, comparison context and remaining time. For smart pricing they show the selected round or a labelled loose reference.

The overlay uses Noto Serif TC Bold for item names, Noto Sans TC for details and Noto Sans TC Black for prices. At startup it checks that Windows can select all four families, including Noto Sans TC Medium. If any are missing, it retains Microsoft JhengHei UI and Segoe UI Black. The selected families appear in `status.log`. No fonts are installed by the app.

A new lookup cancels any unfinished request. The acknowledgement, cache preview, Radar estimate and live rounds all update the same front slot. During capture, earlier results briefly move out of the way so that OCR can read the next tooltip. A failed read shows a short notice, then restores any unexpired results with their original deadlines. Restoration creates no new lookup or history entry. Holding F8, leaving the game window or starting a stash scan clears the whole stack.

## Automatic startup

The optional [Rule-linked application manager](../../docs/design/rule-linked-applications.md) starts `PoE2Price.exe --with-f8` the first time the approved game process is in the foreground. Approve the main executable and `PoE2CopyF8.exe` together. They stay alive across Alt+Tab and exit with the game. If the main process exits while the owner is still alive, the manager suppresses automatic relaunch for that game instance and binding. A child exit alone cannot identify the cause. Check the application log for an explicit tray exit request. When updating a linked installation, remove the binding first, wait for both processes to exit and update both hashes before enabling it again. The Mac bridge has an independent lifetime.

To run manually, start `PoE2Price.exe --with-f8`. Starting it without the flag enables clipboard listening alone. The manager leaves existing independent instances alone.

## Automatic stash scans

The overlay recognizes the WindowsAgent `poe2/snapshot` Action for `PathOfExileSteam.exe`. On entry it dismisses all notifications and cancels any lookup, pending OCR and public table prefetch. During the scan, pending F8 gestures are dropped, the relay skips its copy chord and clipboard notifications bypass the price cache and all markets. Completion, failure and cancellation release the overlay. The next manual request works even for the identical item. Nothing is replayed or shown at the end.

The Windows companion reads the existing loopback Event Stream pending Action index on port 8788 using the signed-in user's `%LOCALAPPDATA%\gameGuide\windows-capture-agent\event-api.token`. It verifies each candidate with `GET /v1/action-invocations/{id}` on loopback port 8787. Only a matching streaming invocation in `RUNNING` or `CANCELLING` can renew quiet mode. The token stays on the Event Stream connection. This needs no Rule changes, game input, Mac connection or external listener.

The app checks on startup, before new input and before displaying delayed results. While a card, prefetch or scan is active, a separate timer checks every 200 ms. Each probe has a 100 ms budget. A lost connection releases quiet mode two seconds after the last confirmed active state. If the local services or token are unavailable, automatic suppression cannot be guaranteed. Manual checks remain available. `status.log` records signal loss, recovery and transitions without clipboard text.

With `LogItems` on Windows and `logItems` on the Mac, the overlay can archive observed item text separately. It lets the scanner read first and only accepts the same clipboard sequence with the game still in the foreground. Very fast changes, clipboard contention and a full queue can skip copies. The snapshot Action owns the inventory and positions. The archive is supporting evidence only.

## Data and accuracy

- In copy mode, a single tap requests a fresh PoE item copy. A focus change, failed chord or intervening clipboard write disarms the timeout. Both clipboard and OCR paths label their source. Failed recognition shows a short notice and issues no market query.
- With `PriceCache` enabled, the first request after identification reads the Mac's SQLite store. A hit shows its previous display time during refresh. Every check still runs the pricing path, including provider table expiry. A failure can leave a clearly labelled historical quote on screen. A cached display never extends the lifetime of the underlying price.
- OCR supports the Traditional Chinese controller interface at 2560 × 1440 on `PathOfExileSteam.exe`. Both triggers take one native PNG through the maintained capture helper. The Mac locates panels and requests [OCR of that capture](../../docs/design/ppocr-directml-runtime.md#ocr-on-a-stored-capture) from WindowsAgent. It checks the process, Rule generation, Windows timestamp, PNG digest and original RGB digest of every crop. Both PP-OCRv6 Small models run on DirectML adapter 0. The temporary Mac image is removed after the request. OCR never writes to the clipboard.
- Equipment requires an actionable tooltip. It checks titles twice, validates the base against the translated index, and checks the corruption marker. A comparison panel alone is insufficient. For currency, the service double-checks the stack numerator. A ground currency needs a focused pickup label and a matching tooltip. An uncut gem needs its level in the name. Unknown or ambiguous images can be rejected. OCR cannot recover hidden rolls, item level or every modifier.
- In 符形組合, double-tap F8 with the selected row and its reward panel both visible. OCR checks the selection arrow, row and matching title. For a skill gem it reads the gem's own level separately from the character requirement. The official search checks each uncorrupted listing for the same gem and level, leaving quality and sockets open. A missing or conflicting level stops the search. A support gem without a level uses its name. For 奇術熔劑, both panels must agree on the level before the app looks up the exact Expedition exchange entry.
- Stackable currency, alloys, supported runes and level-specific uncut gems use [poe.ninja PoE2 Exchange](https://poe.ninja/poe2/economy). The app requests the league and category, then calculates the stack total from the exact local match. Rates are cached for up to three minutes. The displayed D amount excludes gold fees. A Radar category can identify the corresponding exchange table. Radar prices are never used for currency.
- Djinn Barya and Inscribed Ultimatum use one official Instant Buyout search at the exact area level. The bridge checks each listing for the trial count and any Victorious, Cowardly or Deadly tag. It examines the first five low asks, or ten for a tagged ticket, and keeps up to five matches. The total shown is for the area level before checking individual tickets. The card groups matching tickets by their original ask currency. A complete five-match sample can use the middle three converted prices for the ledger. Sparse or incomplete samples and missing rates cannot create a numeric stash estimate. Missing properties never trigger an unrestricted lookup. OCR requires both visible properties and a selected panel. Quest items remain unpriced.
- Wombgifts (胎贈) have currency rarity but use individual listings. One official search matches the exact translated base and item level. The bridge examines up to ten low asks and keeps the first five with the same Hiveblood cost (巢裔之血). The hit count covers the level before the cost check. A different cost is excluded. Incomplete evidence prevents a stash estimate. OCR requires independent confirmation of both fields. Missing fields stop the lookup without a base-only search or a currency quote.
- The controller and OCR use the same exact ticket and Wombgift checks. A ticket's item level cannot substitute for its area level. The controller keeps the three named Ultimatum tags, rejects conflicting tags and stops at item notes.
- Magic and rare Waystones with an exact catalog tier from 1 through 16 use the same tier, rarity, identification and corruption for a comparison. A returned card says `換界石同階參考`. Map modifiers are outside this query. The ledger keeps the offers as a reference and excludes the card from cached prices and stash values.
- For supported uniques and gems, [Radar](https://www.poe2-radar.abrdns.com/) can give an early reference when an unambiguous recent match exists. Official searches use the authenticated read-only Mac client. No trade, whisper or travel operation is issued.
- The standard search uses up to three numeric filters, including supported single-integer jewel percentages. Most metrics use 85% of the observed value. Only a complete zero-match response permits widening. Normal bases can use item level and quality. The standard unique lookup can relax corruption while retaining base and name. Quest items stay separate.

## Optional POE2WAY references

Set `POE2Way` to `true` in Windows `settings.json` and `poe2way` to `true` in the Mac's `connection.json`. Both default to off. Copy the same prepared indexes, including `appraisal.json`, to both computers. The bridge needs [way_market.py](way_market.py) and [way_source.py](way_source.py) beside it. The usual F8 controls, scan suppression and 80-second notifications also apply to these checks.

After the SQLite preview, eligible items can receive a reference while the primary lookup runs. A verified official comparison keeps its selection, currencies and conditions. A missing or stale reference leaves the primary result intact. An available primary price is shown immediately and allows up to three more seconds for a cross-check within the existing lookup budget.

| Item | How to read the reference |
| --- | --- |
| [Unique](https://www.poe2way.com/market/uniques) | Match exact English name, base and corruption. The same-edition median includes all rolls. For an advanced copy, use the most specific matching buckets with at least five listings. Show up to three pairs, or singles if there are no eligible pairs, in sample-count order. The groups can overlap. A card without ranges shows only the edition. A generic Prism of Belief result does not compare skill options. |
| [White base](https://www.poe2way.com/market/bases) | Match the exact base and item-level band. Keep exceptional quality thresholds of 24% and 27% separate from exceptional socket counts. The official search can relax exceptional quality within its bracket. A generic search cannot verify the extra socket. |
| Magic or rare equipment | Request the ordinary white base only after the primary search ends without a selected comparison. The label `僅白裝底材，未計詞綴` excludes the value of the finished item. |
| [Exchange](https://www.poe2way.com/market/browse) | poe.ninja remains primary. For a tagged lineage support or an unlevelled support recipe, require exact membership in the appropriate market table. Compare per-unit D values using each source's own exchange rate. At a ratio of 2× or greater show both sources and flag the discrepancy for review. If the primary price is unavailable, the reference uses the observed quantity. |

The general listing median requires at least three listings. The unique and base tables cover up to 7 and 14 days respectively. Each row shows the actual sample dates and count. Exchange timestamps show the end of the last completed hour. Wombgifts, trial tickets, unidentified equipment, level-specific support and skill gems, waystones and quest items keep their existing routes.

Windows uses `way-query.json` and a request-specific `way-offer-<id>.json` over the existing SFTP channel. The ordinary mailbox stays available. The Mac checks dictionary membership and compares numerical rolls locally. The site receives the league, table selectors and, for a unique's option groups, a public `name::base` key. It receives no item copy, roll, OCR image, seller note, account or trade session. The public site supplies JSON at `/api/market/item-values` and embeds the exchange table in `/market/browse`. The bridge decodes JSON without running page scripts. These website formats can change. No running Arc session is required.

The Mac keeps public data in `poe2way.sqlite3` for up to one hour for exchange rates and three hours for equipment. It rechecks league and source dates on cache hits. Public impact and reference lookups share a network lock, space requests at least one second apart and observe HTTP 429 cooldowns. Each lookup has a nine-second public-data budget. There is no background crawl or replay of cancelled checks.

The normal quote journal records the request, raw E percentiles, exchange rate, sample time and counts, bucket indices, cache state or failure code. Displays identify the reference by `wayRequestId`. A reference-only result or a cross-source discrepancy uses SQLite outcome `reference`. It contributes no valuation, conversion rate or priced preview. A separate selected official result remains eligible under its usual rules.

### Using POE2WAY price impact and modifier combinations

For identified rare and magic items copied with advanced details, the optional impact index complements the slot weights. It requires the two POE2WAY switches above, the paired v5 planner and a pinned Mac index. OCR, unique rolls and ordinary copies keep their existing comparisons. The normal planning request carries an opt-in flag. The Mac requests only the relevant English page from [the public modifier table](https://www.poe2way.com/api/db-option-values?page=quivers&locale=en&view=page). It sends no item-specific fields.

- Match the base to a single page and require an approved explicit trade ID, matching local tier and exact numeric bounds for each roll. Both bounds of added damage must match. Runes, crafts, enchants, fractured and desecrated modifiers keep their own official domains.
- An upward association with at least 100 listings can add up to 20 ranking points. The contribution shrinks below T2. For T1 or T2 and an overall effect of at least 2×, keep the numeric threshold within the tier unless the tier effect is below 1. For added damage the threshold uses the tier's mean lower bound. A cross-tier comparison is labelled `跨階參考` and cannot produce a valuation.
- Every combination needs distinct, fully matched members with an upward or flat verdict. Resolve only provider IDs and exact, unambiguous labels anchored by those IDs on the same page. A group needs at least 20 listings and 1.25× impact. Only the strongest eligible combination contributes, up to 32 points. Preserve the local buyer compatibility rules and all mandatory rolls. Include a fourth compatible condition up front when needed to protect a strong stat or complete the group.
- The selected row can show the item's actual tier, the association across tiers, a complete combination, and their separate sample counts. These statistics guide selection. Only sampled official offers determine the quoted native currencies and the SQLite valuation. The plan response and final display journal record the source date, counts, floor decisions, scores, groups and cache state or the reason for local-only selection.
- The public impact cache lasts six hours. Require the same league and reject source data older than 72 hours. A refresh has a three-second budget inside planning. A missing index, unsupported page, stale data, timeout or public service failure leaves the original weight table in control. Transient page failures have a five-minute backoff. Removing `wayImpactSha256` disables the impact layer independently of the existing reference lookups.

Build the index offline using saved public English modifier pages, one `<slug>.html` per page. For example, save [quivers](https://www.poe2way.com/db/quivers/en) as `quivers.html` and [strength boots](https://www.poe2way.com/db/mods/boots-str/en) as `boots-str.html`. Preserve their download times. Use a new private output directory.

```bash
python3 -B apps/poe2-price/prepare_way_impact.py --state "$STATE" --pages "$PAGES" --output "$AUDIT/impact"
```

Install `way_impact.py` beside the bridge. Copy the generated `way_impact.json` to the private Mac state directory and set `wayImpactSha256` in `connection.json` to the printed SHA-256. The separate generated `poe2way.sqlite3` is suitable for offline replay. Keep the live public cache in place when updating. The bridge can fill missing page entries on demand.

## Weighted equipment comparisons

With `SmartPricing` and `OfficialMarket` enabled on Windows and the paired bridge configured below, identified magic, rare and unique weapons, armour, accessories and jewels use the [local affix weights](affix_weights.csv) and [slot overrides](affix_overrides.csv). With memory mode enabled, a single tap uses the visible item fields. Only an advanced copy supplies roll ranges. Double-tap OCR independently confirms visible lines. Currency, uncut gems, maps, unique flasks and charms, and normal bases keep their existing paths.

Identified magic and rare flasks and charms use [local flask affixes](flask_affixes.csv). The table covers [life flasks](https://poe2db.tw/tw/Life_Flasks), [mana flasks](https://poe2db.tw/tw/Mana_Flasks) and [charms](https://poe2db.tw/tw/Charms). The bridge verifies the base, type, value and modifier side against the local pool. It checks one prefix and one suffix together, relaxes their values, and allows a single-condition reference only if no comparable pair was found. A single observed roll also produces a reference. Neither a reference nor a search with fewer than five comparable offers can set a stash estimate. Remaining charges, base recovery and implicit charm resistances are excluded. The local charge reduction threshold maps to a negative maximum on the market. Charm duration has its own trade ID.

The stash footer can show both X Equip and Y Withdraw. The OCR reader accepts this combination only when the labels, alignment and Y button agree on one controller row. Other conflicting actions still stop recognition.

The first row shows the selected comparison, including its full conditions. The other rows show how their requirements differ from the first row. Each currency has its own price and sample count. A rare bow with three loose asks of 4, 110 and 170 Divine shows all three and a spread warning. A loose group cannot supply a stash estimate.

1. Windows sends a bounded projection. The Mac verifies item identity, normalizes positive numeric lines against the pinned trade vocabulary and applies `affix-weights-v5`. Update both companions together. The planner runs locally without a language model. It keeps skill levels, movement speed, protected pairs, actual attack damage and decimal weapon critical chance when available. Five explicit charge rates keep up to three decimal places, including fractional flask charges per second. Two or more distinct explicit elemental resistances can use a combined minimum. Unrelated high-scoring modifiers cannot form a group solely on their scores.
2. The Mac chooses at most three searches. Windows sends the plan ID and round number for each one. Start with original thresholds, then try nearby values and an approved subset if needed. A complete sample with every listing excluded can still trigger relaxation, even above 100 hits. With usable results above 100 hits, the bridge can refine the first group or tighten between two numeric thresholds. An invalid weight table stops the lookup.
3. One ascending official search and at most one batch fetch per round cover up to ten positions. Use the first two and distribute the remaining eight across the IDs actually returned. This window can be smaller than the total hit count. The journal records both sizes, ranks and original offers. Keep at most two comparable asks per known seller in a batch. Check the exact trade domain and hash of selected modifiers. An explicitly fractured hash with both the fractured and crafted flags stays in the fractured domain. Exclude wrong-domain substitutions and additional strong modifiers. A special modifier also needs a verifiable listing value. Unresolved evidence or a missing listing stops valuation of that round.
4. Group eligible asks by their original currency in first-seen order. For one to four asks per currency, show the actual amounts. A threefold spread across at least three sparse asks triggers `價差大`. For five or more, display the interpolated middle 50% in that currency. A ceiling requires at least five comparable asks in that currency and three distinct known sellers whose items meet every original threshold and improve on at least one. Use the third-lowest qualifying ask in the group. Show ≤ when the cap flattens the band. A median reduced by half or more triggers `需複核`. The card shows the original median for affected currencies and warns about a large change in the combined estimate. Keep the original offers and uncapped values in the journal. The ledger clips each amount only at its own currency's ceiling before converting to D. It needs at least five comparable offers overall and complete rates. Native prices remain visible when rates are missing.
5. Prefer the complete modifier group, then sample counts of 5–10, 3–4, or 1–2, then the tighter query. A thin optional refinement cannot displace an adequate original round. A reduced-condition result alone and a single-roll reference cannot price a stash item. Rate limits, timeouts and partial results preserve earlier complete rounds. A new lookup, scan or loss of focus cancels unfinished requests.
6. The lookup has a 22-second budget and spaces successive rounds by at least 3.8 seconds. With price caching enabled, the Mac can reuse a complete per-round sample for five minutes or a complete empty result for 45 seconds. The key covers the strategy, dictionary, source, full normalized market request and observed comparison rolls. The card keeps the original sample time. Older weighted checks keep their original calculations in history. SQLite previews of weighted prices require a qualifying v3, v4 or v5 check. For a Windows sharing violation, retry only the blocked file operation. Delays total at most 140 ms for a read and 455 ms for publication or retirement, subject to cancellation. Never repeat the search to recover a locked file. A local `TRADE_BUSY` lock failure before dispatch allows one retry of the same live request at the next market slot. The bridge records `busyRetry` on that response. A new item, lost connection or expired request cancels this wait. Login failures, cooldowns, incomplete samples and network errors stop the lookup.

### Visible modifiers and base properties

The same offline preparation command also writes `base_implicits.json`. Install it in the private Mac state directory and pin its printed `baseImplicitsSha256` in `connection.json` to enable the visible-item checks. Its catalog and template identities must match the pinned appraisal dictionary. An absent setting keeps the legacy policy. An invalid configured file stops weighted planning. This static lookup works independently of live POE2WAY prices.

For untagged gear the bridge removes known base properties before ranking, combining resistances or dropping duplicate keys. It checks the exact base, localized template and every numeric endpoint. A missing entry leaves the base properties unknown. The static table cannot grant a trade stat or prove that an item has no implicit modifiers.

Controller and OCR observations of rare or magic gear lack reliable modifier tags. For each selected effect the bridge accepts alternative sources only when the pinned template, English reference and applicable stat hash agree. Each effect gets its own minimum and matching group. Corruption enchantments require a corrupted item. Tagged copies keep their declared domains. The card distinguishes 同效果 from 按一般詞查. Neither label identifies the source of the player's roll.

A listing must meet each selected roll minimum independently. Exclude a split total when the numbers are complete but every contributing roll falls short. For elemental resistance totals count the strongest verified value of each distinct element once. A special source in a comparable sample makes the whole comparison reference-only, including earlier rounds. A visible value that also matches a recorded rune signature can trigger the same safeguard even if the sample includes only ordinary equipment. Those signatures are conservative, incomplete examples. They can never add a condition, prove the presence of a rune or authorize an estimate. The journal distinguishes a possible rune on the selected item from a verified source in a listing. Historical controller and OCR prices for these rarities use a separate cache key.

When the existing comparisons find no group, try one measured defence total or a positive-weight roll that fits the slot and numeric tier bounds. A small allowlist of beneficial secondary effects can supply a single reference at their original zero weight. If exactly two distinct controller values for one property overlap the base range and both fit the pool, the lower value can supply a 同型詞參考. OCR cannot use this rule. These last-resort comparisons run once, keep the original trade minimum and never receive a tier bonus, price ceiling or stash valuation.

Item level must be a single integer from 1 to 100 with the item-level label. Missing, malformed or repeated fields disable level-dependent base comparisons. They leave independently verified equipment stats available. Requirements and area levels cannot substitute. A Wombgift still requires a valid item level. The controller journal records the failing stage and available catalog base and field count for rejected items. It excludes rejected raw text.

### Automatic comparisons

When the ordinary group cannot be formed, keep the same league, base, rarity, identified state and corruption. For a non-unique item, try verified complementary stats (`條件參考`), matching armour, evasion or energy shield totals (`面板參考`), or an eligible individual stat (`單詞參考`). A verified advanced copy can also supply a minimum item level if no usable stat remains (`物等參考`). The last option compares bases of that level and above. A unique still requires its exact variant and eligible variable roll. Unknown special effects, ambiguous identities and missing evidence remain review cases.

Each reference starts with the observed values. Except for the single-pass comparisons above, if no comparable offer survives, the planner can relax the minima and optionally drop a secondary condition. It stops at the first comparable sample. Two-stat ordinary groups with an optional second stat can use the widest approved numeric step in round two and leave round three for the main stat. A source-qualified comparison that keeps all special effects can use an approved ordinary subset as a last resort. Its final reference allows 80% of life and defence and 85% of other eligible rolls. Runes, skill levels, movement speed, attacks per second and weapon critical chance stay fixed. A new reference step never displaces an earlier usable group.

A dropped condition always makes that round comparison-only. The overlay shows the conditions and native asks, with `寬鬆參考` for an ordinary reduced group. The response journal records `comparisonOnly`. A selected reference has `comparisonOnlyRequestId` and SQLite outcome `reference`. It has no valuation link, D band, priced preview or contribution to stash totals. Its complete round can still use the short-lived sample cache.

### Modifier sources

The advanced copy identifies ordinary explicit modifiers (x), crafted modifiers (c), fractures (f), runes (r), desecrated modifiers (d) and corruption enchantments (e). Each key must match the corresponding trade group in `appraisal.json`. Shared numeric IDs cannot substitute for one another. A corruption enchantment also requires a corrupted item. Implicits and unmarked OCR lines cannot establish special provenance. Unrecognised tagged numeric effects block a full estimate. The planner uses short labels for long modifiers, keeps ally and player effects separate, and excludes the modifier granting enemies extra chaos damage.

For Prism of Belief, the skill option is part of the trade stat. Only unambiguous skill names in the pinned index qualify. A listing needs the exact option and the required skill level. A different skill with the same numeric roll cannot supply a comparison.

The planner first selects up to four ordinary conditions independently of the special modifiers. It then preserves protected pairs and adds up to eight source-specific conditions. The first comparison includes all selected effects. The next keeps their domains and may adjust numeric thresholds. The last can drop secondary conditions while retaining protected effects. A round that drops a condition can only supply a loose reference. A crafting slot and its crafted effect are separate. Local effects already included in panel damage or defence are never added to the panel twice.

### What the numbers mean

[PoE2DB](https://poe2db.tw/tw/Modifiers) supplies ordinary prefix and suffix families, numeric ranges and required levels. The priorities in the CSV files are editable heuristics for **which filters to search**. Spawn weights are retained as source metadata only. Only actual comparable listings supply a price.

- [weights.py](weights.py) maps validated trade templates and panel values to the roles in [affix_weights.csv](affix_weights.csv). Each role has 10 equipment priorities from 0 to 100. A matching `詞池` and `詞綴模板` row in [affix_overrides.csv](affix_overrides.csv) replaces the ordinary base priority for that exact pair. A zero score excludes a modifier. Unclassified and incidental modifiers stay excluded.
- Only an advanced copy with an exact, unambiguous matching range can receive a bonus. Fixed tiers can match their exact constant. A known item level must meet the tier level. For ladders with at least three tiers, T1 adds 12, T2 adds 7 and T3 adds 3. The order runs from the highest ordinary range downward. For example, +129 (120–139) maximum life is T1 on a [ring](https://poe2db.tw/tw/Rings#ModifiersCalc) and T2 on [strength gloves](https://poe2db.tw/tw/Gloves_str#ModifiersCalc). Fractures can match an ordinary range. Crafted, rune, desecrated and enchantment effects get no tier bonus. This also applies to OCR, panel totals, unique rolls and ambiguous or missing ranges. Named unique comparisons require a variable roll on the item itself.
- [buyers.py](buyers.py) retains mandatory filters and considers up to ten optional candidates in descending priority, with stable stat-ID ties. Ordinary multi-stat groups need one score of at least 70 and all scores of at least 55. Among compatible groups it prefers the most conditions up to three, then the largest total priority. A fourth is possible for mandatory groups or tightening a saturated result. Source checks have the separate allowance above. When no ordinary group qualifies, the comparison rules above apply.
- The `詞綴權重` response in SQLite records `weightsId`, a digest of the three CSV files and the pinned tier index, plus `ranking` entries with the stat key, role, base priority, final score and tier (0 means unconfirmed). These entries describe verified candidate stats after panel replacement. The `official` events record what was actually searched, including any threshold changes. The overlay labels the result `詞綴比價`.
- To adjust priorities, edit a CSV, check the table and replay a private snapshot before restarting the Mac bridge. The bridge loads these files at startup. Ship `flask_affixes.csv` beside the Python files and rebuild the Windows app after changing the embedded templates. A historical quote stays a dated preview until a new check finishes.

## Build and configure

Run from the repository root. The data preparation script verifies the pinned archive entries and includes the upstream licenses in `NOTICE.txt`. The printed modifier count describes the narrower jewel index. To verify the template count in the Windows log, add the number of entries under `modifiers` in `appraisal.json` to the counts in each dictionary under `sources`. A template present in several trade domains counts once per domain.

```bash
out=.build/poe2-price
mkdir -p "$out"
curl -fL https://codeload.github.com/Hsiung-Shao/exile-appraiser/zip/7df7e0d468a8b220b6aaeb7d6af0507bb4c1290d -o .build/price-refs.zip
python3 -B apps/poe2-price/prepare.py .build/price-refs.zip "$out"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -H=windowsgui" -o "$out/PoE2Price.exe" ./apps/poe2-price
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -H=windowsgui" -o "$out/PoE2CopyF8.exe" ./apps/poe2-price/copykey
for exe in "$out"/*.exe; do python3 scripts/verify-windows-pe-subsystem.py --expect gui "$exe"; done
```

Place both binaries, `bases.json`, `variants.json`, `jewels.json`, `appraisal.json`, `NOTICE.txt` and the following local settings in a writable directory such as `%LOCALAPPDATA%\PoE2Price`. Only copy mode needs a binding. Set `copy-binding.txt` to `CTRL_ALT_C` on a standard keyboard. Use `WIN_CTRL_C` only where Right Win + Left Ctrl + C maps to logical Ctrl + Alt + C. The relay verifies the logical chord and releases held keys in reverse order.

Example `settings.json` for a paired installation. Match the league and Radar slug to the game. Enable only the features you want.

```json
{
  "League": "Conquerors of Wraeclast",
  "RadarSlug": "conquerorsofwraeclast",
  "OfficialMarket": true,
  "POE2Way": false,
  "SmartPricing": false,
  "DirectOCR": true,
  "MemoryTooltip": false,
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
  "poe2way": false,
  "smartPricing": false,
  "directOCR": true,
  "tooltipOnTimeout": true,
  "saveOCRFailures": false,
  "logItems": true,
  "priceCache": true,
  "logQuotes": true
}
```

For weighted comparisons, regenerate `appraisal.json` with all five source dictionaries and the skill options. Regenerate `bases.json` for the Wombgift group. Use identical files on both hosts. Regenerate `affix_tiers.json` against that exact vocabulary, then update both digests. Save the Traditional Chinese PoE2DB HTML pages listed by `_PAGES` in [prepare_tiers.py](prepare_tiers.py) as `$PAGES/<page>.html` outside the checkout. Keep the private build output alongside your private settings. Use a new file for each build. The parser reads the normal modifier pool as JSON and does not evaluate scripts. It excludes multiline hybrids, ambiguous tier sequences and unknown trade templates. No PoE2DB access is required during play.

```bash
(cd apps/poe2-price && python3 -B -c 'from prepare_tiers import _PAGES; print(*("https://poe2db.tw/tw/" + page for page in sorted(_PAGES)), sep=chr(10))')
python3 -B apps/poe2-price/prepare_tiers.py --pages "$PAGES" --vocab "$out/appraisal.json" --output "$PRIVATE_BUILD/affix_tiers.json"
shasum -a 256 "$out/appraisal.json" "$PRIVATE_BUILD/affix_tiers.json"
```

Put `affix_tiers.json` in the Mac state directory. Set `appraisalSha256` and `affixTiersSha256` in the private Mac configuration to the respective lowercase SHA-256 values. The CSV files stay alongside the Python modules. Enable `smartPricing` on the Mac first. Verify `Weights enabled`, both index and table identifiers, and `SFTP ready` in `status.log`. Then enable `SmartPricing` on Windows. Both switches retain their existing names. No selector endpoint, prompts or Qwen service are required.

The Mac uses the configured `use-windows-pc` tools and a configured market profile for official lookups. Keep credentials on the Mac. The bridge connects outward, opens no listener and holds a single-instance lock. The official market worker allows a fresh double-tap observation during an earlier listing request while retaining the market rate gate.

### Screen lookup requirements

For screen lookups, install a WindowsAgent build supporting `POST /v1/captures/{id}/ocr` and a compatible DirectML worker with both pinned models before activating the [POE2 Rule](../../Rules/PathOfExileSteam.exe/rule.json). Its `ocr/text-regions` profile owns two named presets and `ocr/w480` verifies individual lines. Keep the Mac bridge, `directml_ocr.py` and `tooltip_reader.py` together. The Mac needs the sibling `gameGuide` capture helper, Pillow, NumPy and OpenCV for locating panels. Ordinary item copies work independently of the OCR endpoint and these image libraries.

- Dark panels with a controller footer use `price-dark` for color separation followed by line contrast. Only spare horizontal margin may be trimmed to fit 262,144 pixels. Larger panels use `price-text` to adjust contrast after detecting lines at full panel width. Both presets use D3D11.
- Recipe panels, ground labels and independent line confirmations use unfiltered pixels. Conflicting names or quantities stop the lookup. A mismatched optional stat is discarded. The reader never changes a digit to force agreement.
- The initial capture must be within 1.8 seconds of the Windows request. The bridge allows up to 6.4 seconds including capture and confirmations. The Windows companion stops waiting after seven seconds. A busy worker, missing preset, changed foreground or failed evidence check ends that attempt without another capture or local inference.
- Inspect the Mac `OCR` status line for the trigger, request ID, capture ID, actual model IDs, DirectML adapter, detection and confirmation counts, and filter plan digests when used. Raw recognized text stays out of these diagnostics.

### Private OCR failure samples

Set `saveOCRFailures` to `true` in the Mac connection file and restart the bridge to opt in. Keep quote logging enabled on both ends. The Windows price app uses the OCR check ID for its single tooltip request. An older Windows app can still request OCR, but its unrelated request IDs cannot produce samples. The bridge never guesses a match from timestamps.

On a double tap or a copy timeout the Mac holds the verified original PNG in memory pending the Windows result. It writes a sample only after SQLite records a matching `ocrMiss` and final display. This includes an item the Windows catalog could not confirm. Successful recognition, cancellations, foreground changes, stale captures and failed evidence checks leave no archived image. No additional capture or market request is made.

Each sample lives under `~/.local/state/poe2-price/ocr-failures/<check_id>/` on the Mac. The private folder contains `original.png` and `failure.json` with the event and capture IDs, reason, trigger, timestamps, header count, Rule generation and image digest. **The PNG shows the whole monitor and may contain chat or other private information.** Keep the folder private. Samples stay until removed locally. Turning the setting off stops future collection after restart and preserves existing files.

The bridge buffers up to eight pending frames of up to 16 MiB each for 90 seconds. Missing receipts, a bridge restart during verification, a full buffer or a storage error can leave a logged miss without an image. Check `status.log` for archive diagnostics. The read-only history command reports `verified`, `not_saved` or `invalid` after checking the event identity and PNG digest. It includes earlier misses that predate archiving.

```bash
python3 -B apps/poe2-price/history.py --ocr-failures --last 10 --summary
python3 -B apps/poe2-price/history.py --ocr-failures --last 10
```

### Start the bridge

```bash
source "$HOME/.agents/skills/use-windows-pc/scripts/resolve-pc.sh"
export WINDOWS_AGENT_HTTP_ORIGIN
python3 -B apps/poe2-price/market_bridge.py --start
```

Omit `--start` to run the bridge in the foreground. After a settings or catalog change, restart the companions. If the Mac is offline, Windows can still perform public exchange and Radar lookups. OCR and official market lookups report failures, and enabled journals queue locally.

## Private records

`~/.local/state/poe2-price/prices.sqlite3` is the primary database. The Mac creates a separate snapshot per check, retaining its observed item, complete attempt sequence, original offers and final display state. A priced snapshot links to the response used for its valuation. The bridge imports existing JSONL on first use and tracks durable file offsets for incremental recovery. The SQLite transaction commits before appending and syncing the JSONL mirror. A retry uses the same event ID. Back up the live database with the SQLite backup API so committed WAL pages are included.

Magic and rare controller and OCR items have a new cache namespace so an older query that used an implicit as an ordinary affix cannot cover a fresh result. Prior snapshots remain in history.

The lookup key combines the league, source and a digest of the observed content. All item rolls and stack counts participate. Only Windows line endings and trailing newlines are normalized for clipboard keys. OCR and hand-selected memory observations have separate digests. The latter includes the surface, base, name, rarity, corruption, stack and sorted visible stats. The app waits up to 1.15 seconds for a cache response before continuing. Quotes older than 48 hours are excluded from the overlay cache. The database keeps them for historical analysis.

`items.jsonl` holds only accepted item text with its original line endings. `quotes.jsonl` holds the source, request ID, observed identity, conditions, provider responses, quoted amounts and display or cancellation events. Each event has its own ID. A clipboard lookup's `checkId` matches its raw item ID. OCR and memory reads never create a raw copy. Files stay in the private Mac state directory. Windows holds up to 512 pending records, removed after a durable append. If this queue fills, the app reports the failure in `status.log`. Do not publish the state directory or pending files.

On the next bridge start with logging enabled, SQLite upgrades existing ledgers to schema version 6 in a transaction. Back up the SQLite database before upgrading. The new source constraint permits `memory`, with failed reads recorded as `memory_miss`. The bridge checks foreign keys before commit. Existing reviewed samples retain their original offers, rates and bands. Scanner copies use a separate Windows `scan-pending` folder capped at 1,024 entries. The bridge processes the manual queue first and acknowledges each scanner event after SQLite commits it. A repeated delivery of the same event ID is idempotent. Scanner rows carry `source='poe2/snapshot'` and `outcome='copy_only'`. They stay out of the manual JSONL journals, recent checks, price cache and stash totals. To count observed copies by run, use a read-only connection.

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

The first command includes raw text and linked quotes. Adjacent identical copies are folded for this view unless `--repeats` is passed. The quote view includes comparison-only references, controller memory reads, direct OCR and successful timeout observations. Memory requests use `F8-single` and direct OCR requests use `F8-double`. Portfolio history includes clipboard and memory by default. Use `--memory`, `--clipboard` or `--ocr` for a single source. Older records keep their original trigger. `--misses` adds displayed failures. Operational diagnostics use `status.log` and the Windows relay's `F8.log`.

## Investigating prices and stash contents

The clipboard cannot establish ownership or position. Ordinary and advanced copies supply item text. Neither contains a tab name, coordinates or an instance ID. An OCR action label can sometimes identify a stash panel. It cannot identify an individual cell. Two physically different items can produce identical text. A merchant offer, equipped item, and owned stash item can all have a price.

The following commands run locally on the Mac. Reads use a read-only SQLite connection. `--name` matches name, base, class or recorded modifier. The default list deduplicates identical checks within each source and league. A memory check records the stash or backpack surface without assigning a permanent slot. Use `--ocr` to inspect recognized items separately.

```bash
python3 -B apps/poe2-price/portfolio.py --hours 24 --limit 20
python3 -B apps/poe2-price/portfolio.py --kind currency --ids
python3 -B apps/poe2-price/portfolio.py --name 閃電傷害 --json
python3 -B apps/poe2-price/portfolio.py --memory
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

Weighted displays link to the selected request within the same check and plan, including when events arrive out of order. At least five comparable asks with full coverage and complete conversion produce a numeric estimate. The value method is `official_comparison_ceiling` when the median was capped. Inspect `responses.details_json` for the original band and per-offer flags. Each reviewed round uses its original conversion table. The raw offers remain in official order. An individual comparison can be inspected with this read-only query, binding the desired check ID.

```sql
SELECT p.attempt, q.conditions, p.match_count, a.comparable, a.sampled_at, a.reused,
       a.low_d, a.median_d, a.high_d, p.event_id = s.response_id AS selected,
       json_extract(p.details_json,'$.projection.uncapped') AS uncapped_d
FROM snapshots s JOIN responses p USING (check_id)
JOIN reviewed_rounds a ON a.response_id = p.event_id
LEFT JOIN price_queries q ON q.check_id = p.check_id AND q.request_id = p.request_id
WHERE s.check_id = ? ORDER BY p.attempt;
```

Standard official estimates are medians of up to five sampled asking prices using the latest known exchange rates. The sample is sorted by lowest ask, so this can understate the value of unusual rolls. A partial sample or missing conversion leaves the estimate empty. Currency stack values use the source rate and quantity at the time of the quote. Divine Orbs can also be counted at face value, labelled `denomination`. Check `display_at`, `conversion_at` and `value_method` before comparing old observations. Unknown positions do not contribute to stash totals. Unpriced positions appear in the `unpriced` count.

Inspect the ranking and selected conditions separately. Query a private, read-only SQLite copy.

```sql
SELECT r.at, json_extract(r.details_json,'$.weightsId') AS weights_id,
       json_extract(m.value,'$.key') AS stat_key, json_extract(m.value,'$.kind') AS role,
       json_extract(m.value,'$.base') AS base, json_extract(m.value,'$.tier') AS tier,
       json_extract(m.value,'$.score') AS score
FROM responses r, json_each(r.details_json,'$.ranking') AS m
WHERE r.check_id = ? AND r.provider = '詞綴權重'
ORDER BY score DESC, stat_key;
```

### Offline comparison

Use the SQLite backup API to freeze the source. Keep copies, projections and replay output outside the checkout. `STATE` needs only the local indexes and a private `connection.json` with the league and the two index digests. The replay uses the actual Go clipboard projection, deduplicates normalized input by content with manual observations first and optionally includes scan-only items. OCR-only rows have no clipboard text and are excluded. It does not call the market or an inference service. Use an archived prior replay from the same input for the comparison.

```bash
go test -c -o "$AUDIT/projector" ./apps/poe2-price
python3 -B apps/poe2-price/research/replay.py --db "$DB_COPY" --state "$STATE" --projector "$AUDIT/projector" --scans --output "$AUDIT/weights.ndjson"
python3 -B apps/poe2-price/research/replay.py --db "$DB_COPY" --state "$STATE" --projector "$AUDIT/projector" --scans --impact-dir "$AUDIT/impact" --output "$AUDIT/impact.ndjson"
python3 -B apps/poe2-price/research/compare_replays.py "$AUDIT/weights.ndjson" "$AUDIT/impact.ndjson" --db "$DB_COPY"
```

The impact comparison uses the same frozen market evidence to check both strategies for omitted high-impact stats, relaxed minima below the protected floor and complete first-round combinations. A complete plan measures selection coverage. The archive can confirm matching filters, but cannot show what a different query would have returned. Compare paired official asking prices separately and keep their original timestamps and exchange rates. Sale prices require independent evidence.

## Verification

```bash
go test -race ./apps/poe2-price/...
python3 -B -m unittest discover -s apps/poe2-price
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./apps/poe2-price/...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o .build/PriceQA.test.exe ./apps/poe2-price
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o .build/RelayQA.test.exe ./apps/poe2-price/copykey
```

For a private bridge check, set `POE2_SMART_TEST_DIR` to a new absolute directory containing only `fixture.json` and `appraisal.json`. Run `PriceQA.test.exe` with `-test.run=^TestSmartBridge$` and a test peer configured for that directory and a separate SQLite store. It supports weighted equipment, trial tickets and Wombgifts. Supply the item text, validated identity, league and test rates in the fixture. Compare `result.json` to the recorded requests, sample times, native price versions and selected response. Keep test queries and credentials out of the live folder.

In an isolated Windows test directory, run `RelayQA.test.exe` with `POE2_PRICE_GESTURE_QA=1` to verify gesture delivery to a private, hidden window. This test takes no hotkey and sends no game input. Run `PriceQA.test.exe -test.run=^TestHoldCancelsPendingOverlay$ -test.count=3` to check cancellation, including late OCR and price responses. Run `PriceQA.test.exe -test.run=^TestPauseResumeOffscreen$ -render-appraisal` in an empty test directory to check the pause state and render both notices to PNGs.

For an authorized interactive Windows test, place the test binary beside the configured applications. Use `PriceQA.test.exe -test.run=TestPassiveOverlay -test.v -overlay-sample=alloy`. An optional `-overlay-brief` closes the sample after six seconds. `-overlay-sample=F8-double` exercises the overlay's message handler with a real one-frame observation, without injecting keys. Only the user's physical hotkey can confirm Steam Input routing. Keep the test binary out of release ZIPs.

`-overlay-sample=jewel` exercises two explicit stats. The opt-in cache scenarios require `-overlay-cache-key` for the stated stack on the test host. The separate `TestItemClipboardFormats` diagnostic requires `-clipboard-formats-for` with the exact digest of the current game copy. It prints only format IDs after checking foreground identity, item shape and digest. Neither diagnostic emits keys or writes the clipboard.
