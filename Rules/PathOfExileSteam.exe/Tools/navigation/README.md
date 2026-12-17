# V8 minimap navigation research

This is a standalone experiment for endgame exploration. It has no Action,
registration, installer or automatic startup. The Rule deployment excludes
`Tools`. Keep video, crops, journals and review forms in private storage.

V8 takes one 360 × 270 crop at (1550, 6) from each 1920 × 1080 Evidence
frame at 1 Hz. It aligns consecutive minimaps, remembers the walked trail and
scores reachable unexplored edges and branches. When an edge is out of view,
the navigator can retrace a measured path to a junction. A yellow door can
join two supported approaches in either direction. A door by itself never
becomes the destination. No health bar or campaign route is used.

Cyan suggests exploration, gold a return along a known path and green a
candidate transition. A solid arrow needs stronger, consistent evidence.
A hollow arrow marks a tentative suggestion. These are relative confidence
levels. Neither guarantees an exit. The arrow disappears during a full map,
when the player stays still, or when no direction is supported. Tracking
can recover from a full map using matching keyframes. Lost alignment or a
gap in the input resets the local history.

## Offline replay

Run from the repository root on a non-Windows host. Set `private` to an
external research directory. Supply one top-down RGB PNG crop per second
in numeric order, with names like `00001.png`. Preserve gaps in the slot
numbers. Process each instance separately.

```sh
nav=Rules/PathOfExileSteam.exe/Tools/navigation
mkdir -p .build
go build -trimpath -o .build/poe2-replay "./$nav"
.build/poe2-replay "$private"/crop/*.png > "$private/replay.jsonl"
python3 "$nav/review_sessions.py" index "$private/replay.jsonl" > "$private/map-01.json"
```

Set `RENDER` to an empty existing output directory to also save annotated
crops. Review openings on the original images to avoid bias from the arrow.
Use `index --first 1 --last 540` for an inclusive range inside a longer log.
Use the same export and offline replay pipeline in both groups. The live
overlay journal measures display availability and has a different format.

## Measure full-map openings

Use the first visible trial to report one player's observed behavior.
For comparison, match **different whole endgame instances** by layout and
difficulty. Keep build, HUD settings and recording conditions consistent.
Before collecting additional pairs, save a randomized order using
`python3 "$nav/review_sessions.py" order --pairs 8 --seed 27041` with a
chosen pair count and seed. Never split one map between groups or count a
return to the same instance as a new sample. Keep campaign and synthetic
runs separate from the endgame comparison.

1. Observe from first control through completion or departure. Use V8
   throughout a `visible` run. Leave it off throughout a `hidden` run.
   Record both with Evidence. Report interrupted trials, expired overlays,
   uncertain boundaries and gaps separately. Keep zero-opening maps.
2. The index groups adjacent `MAP` samples as candidates. Verify the full
   recording, remove false events and add misses in `events`. Each event
   has inclusive `first` and `last` slots. Set `purpose` to `navigation`,
   `progress`, `other` or `unclear` from the player's report or clear
   behavior. Avoid inferring intent from the arrow. A brief opening can
   fall entirely between samples.
3. Set `cohort` to `endgame`, use an anonymous unique `instance`, assign
   the same `pair` and `layout` within a pair, and record `arm` and the
   boolean `finished`. In `exclude`, enter disjoint inclusive intervals of
   non-play time such as `[[18, 29]]` for gear management. Keep combat and
   time spent viewing the map. Preserve the source digest and missing
   slots. Set `verified` to true only after review.

```sh
python3 "$nav/review_sessions.py" score "$private/map-01.json"
python3 "$nav/review_sessions.py" compare "$private/map-01.json" "$private/map-02.json"
```

The primary measure is `findPer10m`, calculated as 600 times confirmed
navigation openings divided by active seconds. Check total openings,
unclear reasons, map-open seconds and completion alongside it. A negative
paired difference means fewer openings with V8 for that measure. One run
alone cannot show a reduction. Unknown intent, speed and player familiarity
can bias the comparison.

## Windows trial

```sh
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -ldflags="-H=windowsgui -s -w" -o .build/poe2-navigation.exe "./$nav"
python3 scripts/verify-windows-pe-subsystem.py .build/poe2-navigation.exe --expect gui
```

For an authorized, time-limited test in the signed-in session, first verify
the foreground executable, PID and Rule with the maintained capture helper.
The only calibrated viewport is a full 2560 × 1440 primary client at (0, 0)
using the default minimap settings. The companion reads the existing
`Local\WindowsAgent.Evidence.PoE2.v1` WGC frame tap. Start Evidence separately.

Launch `poe2-navigation.exe <game-pid> <seconds>` without taking focus, in
a fresh temporary directory. The duration is 10–600 seconds. The process
creates an exclusive sibling `.exe.jsonl` file. Check `ready`, per-frame
`visible` and decisions, then `closed` or `error`. The process exit code alone
cannot establish display success. The window is click-through, non-activating
and excluded from capture. It hides on focus loss or stale frames and exits
after seven seconds without a valid input. It sends no game input.

## Regression checks

```sh
go test -count=1 "./$nav"
python3 -m unittest discover -s scripts/tests -p test_poe2_navigation.py
```

For the optional non-Windows simulation batches, create an empty absolute
output directory. The runs write 128 generated maze cases under `91000` and
64 speed, pause and occlusion cases under `97000`. They test reproducibility
and routing behavior. Actual player map usage requires reviewed recordings.

```sh
mkdir "$private/simulation"
POE2_NAV_BENCH_DIR="$private/simulation" go test -count=1 -parallel 4 \
  -run '^Test(AbstractMaze|FrameRateStress)$' "./$nav"
```
