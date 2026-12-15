# Enumerate visible campaign waypoints

For discovery, read the [Harness cache](../../Tools/README.md#campaign-map-discovery)
first. Do not scan for an ordinary lookup, cache miss, or old observation.
The stream below is the live refresh primitive. Use it only for an explicit
user update or an explicit Realtime refresh proposal selected by Decisions.

Invoke `poe2/map-waypoints` once per requested visible chapter in the Traditional Chinese
keyboard travel UI (chapters 1–4, default layout, native 2560×1440). Pass the
fresh foreground PID as `inputs.expectedProcessId` and pin the observed Rule
ID and generation in `expectedRule`. Ensure exclusive input and released
controls. This linear stream moves the pointer only. It cannot select a
destination or switch tabs.

1. Check the travel header and selected chapter. Park at (150,118).
2. For each calibrated slot, recheck the header, selected tab and concentric
   icon profile in one native WGC batch. Round, square town, cave and
   undiscovered icons are candidates. Measure blue coverage before hover
   within the central disk (radius < 15) and ring (20–24 native pixels).
   Keep seasonal shields as UNSUPPORTED with their location and blue state.
   Skip hover for these separate encounters, including blue shields.
   Unrecognized geometry stops the scan. New layouts need calibration.
3. Hover the verified center and require pointer readback. Locate a dark panel
   above or below. Read an overlapping 560×468 reference tile twice using the
   resident PP-OCRv6 Small DirectML profile. Translate region-local centers to
   1920×1080 reference coordinates for alignment. Output native x and y.
4. AVAILABLE requires a blue core, or a town's illuminated ring around the
   house glyph, plus two matching observations of a centered movement footer
   and a matching title or an aligned level/town row. Use the footer spelling.
   Allow 島/岛, 沒/没 and 奧/奥 script variants. Conflicting names never qualify.
   An area without a core (including a cave with only a blue rim) is
   WALK_FROM_NEIGHBOR. Preserve its position even if no name can be read.
   The edge to a specific neighbor is not inferred. Contradictory evidence
   or a missing travel prompt for a lit waypoint yields UNKNOWN.
5. Park between probes and after completion. Recheck the chapter before
   returning. Stop on foreground, process, viewport, source, frame ordering,
   or chapter drift. Cancellation runs the foreground-bound park compensation.

Watch through the terminal event. On completion, `availableSlots` holds
one-based IDs into `waypoints`. `walkSlots` lists areas requiring an approach
from a neighboring area. Each record includes its native center, blueCore, blueRing, name,
footer, availability, evidence time and reason. `summary` covers all candidates.
The Harness preserves these observations for planning. After a UI change
they no longer prove current visibility. They never authorize travel.
