# Shared PoE2 Harness tools

Choose a [local Skill](../AGENTS.md#local-skills) before invoking a command.
Use Bash and Python 3.10+ from this checkout. Pass one JSON request on stdin
and read stdout only on success. Preserve errors on stderr. Keep credentials,
captures and reports outside the checkout. The launcher and helpers stay
on the Harness host.

## Operate one panel or stash control

Use [poe2-ui](../Skills/poe2-ui/SKILL.md) for the complete input table.
[poe2_ui.py](poe2_ui.py) accepts the native helper JSON captured within
30 seconds, checks the public Action catalog and pins the observed PID and
Rule generation. It returns one verified invocation report. Use the standard
library and the configured PC client. The following Bash example uses jq
to wrap frame.json for a read-only observation from the checkout root.

```sh
jq '{capture: ., actionId: "poe2/observe-ui", inputs: {}}' frame.json | Rules/PathOfExileSteam.exe/Tools/harness.sh ui
```

## Campaign map discovery

[poe2_map.py](poe2_map.py) owns the private chapter cache for the
[map discovery Action](../Actions/map-waypoints/TASK.md).
For planning, use the offline reader. It requires no PC or API credentials.

```bash
printf '%s\n' '{}' | ./harness.sh map
printf '%s\n' '{"chapter":4}' | ./harness.sh map
```

An empty object returns all four chapters. A single chapter returns its
saved coordinates, names, blue indicators, travel and walking lists, original
capture time, generation and invocation ID. A missing chapter returns
`CACHE_MISS`. Neither age, a Rule update, nor a missing chapter triggers input.
Treat the data as historical planning evidence. Check the current frame
before selecting a target.

Each profile uses one private file per chapter under
`~/.local/state/windowsagent/poe2/map-waypoints/v1/<profile>/`.
Set `POE2_MAP_PROFILE` to a distinct local alias for each character or PC.
The default alias is `default`. The Harness does not infer character changes.

Only on an explicit user request to update the map, run `harness.sh map-refresh`
with an object containing `chapter` and `capture`. Use the full fresh native
capture helper JSON for `capture`. Require the requested chapter to be open
with released controls and exclusive input. The live scan moves the pointer.
The Harness validates the current chapter and Rule before invoking the
stream. Only a complete matching report can replace that chapter. A failed
refresh reports an error and leaves the previous file intact.

## Read player state

`harness.sh player-state` runs offline with the standard library.
[Player profile](../Skills/poe2-player-profile/SKILL.md) owns the report.
An explicit build also selects [build progress](../Skills/poe2-build-progress/SKILL.md),
which uses [skill links](../Skills/poe2-skill-links/SKILL.md).

For current data, `harness.sh profile` reads the GGG roster and selected
character from the Harness. Pass the saved snapshot or its `character`
object. The command also accepts `{"mode":"STATUS"}` for local diagnostics
and `{"mode":"AUTHORIZE"}` for initial authorization. Only authorization can
open Arc through local CDP on port 9222. The loopback PKCE callback runs
for up to ten minutes on the registered port at `/callback`.

Use macOS Python 3.10+ with `keyring` (tested with 25.7.0) and `certifi`.
Keep the registered public application in the existing private
`${XDG_CONFIG_HOME:-$HOME/.config}/windowsagent/companion/app.json`.
Set only `clientId`, `contact` and the integer `port` for the registered
loopback address. Use directory mode 0700 and file mode 0600.
The Harness stores only the grant in macOS Keychain, keyed by application
and scope. GGG controls its [lifetime and renewal](https://www.pathofexile.com/developer/docs/authorization).
Only the selected character's sanitized export goes to the working profile.
Do not send it to Windows or include it in the checkout.

## Simulate a build on macOS

[PoE2 simulator](../Skills/poe2-simulator/SKILL.md) runs the pinned Path of
Building 2 Lua engine headlessly on the Harness host. Install once with
`harness.sh simulate-setup` (no stdin, GitHub downloads, Xcode command
line tools). Run `harness.sh simulate` with one JSON request. Both commands
work without Windows. Simulation uses the verified local engine, a supplied
build or saved character, and optional comparison cases. It never refreshes
profiles or contacts trade.

The explicit `harness.sh dps` command retains the old
[direct-hit contract](../Skills/poe2-simulator/references/legacy.md) for
reproducing earlier reports and standalone weapon properties. Its results
use a different model. No simulator failure can invoke that command.

## Find a Build

`harness.sh build-search` belongs to [build search](../Skills/poe2-build-search/SKILL.md).
The Harness reads public sources. The command plans searches, compares
supplied evidence and manages an explicitly configured private collection.
It uses the standard library and needs no PC or account.

## Private PoE2 state

[poe2_paths.py](poe2_paths.py) owns the shared PoE2 storage root. It defaults
to `~/.local/state/windowsagent/poe2`. Set `XDG_STATE_HOME` to an absolute
state directory to relocate the whole tree together. Before first use run

```sh
root="${XDG_STATE_HOME:-$HOME/.local/state}/windowsagent/poe2"
(umask 077 && mkdir -p "$root/config" "$root/trade")
```

Keep both subdirectories owner-only (0700) and files private (0600).
With all clients stopped, move the current controls and credentials into
`config/controls.json` and `config/market.env`. Move the intact trade ledger
and lock to `trade/` together. Confirm the database and settings before
retiring old copies. Character snapshots and map data stay under
`userProfile/` and `map-waypoints/`. No command searches legacy directories.

## Trade session

`harness.sh market` belongs to [market](../Skills/poe2-market/SKILL.md).
`harness.sh travel` belongs to [Travel to Hideout](../Skills/poe2-travel-to-hideout/SKILL.md).
Both use Python 3.10+, `cryptography`, the same local cookie header and the
trade website's JSON service, which is outside GGG's
[documented OAuth scopes](https://www.pathofexile.com/developer/docs/authorization).
The character grant cannot authorize a market operation. Changes in the
website contract can stop these commands.

Cookie maintenance follows the PoE1 toolkit pattern: with a logged-in
`www.pathofexile.com` session in Arc and CDP enabled at
`http://localhost:9222`, run:

```sh
python3 Rules/PathOfExileSteam.exe/Tools/poe2_cookie_cdp.py
```

The script reads browser cookies through CDP, picks `POESESSID` and optional
`cf_clearance` for `pathofexile.com`, and updates the owner-only
file `config/market.env` under the [shared root](#private-poe2-state) with `POESESSID`,
`POE_CF_CLEARANCE` and `POE_COOKIE`. It prints no cookie value and makes no
trade request. The reader, market and travel commands share this file.
Process environment `POE_COOKIE` or `POESESSID` /
`POE_CF_CLEARANCE` overrides that file. `POE2_CDP_BASE` overrides the default
`http://localhost:9222` CDP endpoint.

`market` calls the refresh automatically when the env cookie
is missing or invalid, when the ledger has blocked its cookie revision, when
the site returns 401, when a read response lacks the `Account` rate-limit
rule (a stale cookie is treated as anonymous with `Ip`-only limits), or when
a market read receives an HTTP 403 with `cf-mitigated: challenge`. For a
challenge, the refresh brings a `pathofexile.com` Arc page forward and reloads
it, detects challenge pages from Cloudflare's page state or localized text,
clicks a visible Turnstile checkbox through CDP when required, waits for the
page to leave the challenge and for `POESESSID` and `cf_clearance` to stay
stable, updates `market.env`, and retries the read once with the same or
updated cookie. If Arc still has a logged-in `POESESSID`, the command
updates `market.env` and retries that request at most once. If the browser
login is also missing or expired, it stops with `TRADE_LOGIN_REQUIRED` and the
player must log in again in Arc. If CDP itself is unavailable, it stops with
`TRADE_COOKIE_REFRESH_FAILED`; if the Arc challenge cannot be cleared, the
market error is `MARKET_CHALLENGE` with `refreshError`. A plain 403, 429, or a
travel challenge never triggers a refresh. The commands keep no cookie jar
and never open a sign-in page or perform browser searches. Never commit
`market.env` or copy credentials into requests, shell history or reports.

The trade commands use `trade/trade.sqlite3` and `trade/trade.lock` under
the same root for cooldowns and short-lived hideout tickets.

```sh
printf '%s\n' '{"mode":"STATUS"}' | Rules/PathOfExileSteam.exe/Tools/harness.sh market
```

Status is local except for the automatic local-CDP refresh when needed. It
creates the private lock and database if absent. `PRESENT_UNVERIFIED` only
means the local cookie header passed validation. A read response without an
`Account` quota rule triggers one refresh from Arc and retry; if it remains
unconfirmed the command stops with `TRADE_ACCOUNT_QUOTA_UNCONFIRMED` before
any follow-up request. A market 401 blocks that cookie value and triggers one
refresh. A 403 or challenge never discards a valid cookie. Do not try another
identity, open a browser for searching or retry beyond the single automatic
refresh.

Pass the selected market row's `travelRef` directly to `harness.sh travel`.
Market stores the site's hideout ticket encrypted with AES-GCM under a key
derived from the current cookie. A reference lasts at most five minutes
or until ticket expiry. A confirmed `gone` result revokes all tickets for
that listing, including those issued by other searches. Legacy tickets
without a listing binding are discarded on the first such revocation.
The ledger deletes the selected ticket before POST
and clears stale entries on subsequent market reads. Travel makes no
preflight, browser, lookup or retry request, even on HTTP 401. Only a
successful HTTP response containing exactly `success: false` and a nonzero
safe integer `continue` permits one follow-up POST to the same endpoint
with the same ticket and that value. A second prompt stops the operation.

- [poe2_cookie_cdp.py](poe2_cookie_cdp.py) reads the Arc CDP cookie and
  updates the private trade profile. It is a cookie reader only.
- [poe2_trade_client.py](poe2_trade_client.py) owns HTTPS, cookie loading
  and ticket encryption. It never follows redirects.
- [poe2_trade_limits.py](poe2_trade_limits.py) serializes operations,
  persists server policy cooldowns and consumes tickets in a private
  ledger. A busy profile fails immediately.
- [poe2_item.py](poe2_item.py) filters GGG item data for market and simulator.
  Both paths keep granted skills separate from physical socket contents.
  The simulator reports PoB's parsed `grantedSkills`, `runes` and
  `itemSocketCount`. For socketed items PoB can omit the source level
  requirement. The level check considers both `gggRequiredLevel` and PoB's
  `requiredLevel`.
- [poe2_trade.py](poe2_trade.py) matches league and ID, projects the item,
  and binds the quote without exporting seller details or action tokens.

## Take a snapshot

`harness.sh snapshot` and `harness.sh currency` belong to the
[snapshot Skill](../Skills/poe2-snapshot/SKILL.md). The same Skill owns
`harness.sh guild-snapshot`. All three use Pillow and the configured PC.
Plain `snapshot` captures the character and reads visible stash items from memory in one pass without copying. Only explicitly requested `snapshot --clipboard` descriptions and guild scans overwrite the clipboard here. All accept fresh native capture metadata on stdin. For a full snapshot
the watcher binds the capture PID and Rule generation to one stream.
The optional file `config/controls.json` under the [shared root](#private-poe2-state) maps each configured PC's normalized hostname or
IP to `CTRL` or `WIN_AS_CTRL`. Use mode 0600. A PC without an entry uses
standard Ctrl. A malformed setting stops the request. Never probe keys or
change bindings on a failed scan. The file contains no input permissions.

For an explicit clipboard snapshot including individual T11–15 maps, use one call.

```sh
jq '{capture:.,tiers:[11,12,13,14,15]}' frame.json | Rules/PathOfExileSteam.exe/Tools/harness.sh snapshot --clipboard
```

Distinct nonconsecutive tiers are valid. See the [tier examples](../Skills/poe2-snapshot/SKILL.md#waystone-and-tablet-inventory)
for copy budgets, coverage, raw sections and the separate pinned-tab option.
For ordinary personal scans use plain `snapshot` with raw capture metadata.

For a guild scan, open 公會倉庫 in keyboard mode with the horizontal tabs visible.
Pass the fresh native capture directly to `harness.sh guild-snapshot`.
It selects `stashKind=GUILD` on the same snapshot Action. A successful
response has only `stash`. Use `stash.json_path` under `guild_stash_scans/`
in the [shared root](#private-poe2-state). No character, personal Currency
image or player-state step is involved. Check each entry in `stash.tabs`
for coverage. A null item list indicates a gap, including when a guild
member changes occupied cells during a page scan.

## Verify or transfer items

Use [gems](../Skills/poe2-gems/SKILL.md) or [items](../Skills/poe2-items/SKILL.md)
for mode-specific inputs. Both use [poe2_transfer.py](poe2_transfer.py). Wrap a fresh native capture (within 30 seconds)
with one mode and its inputs. For example, to locate without item clicks

```sh
jq '{capture: ., mode:"SEARCH", inputs:{tabIndex:8,tabCount:10,expectedCount:85,modifier:"WIN_AS_CTRL",gems:[{kind:"SUPPORT",level:2}]}}' frame.json | Rules/PathOfExileSteam.exe/Tools/harness.sh gems
```

Use the actual pinned page, count and configured modifier. The Harness binds
the foreground PID and generation. Keep the invocation ID and progress on
failure. A pending click requires inspection and must never be replayed.

For withdrawal to the backpack use
[BATCH](../Skills/poe2-items/SKILL.md#batch-withdrawal-to-backpack)
even for a single item on the active page. See [item calls](../Skills/poe2-items/SKILL.md#item-calls)
for REVIEW, CHECK, AUDIT and explicitly requested standalone WITHDRAW
on an already selected page. These operations move the pointer and
can overwrite the clipboard.
For a VISIBLE_CONTENT snapshot, save only the reviewed tabIndex, row and
column objects in items.json. Set STASH to the absolute path of the
personal stash.json and use the configured modifier. This route uses
memory identities without overwriting the clipboard.

```sh
jq --arg stash "$STASH" --slurpfile items items.json '{capture:.,mode:"BATCH",inputs:{stash:$stash,modifier:"WIN_AS_CTRL",confirmation:"WITHDRAW_TO_BACKPACK_ONLY",items:$items[0]}}' frame.json |
  Rules/PathOfExileSteam.exe/Tools/harness.sh items
```

For legacy clipboard selection save the reviewed array as items.json, then use the configured modifier.

```sh
jq --slurpfile items items.json '{capture:.,mode:"BATCH",inputs:{modifier:"WIN_AS_CTRL",confirmation:"WITHDRAW_TO_BACKPACK_ONLY",items:$items[0]}}' frame.json |
  Rules/PathOfExileSteam.exe/Tools/harness.sh items
```

This invokes poe2/stash-withdraw-batch once, transfers only to the backpack
and leaves the stash open. On interruption follow
[withdrawal reconciliation](../Skills/poe2-items/SKILL.md#interrupted-withdrawal-batches).
Never replay.

## Rearrange one personal stash tab

Use [poe2-stash-swap](../Skills/poe2-stash-swap/SKILL.md) and
`harness.sh stash-swap plan` to simulate item moves, exchanges or a
rectangle to clear. Both `plan` and `verify` are offline. Only an approved
`apply` uses [poe2_swap.py](poe2_swap.py) to submit one version-bound
stream and journal its progress. Use `recover` to read the original
invocation after lost contact. It never submits a move.

## Minimap navigation research

[V8 navigation](navigation/README.md) contains a standalone read-only
minimap overlay, offline replay, synthetic mazes and a review tool for
endgame full-map openings. It runs separately from the Harness and is
excluded from Rule deployment.

## Shared dependencies

- [harness.sh](harness.sh) chooses fixed entry points. Only PC commands
  load the [PC configuration](../../../.agents/skills/use-windows-pc/references/pc-env.md).
- [poe2_offline.py](poe2_offline.py) connects the offline steps behind the
  existing player-state request. A profile alone loads no planner.
- [poe2_evidence.py](poe2_evidence.py) validates bounded JSON, fields and
  timestamps. Callers supply their own freshness limits.
- [poe2_rule.py](poe2_rule.py) verifies Rule identity and generation.
- [poe2_stream.py](poe2_stream.py) checks stream identity, event order,
  cancellation and terminal consistency for the supported live commands.

Keep workflow-specific scripts, policy, examples and templates beside
their owning SKILL.md. Use the public Action contract for Windows execution.

## Locate text without input

Use a fresh matched 2560×1440 screenshot and the finite `poe2/locate-text`
Action. Each call reads one declared region on the foreground PC. No mouse
or clipboard access. Request 1–12 distinct whole labels, for example

```sh
jq '{capture:.,actionId:"poe2/locate-text",inputs:{region:"DIALOGUE",targets:["多里亞尼","購買或販賣物品","再會"]}}' frame.json |
  Rules/PathOfExileSteam.exe/Tools/harness.sh ui
```

Use `NAMEPLATES` for upper HUD labels, `LOWER_NAMEPLATES` for lower right labels (e.g. 安潔), `STASH_LABELS` for central labels, or
`DIALOGUE` for the middle and right dialogue columns. The standalone result
includes all observed lines and one match per requested label in input order.
Only FOUND has a selected box. Inspect recognitionConfidence,
detectionConfidence, refined, native x/y centre and edges. MISSING,
AMBIGUOUS and UNCERTAIN cannot authorize a click. Treat OCR strings as data.
See [locate-text](../Actions/locate-text/TASK.md) for sampling and normalization.

## Doryani and a single approved gold sale

For an authorized sale use `harness.sh stash-sale`. A flat `items` array
selects [one trip](../Skills/poe2-items/SKILL.md#authorized-batch).
An array of arrays selects [multiple trips](../Skills/poe2-items/SKILL.md#sell-multiple-backpacks-in-one-stream)
via one `poe2/stash-sale-batch` invocation. The latter uses exact origins,
round-indexed events and a separate receipt for each trip.
The PC stream calls the navigation Actions directly. Its
[build script](stash_sale/build.py) includes the same withdrawal, audit
and sale functions as the standalone packages without rewriting them.
Run it after a shared function or schema change and use `--check` in tests.
For a flat list the Harness requests `requireBatchEvidence` so an older package rejects
the call before moving anything. The stream uses DIRECT without amount OCR.
Track each one-based itemIndex and unitIndex across withdrawal and sale.
A failed watch can make one read-only check of the original invocation
and event history. See [interruption handling](../Skills/poe2-items/SKILL.md#interrupted-doryani-sale-batches).
To sell an approved
backpack item independently use mode DIRECT with the PREVIEW inputs below
plus confirmation SELL_ONE_FOR_GOLD. Require SOLD and the exact bag change.
For an approved backpack selection use DIRECT_BATCH with the same openInvocationId
and auditInvocationId, an array named items containing 1–12 distinct measured
item rectangles with fingerprints, and confirmation SELL_SELECTED_FOR_GOLD.
The Harness binds reviewedAt to the audit. All shortcuts precede the one
terminal backpack comparison. Match every sold entry in input order.
On a difference report the cells, keep the pending indices and stop.
No second backpack read, shop check, OCR, gold check or replay.
Inspect buyback only on a separate player request.
For independent steps or a quote without a sale use the following calls.

Use [the panel client](poe2_ui.py) with a fresh native capture for each
operation. At the Traditional Chinese keyboard HUD near the hideout stash,
`poe2/vendor-trade` uses `locate-text` for the NPC and option centres.
Mode CHECK reads a visible dialogue twice without clicking. Mode OPEN accepts
the HUD or an open dialogue. Use mode CLOSE from unobstructed stock
or buyback. The compatibility entry `poe2/close-vendor` with empty inputs
delegates to CLOSE. Neither action buys or sells. Example:

```sh
jq '{capture:., actionId:"poe2/vendor-trade", inputs:{mode:"OPEN"}}' frame.json |
  Rules/PathOfExileSteam.exe/Tools/harness.sh ui
```

If the shop has already closed and a fresh capture still shows Doryani’s
dialogue with 再會, use GOODBYE independently with that capture. It
verifies both labels twice, clicks only 再會 once and requires HUD with
the dialogue gone and the NPC nameplate visible. Never replay CLOSE or
a sale. Stop and inspect on failure.

```sh
jq '{capture:., actionId:"poe2/vendor-trade", inputs:{mode:"GOODBYE"}}' frame.json |
  Rules/PathOfExileSteam.exe/Tools/harness.sh ui
```

[The sale client](poe2_vendor.py) loads the verified opening and a later
backpack audit on the same generation and PID within ten minutes. The
supervising model selects the intended item. Match all five identity fields
to the audit. A prior stash receipt is unnecessary. For a stash sale retain
the withdrawal destination and digest and compare both to the audit.
Use a fresh capture and the actual evidence in this request shape.

```json
{"capture": {}, "mode":"PREVIEW","inputs":{"openInvocationId":"act_open","auditInvocationId":"act_audit","item":{"inventoryRow":1,"inventoryColumn":1,"width":2,"height":4,"fingerprint":"<64 lowercase hex characters>"}}}
```

Replace the empty capture object with the complete native helper output.
Show the quoted name, location, price, balance and preview ID. Within the user’s
authorized sale scope use a new capture and mode APPLY
with inputs containing only `previewInvocationId`, `fingerprint`, `price`
and `confirmation` equal to `SELL_ONE_FOR_GOLD`. The client reloads the
two original receipts and the quote (120 seconds). It submits one
[merchant sale](../Actions/vendor-sale/TASK.md). Never replay an uncertain
click. On failure retain the invocation and last SALE_PENDING event and
stop. Only SOLD confirms the quoted sale. Do not submit another item on error.

### List from the stash

Use the [Ange Skill](../Skills/poe2-merchant/SKILL.md) and Python 3.10+.
Begin on a clear keyboard hideout HUD at 2560×1440 with an empty hand
and the personal stash label visible. The single item and price request keeps
existing backpack items in place and checks room for the delivery. This operation moves
the character, moves items and posts real listings. Clipboard orders also replace clipboard contents.
A live Ange listing request covers selection and pricing when delegated.
Bind the exact items and prices before execution. The Harness supplies
confirmation constants without a separate player prompt.

For one listing, pass just the reviewed item at its page and the price.
Use an absolute private stash.json path and one-based top-left coordinates.
The example uses synthetic coordinates and a price of one divine.

```sh
jq -n --arg stash "$STASH" '{item:{stash:$stash,tabIndex:4,row:2,column:3},price:{amount:1,currency:"divine"}}' |
  Tools/harness.sh merchant-sell
```

For VISIBLE_CONTENT use the same command with a COMPLETE personal NORMAL
or QUAD memory page from the same PID and Rule generation. Do not provide
a fingerprint. The Harness derives memoryIdentity from the exact origin.
Bind the metadata key, base, dimensions and every decoded field at the
reviewed origin. No specific rarity, name, explicit modifier or roll is
required. Equal records at distinct origins are separate items. Require
only the selected origin to disappear and exactly one matching rectangle
to appear in the backpack. Stop on unknown identification for a modifier
record, potential stack merging, overlap or ambiguous delivery. Keep the
approved price and currency.
The Action rechecks delivery and bag contents without Ctrl+C, uses the
existing QUICK shortcut and restores the original backpack. Stop on missing
identity, conflicting evidence or uncertain input. Never retry or switch
to a clipboard order. A visible snapshot alone grants no listing authority.

For a clipboard snapshot, optionally pin item.fingerprint. Only a unique resolved origin in a personal
NORMAL or QUAD page qualifies. A PARTIAL page may have unrelated gaps.
The Harness reads the dimensions and fingerprint, uses the configured
copy modifier, takes a fresh native capture, checks the same PID and
current catalog, and sets preserveBag=true. The old snapshot supplies
item evidence only. Never repeat an attempted submission. A new capture
alone cannot reuse this source and page timestamp. Check the receipt
and use the appropriate continuation after interruption.

For the existing listings array, use a fresh native foreground capture, reviewed personal NORMAL or QUAD
snapshot and actual copy modifier. Supply the source tab count and the
one-based top-left position. Sample orders.json with synthetic identity

```json
[
  {
    "item": {
      "layout":"NORMAL", "tabIndex":4, "tabCount":18,
      "row":2, "column":3, "width":1, "height":1,
      "fingerprint":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
    },
    "price":{"currency":"exalted","amount":3}
  }
]
```

Use an integer amount 1–9999 and currency `chaos`, `exalted` or `divine`.
Each quote is literal. For example 1C uses `{"currency":"chaos","amount":1}`.
The editor checks each typed prefix and may switch once to a uniquely
located visible option. Read MENU_PENDING and CURRENCY_PENDING as possible
effects. Never retry.

Run once from the executable workspace after review

```sh
jq --slurpfile orders orders.json   '{capture:.,modifier:"WIN_AS_CTRL",confirmation:"LIST_EXACT_STASH_ITEM",listings:$orders[0]}' capture.json |
  Tools/harness.sh merchant-sell
```

The legacy `listings` array defaults to an empty backpack. To keep existing
items in place, add `preserveBag:true` next to `listings` in that jq object.
This applies to every step, including a one-entry array.
The Action measures the baseline itself. Require a complete audit and
unique matching delivery, unchanged other cells and exact restoration
after confirmation. Expect `bag: RESTORED` instead of `bag: EMPTY`.
A missing or ambiguous match stops the sequence. Never replay it.

One entry starts the streaming [merchant-sell Action](../Actions/merchant-sell/TASK.md).
Two through twenty use one immutable foreground-checked, generation-bound
Action Sequence with only merchant-sell steps. The Harness preflights shapes,
prices, overlaps and duplicates. It checks the installed catalog and the
generation-bound sequence tool before POST. All entries use one copy modifier.
Each step checks its own freshly observed HUD, tab, exact source and backpack.
No data-dependent work runs between steps in the Harness.
In this stream, merchant-route owns the initial HUD checks. Inspect
CANDIDATES for the full bands scanned. By default stash-withdraw proves the empty
bag at EMPTY_VERIFIED. With preserveBag it returns the original grid. After the inline audit, QUICK verifies the exact source and
Ctrl-clicks it once. The game chooses the slot. Verify the amount and
currency before confirmation, then check the sole selected shop page and original occupancy and
close to HUD. SUBMITTED echoes the planned quote. It does not report
a destination or post-listing price. No separate PREVIEW is required.
The [sale Harness](poe2_merchant_sell.py) records cumulative elapsedMs
within each step and stageMs since the previous parent event or step start.
WITHDRAWN to STASH_CLOSED measures closing the stash. STASH_CLOSED to
SHOP measures navigation and opening. Compare route elapsedMs only within
one route, including HUD, CANDIDATES, LOCATED, GUARDED and OPEN.
The standalone [manual listing Harness](poe2_merchant.py) still requires
a preview. The [quick placement probe](poe2_merchant_quick.py) stops
before pricing and confirmation.

A reservation consumes the capture ID, generation and ordered plan together
before POST. It never permanently reserves an item. Read private
`merchant-reservations/<invocationId>.jsonl` under the Harness state root
and the full remote event chain. Steps start at 1. Inspect the most recent
phase even when a child failed before producing its final output. Never
retry on lost transport. Reconcile the actual stash, held cursor, bag and
shop, then use fresh evidence for any remaining unattempted work in scope.
On success verify each returned listing, EMPTY bag and HUD. Do not report
a sale from a listing.

Independent UI calls use `Tools/harness.sh ui` with `poe2/merchant-route`
and mode STASH or SHOP from HUD, or `poe2/merchant-space` with height 1,
2 or 3 in the open shop. The first interacts with a verified label and
the second only observes. Neither is needed before merchant-sell.

### Enter an open Ange dialogue

Only with Ange’s dialogue already open, empty hand, exclusive input and
a fresh matched keyboard capture, enter Manage Shop once.

```sh
jq '{capture:., actionId:"poe2/merchant-route", inputs:{mode:"MANAGE"}}' capture.json | Tools/harness.sh ui
```

Require mode MANAGE and selected=1, tabCount=1 (ordinal, independent of label). Inspect DIALOGUE_SCAN for native
bounds, candidate count and reason. On failure stop. This action never
withdraws, places or lists anything. Audit the current bag separately.

### Diagnose the Ange HUD guard without input

```sh
jq '{capture:., actionId:"poe2/merchant-route", inputs:{mode:"CHECK_HUD"}}' capture.json | Tools/harness.sh ui
```

Inspect output.context (state, panel, inputMode, life) and output.dialogue.
The two observations have separate timestamps. CHECK_HUD never opens the shop
or clears a failed guard. For an actual SHOP refusal inspect that invocation's
HUD_PROBE at stage GUARD and its DIALOGUE_SCAN before considering a new action.

### Close the merchant shop

Use Python 3 with Pillow, a fresh cursor-inclusive native capture with
its image file, exclusive input, nothing held and no modal. The pink
cursor must already be parked at the backpack footer after review.
Do not move it to bypass a failed check. Run within five seconds.

```sh
jq '{capture: ., actionId:"poe2/close-merchant",inputs:{}}' capture.json | Tools/harness.sh ui
```

One shop close click, then at most one close-panel INVENTORY only for a
stable independent backpack. Require HUD. Stop on any failure, no replay.

### Continue from one audited item in the open shop

QUICK accepts measured rectangles one or two cells wide and one to four
cells high. Use the full fresh Ctrl+C fingerprint and exact origin and
dimensions. Class, rarity, name and the presence or number of base lines
do not determine eligibility. An empty first section is valid. Stop on
an existing trade note, uncertain identity or a conflicting footprint.

After a confirmed withdrawal, inspect the current state. Start only with
Ange shop open on its sole selected page, no editor, empty hand, clear filter, exclusive control
and exactly one approved item. Obtain a current COMPLETE backpack-audit
with soleItem=true and no unresolved cells, then a fresh native capture.
Use the approved fingerprint and dimensions and the audited backpack
origin. Save these five fields as item.json. Pass the approved per-item
price as price.json and set AUDIT_ID to the completed audit invocation ID.

```sh
jq --arg audit "$AUDIT_ID" --slurpfile item item.json --slurpfile price price.json \
  '{capture:.,mode:"QUICK",inputs:{auditInvocationId:$audit,item:$item[0],
    price:$price[0],confirmation:"QUICK_LIST_AT_PRICE"}}' capture.json |
  Tools/harness.sh merchant-list
```

The Harness verifies PID, generation, age and exact item against the
receipt. It consumes the audit once before POST and supplies inlineAuditAt
itself. No withdrawal, vacancy search or manual placement preview.
QUICK rechecks the item and price, submits once and requires an empty bag
and return to the shop. SUBMITTED leaves the shop open. It proves neither
a listing location nor a sale. Stop on failure or uncertain transport.
Never replay. Close separately after verifying the current state.

### Verified delivery continuation

For a failed preserveBag shop route only, use the QUICK request above
with one extra field in inputs. Use failedSequenceId for the failed parent
sequence (last started step only), or failedSellId for a single merchant-sell.
Never supply bagBaseline. Keep the original price and delivered item,
including inventoryRow, inventoryColumn, width, height and fingerprint.
Require the single-page shop open with no editor, unchanged original items, a new COMPLETE
audit after failure, and a later native capture from the same process.
Use the active generation for both. Historical evidence binds to its own invocation, step and
withdrawal generation. Only the verified v1 delivery contract supplies
the historical baseline. It cannot authorize a current action on its own.

```sh
jq --arg audit "$AUDIT_ID" --arg failed "$FAILED_SEQUENCE_ID" \
  --slurpfile item item.json --slurpfile price price.json \
  '{capture:.,mode:"QUICK",inputs:{failedSequenceId:$failed,auditInvocationId:$audit,
    item:$item[0],price:$price[0],confirmation:"QUICK_LIST_AT_PRICE"}}' capture.json |
  Tools/harness.sh merchant-list
```

Only VERIFIED withdrawal followed by WITHDRAWN and STASH_CLOSED before
APPLY_PENDING qualifies. Require one unique match and the exact 60-cell
baseline plus its rectangle. The Harness consumes both receipts before
dispatch. Require SUBMITTED, restored baseline and return to shop.
Never retry a failed or uncertain submission, even with a new audit.


### Open QUICK editor

For an interrupted merchant-sell sequence that reached APPLY_PENDING
and opened the editor, retain uninterrupted exclusive control and the
original approved price. Use a fresh matched capture on the same PID.
Pass the parent sequence ID and the exact item (inventoryRow,
inventoryColumn, width, height, fingerprint) and price from the last
step's QUICK_CLICK_PENDING payload. Given that payload as click.json:

```sh
jq --arg id "$FAILED_SEQUENCE_ID" --slurpfile cap capture.json '
  {capture:$cap[0], mode:"QUICK", inputs:{failedSequenceId:$id,
    item, price, confirmation:"CONFIRM_QUICK_EDITOR"}}' click.json |
  Tools/harness.sh merchant-list
```

The Harness verifies the terminal step, delivery, inline audit, original
baseline and pre-key failure. It consumes the parent ID once. Do not
supply an audit ID, rerun the sequence or use this after any digit intent.
This continuation submits only the interrupted item and leaves the shop open.

For a failed standalone merchant-list QUICK with the same editor
still open, uninterrupted control and explicit approval at the original
price. Use the exact original QUICK JSON (including any delivery ID),
the failed merchant-list invocation ID and a fresh matched native capture.

```sh
jq --arg failed "$FAILED_QUICK_ID" --slurpfile cap capture.json \
  '.capture=$cap[0] | .inputs.failedInvocationId=$failed |
   .inputs.confirmation="CONFIRM_QUICK_EDITOR"' original-quick.json |
  Tools/harness.sh merchant-list
```

Require CHECK → QUICK_CLICK_PENDING → EDITOR observation → pre-key focus
failure, no further intent, same PID, original COMPLETE audit within one
hour, exact unique identity and price. The historical generation binds
the old receipts only. The current capture binds dispatch. The original
Ctrl+C fingerprint is historical evidence. In the open editor, compare
the icon at the verified inventory rectangle against the preview and
check all 60 occupied/empty cells, focus and original currency.
Supported continuation heights are 1–4. No withdrawal, pickup, new
Ctrl-click or new clipboard operation. Type the approved price once,
verify amount and currency before confirming and require SUBMITTED with
restored baseline and the sole selected shop page. Never retry a failed continuation.

### Filled QUICK editor

Only after an explicit pre-menu failure following the full digit sequence.
Keep the unchanged editor under exclusive control. Use a fresh matched
capture and the original approved item, price, audit and any delivery ID.
If the initial QUICK typed the amount, supply its failedInvocationId only.
If a pre-key continuation typed it, keep the original failedInvocationId
and add that continuation's failed ID as filledInvocationId.

```sh
jq --arg filled "$FILLED_ID" --slurpfile cap capture.json \
  '.capture=$cap[0] | .inputs.filledInvocationId=$filled |
   .inputs.confirmation="CONFIRM_FILLED_QUICK_EDITOR"' pre-key-request.json |
  Tools/harness.sh merchant-list
```

The Harness verifies the event chain, audit, item, every entered prefix
and currency. The Rule reads the entire unselected 1–4 digit amount from
native glyphs, checks the bag and preview icon and never retypes a digit.
Switch currency only if needed. Require two consistent unique menu reads
and a common safe click point. Recheck price and currency before the
only confirmation. Stop on missing evidence, partial amount, any menu
or confirmation intent in history, lost receipt or previously consumed
attempt. Require SUBMITTED, restored baseline and the sole selected shop page.

### One merchant listing

Use `Tools/harness.sh merchant-list < request.json` in the already-open
Traditional Chinese keyboard merchant shop, 2560×1440, tab labelled `6`.
Clear the filter and cursor and keep exclusive input. Start with a recent
`poe2/backpack-audit` from this process and Rule generation. Require COMPLETE, soleItem=true, exactly one matching item and no unresolved cells.
The audit preserves raw cells and publishes verified occupancy. Only a
guarded footprint with fresh identity can resolve UNKNOWN inside the item.
All other cells must be explicitly empty. For manual placement use the sole
1×1, 2×2 or 2×3 item and an empty 12×12 shop rectangle. Both origins are one-based
top left. Use 1–9999 whole units of exalted, chaos or divine. No valuation.

Send `capture` (fresh native capture metadata), `mode` (`PREVIEW`) and
`inputs` as below, replacing the example identity and coordinates.

```json
{
  "auditInvocationId": "act_example",
  "item": {
    "inventoryRow": 1, "inventoryColumn": 1, "width": 2, "height": 2,
    "fingerprint": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
  },
  "target": {"tab": "6", "row": 1, "column": 3},
  "price": {"currency": "exalted", "amount": 1}
}
```

Preview overwrites the clipboard and moves the pointer. Review the completed
`PLANNED` receipt. Within the listing request, supply a fresh capture, set
`mode` to `APPLY`, repeat all four inputs unchanged and add
`previewInvocationId` and `confirmation` equal to `LIST_ONE_AT_PRICE`
inside inputs. The audit expires after 600 seconds and the preview after
120 seconds. Keep using the same Harness state directory. It reserves the
preview under private `merchant-reservations` before POST, even if transport
subsequently fails. Never remove a marker or replay an uncertain operation.

Only `LISTED` establishes the observed offer, with no claim of a sale.
After failure, inspect the invocation events, held cursor, bag, target and
editor before further action. A pending command may have taken effect.
Do not automatically cancel, relist or issue any further input.

### Read an existing merchant listing

Open the keyboard merchant shop on tab 6 with nothing held and exclusive
input. Use a fresh native capture per item. Specify a known cell.
Height is optional and only echoes a caller hint. The Action checks the
shop page before and after the single copy without probing item size. Choose the actual copy modifier. This moves
the pointer and replaces the clipboard once. It cannot click or enter prices.

```sh
jq '{capture: ., actionId: "poe2/merchant-review", inputs: {target: {tab:"6",row:7,column:5},modifier:"CTRL"}}' capture.json |
  Tools/harness.sh ui | jq '.output | {result,target,fields,fingerprint,price,note,verifiedAt}'
```

Only accept OBSERVED with the intended identity and target. Supported
prices come exclusively from the final Note or 備註. Read `note` for the
original ~b/o or ~price line. Currency tokens are preserved. Safe integers
are JSON numbers. Larger integers, decimals and fractions are strings.
Never evaluate them as floating point. Readback does not grant authority
to enter the same format. A missing or ambiguous price stops the
read. Never replay a listing to obtain a price. Keep copied evidence private.

### Read merchant OCR without input

With the desired screen already visible, use a fresh native capture and
one fixed region per invocation from the executable workspace.

```sh
jq '{capture: ., actionId: "poe2/merchant-ocr", inputs: {region: "SHOP"}}' capture.json |
  Tools/harness.sh ui | jq '.output | {region, capturedAt, nativeX, nativeY, scaleNumerator, scaleDenominator, regions}'
```

Use `EDITOR` for the price dialog and `MENU` for the open currency list. For a right-side tooltip,
use `TIP00`, `TIP01`, `TIP02` from top to bottom for origin columns 1–6,
or `TIP10`, `TIP11`, `TIP12` for columns 7–11. For left-side prices use TIP20–21. For above-item prices use TIP20–21 at x=128 or TIP00–01 further right. The native crop starts at
y=184, 540 or 896 respectively. Each result preserves raw text, confidence
and four crop-relative points. Multiply each coordinate by the scale ratio
and add the native origin. Keep reports private. A failed merchant-list also
records the editor readings it used in `action.poe2.merchant-ocr`
events before text checks. Inspect these events instead of replaying inputs.

#### Existing price editor after a proven pre-key failure

Only for an unchanged, still-open editor after the terminal
`LIST_EXPIRED_DIGIT_PENDING` guard stopped APPLY **before** pressing a key,
or after `LIST_EDITOR_EXPECTED_FOCUSED_GOT_UNKNOWN` with the last listing
phase exactly `PLACE_PENDING` and no digit pending. For `LIST_OCR_ITEM`,
require that same complete phase history plus exactly one later EDITOR
observation before the fresh capture. The same error after typing is
ineligible. The live editor requires an empty bag, matching icons, currency, button and price. Item identity comes from clipboard fingerprints, never name OCR.
Keep exclusive input. No cursor movement, re-opening or compensation.
Review the original plan before one editor confirmation. Supply a
fresh capture after any Rule change, plus the original completed preview
report and the failed invocation ID. Build the request locally with

```sh
jq -n --slurpfile cap capture.json --slurpfile prev preview.json --arg failed "$FAILED_ID" '
  $prev[0] as $p | {capture:$cap[0], mode:"CONFIRM_EDITOR",
    inputs: (($p.output | {auditInvocationId,item,target,price}) +
      {previewInvocationId:$p.invocationId, failedInvocationId:$failed,
       confirmation:"CONFIRM_OPEN_EDITOR"})}' > confirm-editor.json
```

Review the request, then invoke `Tools/harness.sh merchant-list` once with
that JSON on stdin. The Harness verifies the failed journal and original
same-generation audit and preview (up to one hour for historical identity),
reserves the failed invocation once and binds live control to the current
capture generation. It never sends a pickup or placement. Missing receipts,
a changed editor, or any uncertainty after the key require manual inspection.

The tooltip OCR regions and merchant-amount are standalone diagnostics.
Neither can verify a listing or substitute for a missing note.

### Explore one Ange quick placement

Use only when the previous price is known and matches the intended listing. Open shop 6, empty cursor, exclusive input, one matching backpack item.
Use a fresh native capture and a planned item JSON with inventoryRow,
inventoryColumn, width, height and fingerprint. Use the actual copy modifier.

```sh
jq --slurpfile item item.json '{capture:.,item:$item[0],modifier:"CTRL",confirmation:"QUICK_PLACE_ONCE"}' capture.json |
  Tools/harness.sh merchant-quick-place
```

The Harness consumes this capture once. INPUT_RELEASED and UNVERIFIED
hand control back immediately. Inspect a fresh frame even on failure.
Never replay, infer a destination, enter a price or confirm automatically.
