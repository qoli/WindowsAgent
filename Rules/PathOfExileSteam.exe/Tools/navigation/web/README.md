# V9 LAN map

The Mac hosts a read-only map at `http://<Mac LAN IPv4>:8799/`. The viewer
listens on `0.0.0.0:8799`. The Windows producer is a bounded, headless build
of the navigation tool. There is no installation, input injection, visual log
requirement or scheduled launch. The ordinary V9 arrow still uses the shared
Evidence frame tap.

## Which processes need to run?

| Display | Windows frame source | Required for live tracking |
| --- | --- | --- |
| Web map | Independent WGC session in `atlas_windows.go` | Game, web producer and Mac viewer |
| Original V9 arrow | Evidence frame tap in `live_windows.go` | Game, Evidence recording and arrow overlay |

Visual Log reads the same tap as the original arrow. Neither display reads
Visual Log output. Running both displays together adds a second capture
session. Both call the same V9 navigation code. Only the web producer reads
`Client.txt` to name the area. The log provides no player coordinates.

## Start from the repository root

Use Go as specified in the root `go.mod`, Node 22.18+ with npm, and Python
3.10+ with the packages in [requirements.txt](requirements.txt). Use a
private virtual environment for Python dependencies. Prepare the index and
binaries on the Mac. The initial download contacts the public sources below.

```sh
web=Rules/PathOfExileSteam.exe/Tools/navigation/web
"$web/map.sh" build
"$web/map.sh" data
"$web/map.sh" serve
```

Keep the viewer running. In another terminal on the same Mac, use the
configured `use-windows-pc` clients
with the intended Steam game in the foreground at 2560 × 1440 on the primary
monitor. Resolve the operator's PC profile and read its `pc-spec.md` before
a live run. Run the following from the repository root.

```sh
web=Rules/PathOfExileSteam.exe/Tools/navigation/web
"$web/map.sh" connect
"$web/map.sh" status
```

The connection helper prints the LAN address after a signed frame arrives.
It checks health, a new foreground capture, the installed Rule generation,
the image dimensions and the staged executable's SHA-256. It uses the PC
Skill's SFTP and structured process clients. Set `WINDOWS_PC_SKILL` only to
specify a different location of that same Skill. The default location is
`~/.agents/skills/use-windows-pc`.

The producer is bound to this game process. It ends when the game exits,
the timeout expires or a terminal error occurs. Its default limit is 24 hours.
Use `connect --seconds 300` for a five-minute run. After a game restart or
session timeout, bring the game to the foreground. Run `"$web/map.sh" connect`
once more. There is no need to rebuild or restart a healthy viewer.
Closing a browser tab only disconnects that viewer. Stopping the Mac server
also ends the producer on the next failed upload. A fresh producer starts a
new trace. The Windows temporary executable can be removed after it exits.

## Read the map

- The initial view follows the game. Select the status light to see the live
  zone ID, last sample time, relative position and V9 decision. `Client.txt`
  identifies area transitions for the current PID and start time. Matching
  re-entry records start a fresh V9 coordinate segment. The browser may
  reconnect that segment to recent observations of the same area (see below).
- The producer requests one 360 × 270 reference crop per second from its own
  persistent WGC session. Running the original overlay as well adds a second
  consumer. The main V9 algorithm aligns successive crops, estimates position
  and suggests an exploration or return direction. The arrow shows the
  suggestion. A dot represents position without a supported direction.
- Pale strokes represent walls and blue strokes indicate possible unexplored
  edges. The dashed path joins only measured, linked steps. Orange and blue
  glyph detections are candidates. They do not identify a particular exit,
  NPC, boss or quest state. A separate classifier looks for both arcs, the
  inner triangle and gaps in the pale oval waypoint symbol. Three consecutive
  detections at the same relative world position confirm a waypoint. A blue
  checkpoint, a portal or an ambiguous pair cannot identify it.
- The full map or a travel panel can hide the minimap. The live player marker
  disappears. A background game pauses sampling. Loss of reliable alignment,
  a sampling gap or a changed instance resets the coordinate frame. The server
  expires an inactive feed after four seconds. No prior position is reused.
- The campaign picker accepts English, Traditional Chinese, boss names and
  area IDs. Manual preview suppresses the live layer. Use **預覽 · 返回即時**
  to resume. For supported zones, **比對入口線索** navigates Act-Decoder
  branches. **查看原圖** preserves the original annotations. Several images
  are notes, hints or example runs. A topology only describes connections.
- A browser worker compares sampled wall contours across eligible Act-Decoder
  layouts, four quarter turns, reflection, translation and scale. A unique
  waypoint in both maps constrains the fit. A plausible preceding area gives
  an entrance hint only. **自動疊合** indicates strong geometric agreement.
  **試疊** is tentative. The percentage is the fraction of sampled measured
  walls within 10 minimap pixels of a public wall. It is not a seed probability.
  With insufficient or conflicting evidence the initial view keeps measured
  terrain visible. Use **試疊** to inspect a candidate or **分開** to compare.
- The orange Halani Gates example can disagree with the traversed map. When
  it does, a unique waypoint and several sufficiently distinctive turns can
  instead orient the Qutm diagram, labelled **地標推估**. Its independently
  normalized axes are fitted only for this schematic. The joined view marks
  the estimated boss direction and waypoint. On return, the viewer checks
  the turns in each visit independently and withholds the estimate when
  supported directions conflict. **分開** shows the public lines.
  Neither the estimate nor the Act-Decoder dot confirms a boss sighting.
- Use **地形版本** to choose a diagram and **恢復自動** to unpin the choice.
  **傳送點校準** pairs the identified waypoint with the public waypoint, or
  asks you to pick the missing location. **單點校準** lets you specify both
  ends of a shared landmark. Scale, rotation and reflection keep that point
  fixed until **解除固定**. A single point alone cannot determine direction.
  **兩點校準** takes two pairs of measured/reference points. Mirror first if
  needed. **微調** drags or scales the reference, **固定疊圖** locks a fit,
  and **重設對齊** clears the adjustment. None of these changes V9 navigation.
- For an area with no public geometry the live map still shows measured
  terrain and events. **查看區域連接圖** opens a diagram of connected areas.
  Its arrangement has no geographic meaning. The initial dataset contains
  area IDs and events for Acts 1–6. The pinned decoder has images for Acts
  1–4. No seed reconstruction or live boss confirmation is attempted.

## Returning to a zone

The tab keeps a map for **10 minutes** from its last live observation, keyed
by the canonical area ID behind the displayed name. Previewing a map does
not count as an observation. Selecting another preview and returning to the
same live trace preserves the calibration immediately. A temporary trip to
another area, a tracking break or a new V9 origin requires a shared waypoint
or a distinctive overlap of measured wall pixels before combining the maps.
A waypoint seen later can correct the translation. With limited overlap,
**手動接回** lets you point to one shared landmark on the current map and
then on the saved one. Trail lines stop at the end of each visit. During
**等候共同地標**, only the current live position is displayed. A stored
position never stands in for a fresh one.

For a newly rolled instance with the same name, choose **地形版本 → 重置本區**.
This discards that area's saved measurements and calibration, keeping the
current V9 segment. No other area is reset. The viewer does not distinguish
same-name instances by seed. Each tab has separate history, held in memory
with a best-effort session-storage snapshot on page exit for reloads. It
contains only the typed map layers and view settings. Expired entries are
discarded before reuse. Closing the tab ends this history.

## Trust and storage

Use a trusted private network. Any reachable private client can view the
current map and event index over HTTP. There is no TLS or browser login.
Do not forward the port to the public Internet. The viewer has no Windows
command, file or screenshot proxy. Only the producer can sign a new frame.
The Windows process consumes and removes the staged key file on startup.
Observe the usual WindowsAgent trust boundary on the operator network.
Keep system clocks in sync for the timestamp checks.

The feed contains only typed map fields, relative geometry, categorical
palette masks and timing. Neither raw screen pixels, log lines, chat, numeric
seeds, host details nor process identifiers are sent to the viewer. The
server holds one snapshot in memory. Binaries, UI, public cache, index and
the 32-byte key live under
`${XDG_STATE_HOME:-$HOME/.local/state}/windowsagent/poe2/webatlas`
outside the checkout. To refresh mutable page data, move the `public-cache`
directory aside and run `map.sh data`. Reload the browser after publication.
An atomic rename keeps incomplete indexes out of the viewer.

## Public sources

- [PoE2DB area data](https://poe2db.tw/us/Act_1) and
  [localized names](https://poe2db.tw/tw/Act_1) supply area identifiers,
  events, connections and numeric topology. Client-side route hints
  are annotated independently of player progression.
- [Act-Decoder instructions](https://github.com/Lailloken/Exile-UI/wiki/Act%E2%80%90Decoder)
  and [the pinned PoE2 image library](https://github.com/Lailloken/Exile-UI/tree/299465000cdca442856a623f04b2c362aa9005e0)
  supply clues, examples and symbols. The local viewer serves the upstream
  license at `/decoder/LICENSE.txt` and links the originals.
- [Qutm](https://github.com/Vyary/qutm/blob/f99941367db57617e15017c3ed74d92a0c7eeaba/src/assets/layouts.json)
  supplies additional landmark graphs. The importer scales points and
  normalizes icon classes. See the [Apache 2.0 license](https://github.com/Vyary/qutm/blob/f99941367db57617e15017c3ed74d92a0c7eeaba/LICENSE).
- [Campaign Codex](https://mobalytics.gg/poe-2/guides/campaign-layout-act-1)
  informs Clearfell landmarks. [PoE2DB quests](https://poe2db.tw/us/Quest)
  and the [Raiddex Act 5 route](https://raiddex.com/en/path-of-exile-2/guides/act-5)
  inform the route and reward notes.

## Validation

```sh
nav=Rules/PathOfExileSteam.exe/Tools/navigation
go test -race "./$nav/..."
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet -tags webatlas "./$nav/..."
ATLAS_INDEX="${XDG_STATE_HOME:-$HOME/.local/state}/windowsagent/poe2/webatlas/campaign.json" \
  python3 -m unittest discover -s "$nav/web" -p 'test_*.py'
npm --prefix "$nav/web/ui" test
npm --prefix "$nav/web/ui" run build
```

Omit `ATLAS_INDEX` for synthetic Python checks only. For acceptance, verify
that the actual LAN page updates across an area transition and that the player
marker disappears when the minimap is obscured. Check a same-area return
with and without a verified waypoint, plus expiry, manual clearing, and a
preview round trip. Verify that uncertain geometry does not force an
unregistered reference over the measured map.
