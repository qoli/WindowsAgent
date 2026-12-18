# V9 endgame minimap coverage research

This standalone experiment suggests how to explore the remaining area with
less repeated travel. It has no Action, registration, installer or automatic
startup. The Rule deployment excludes `Tools`. Keep video, crops, journals
and review forms in private storage.

The [V9 LAN map](web/README.md) uses the same navigator in a separate
`webatlas` build. It has its own WGC session and reads area transitions from
`Client.txt`. Its browser displays measured terrain and public campaign
references. The reference data never enters the V9 direction calculation.

The original arrow overlay samples a 360 × 270 crop at (1550, 6) from
1920 × 1080 Evidence frames at 1 Hz. No campaign route, health bar, future
frame or game memory is used. The navigator cannot tell whether a room
contains enemies or whether every monster is dead. The game's completion
message does not end exploration.

## How the arrow chooses a direction

1. Align the current minimap with the previous view and update local walls,
   blue exploration edges and measured positions. Reject locations already
   close to the trail. A yellow door can join two supported approaches in
   either direction. Neither a door nor a transition icon is a destination.
2. Score reachable edges by visible support and path cost. Penalize both
   the immediate approach over previously walked cells and the length of
   the near leg within 20 pixels of positions at least five seconds old.
   A return is allowed when necessary. `Shared` estimates that overlap in
   minimap pixels for the near part of a raster route.
3. Favor continuous travel until recent linked motion shows a substantial
   reversal. Then give nearby, well-supported side branches a bounded bonus.
   Use the first arrival direction at a fork, so returning from one spur
   does not make the opposite spur look like the main corridor.
4. Remember unresolved branches observed from multiple positions. If local
   evidence runs out, score measured return paths to their viewpoints. Stop
   planning at the viewpoint and reassess as the frontier comes back into
   view. Retire branches after a visit or repeated disappearance.

Cyan indicates exploration and gold indicates a return. A solid arrow needs
consistent supporting evidence. Hollow means tentative, including a return
to an unresolved junction. Shapes do not encode calibrated probabilities.
The arrow hides during a full map, while stationary or without a supported
direction. Historical V8 logs can also contain green transition arrows.

Only a continuous full-map interval permits a wider search for position.
Check actual overlapping patches because a 256-pixel phase correlation can
wrap to the wrong side. For a short full-map interval, test the normal
estimate first, then a half-scale estimate of the same minimap. After 55
seconds, require two matching historical views and stop trying after 120
seconds. A recovered pose never creates a walkable link across the missing
interval. A gap in Evidence slots, a fresh process or failed alignment
clears local history. Process instances separately during replay. This
experiment does not identify loading-screen text or restore an instance by
name.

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
python3 "$nav/review_sessions.py" travel "$private/replay.jsonl"
python3 "$nav/review_sessions.py" index "$private/replay.jsonl" > "$private/map-01.json"
```

Set `RENDER` to an empty existing output directory to also save annotated
crops. Review openings on the original images to avoid bias from the arrow.
Use `index --first 1 --last 540` for an inclusive range inside a longer log.
Use the same export and offline replay pipeline in both groups. The live
overlay journal measures display availability and has a different format.

## Measure repeated travel

Use the same offline V9 build for every arm. The `travel` command reads
the replay's explicit `Linked` steps. It ignores unlinked positions, hidden
intervals and sub-eight-pixel motion. It samples each measured segment at
intervals of at most four pixels and counts overlap with prior segments
within 12 pixels and 45 degrees of parallel or reverse travel. Perpendicular
crossings and repeated matches to the same sample do not add distance.
Only the current coordinate segment contributes prior paths. The output
includes the source hash, missing slots, measured and repeated distance in
minimap pixels and the repeated share. With no measurable motion, the
share is null.

This is a trajectory proxy. Pauses, combat, missing intervals and resets
can bias it. Pair it with evidence of comparable exploration progress.
A different arrow on a recording cannot change the player's recorded
route. Actual savings and clear quality require separate live runs.

## Measure full-map openings

Use the first visible trial to report one player's observed behavior.
For comparison, match **different whole endgame instances** by layout and
difficulty. Keep build, HUD settings and recording conditions consistent.
Before collecting additional pairs, save a randomized order using
`python3 "$nav/review_sessions.py" order --pairs 8 --seed 27041` with a
chosen pair count and seed. Never split one map between groups or count a
return to the same instance as a new sample. Keep campaign and synthetic
runs separate from the endgame comparison.

1. Observe from first control through departure, including cleanup after
   the completion notice. Use the same candidate throughout a `visible` run.
   Leave it off throughout a `hidden` run.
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

For this secondary usability check, `findPer10m` is 600 times confirmed
navigation openings divided by active seconds. Check total openings,
unclear reasons, map-open seconds and completion alongside it. A negative
paired difference means fewer openings with the visible arrow for that measure. One run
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
64 speed, pause and occlusion cases under `97000`. The fixed-trajectory
stress test reports resets and pose errors greater than 2.5 pixels
separately. Verify the frame digests match when comparing two builds.

`TestCoverageSweep` writes 512 fixed-speed cases under `145000` and 256
variable-speed cases with pauses under `187000`. These use different seeds
from development. Each simulated walker can move at most 48 edges. At each
junction it follows the closest legal bearing within 45 degrees, using
the same local walker when the arrow is unavailable or unmappable. Only
the grader can see the reference graph. `Floor` counts floor pixels
revealed by the simulated sensor at the end of each walk.

For each pair, check identical family, seed, points and adjacency. Report
the number of completed graphs, visited fraction and revealed floor fraction
at the shared budget, including unfinished runs. Compare total distance and
repeated undirected edge distance at the first arrival at the smaller of
the two visited-node counts. Use `Progress[count-1]`. A new edge to an old
node and a return from a dead end are recorded separately. Equal counts
can cover different places. These tests measure simulated coverage only.

```sh
mkdir "$private/simulation"
POE2_NAV_BENCH_DIR="$private/simulation" go test -count=1 -parallel 4 \
  -timeout 1h -run '^Test(AbstractMaze|FrameRateStress|CoverageSweep)$' "./$nav"
```
