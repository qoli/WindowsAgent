# Elite Dangerous serviced Auto Launch and leave station

This interruptible linear Streaming Action begins only after a supervising
model supplies `stationConfirmed: true` for the visible docked cockpit menu.
It first delegates to `elite-dangerous/prepare-auto-launch` with
`activateAutoLaunch=true`. The child reads the remembered four-tile service
focus, cyclically aligns to Refuel, visually confirms Refuel and Repair before
their safe purchase attempts, and then selects `AUTO LAUNCH`. Grey service
tiles remain keyboard-focusable, so the grayscale CV classifies focus rather
than availability. Unknown or contradictory focus fails without a fixed-input
fallback, and successful input remains distinct from launch evidence. The
workflow then starts observing raw flight prompt text, classified flight
status, ship status, and visual ship speed.

After observing `AUTO_LAUNCH` or `WAITING_IN_QUEUE`, the workflow latches that
positive evidence and follows the visible motion lifecycle. A `MOVING` speed
observation, representing a qualified value of at least 10, proves that Auto
Launch moved the ship. Five later samples without
another classified Auto Launch prompt establish a handover candidate; raw OCR
garbage is neutral rather than a false clear signal. While Mass Lock remains
`ON`, the low-speed handover accepts two classified `STOPPED` or `LOW_SPEED`
observations within an eight-sample window. `UNKNOWN` never contributes to a
Gate. Intervening `UNKNOWN` samples do not erase valid low-speed evidence,
while a later `MOVING` observation does. A `WAITING_IN_QUEUE` prompt also
requires fresh evidence of `AUTO_LAUNCH` with `MOVING` speed before the
low-speed handover can proceed. The game can remove its prompt when the
station's exit timer expires. Prior movement and a blank prompt while the
ship remains queued cannot authorize throttle. `WAITING_FOR_QUEUE_DEPARTURE`
records this decision. A positively observed Mass Lock release can still
complete the game-controlled departure.

After four minutes from Auto Launch selection, a confirmed stationary queue
with current `STOPPED` speed and Mass Lock `ON` invokes `return-to-main-menu`
once. The budget leaves time for the game's Exit cooldown before the observed
five-minute departure limit. The queue must have shown `WAITING_IN_QUEUE`
with stopped speed since the last observed movement. A missing prompt can
bridge that observation when speed still confirms stopped, as can happen when
the game deactivates Auto Launch. A current `AUTO_LAUNCH` prompt or renewed
movement gives the game time to continue. The event records elapsed time from
selection. The exit child must confirm two main-menu captures. The parent
then confirms the previous Solo session and origin from the Journal and
calls `enter-solo-play` once. Other game modes and an unconfirmed previous
session end at the main menu. Before sending any flight control, require a new
Journal Location in that origin System after Solo LoadGame and CURRENT cockpit
Status without Docked, Landed, Mass Lock, Supercruise, overheating or an active
FSD charge. On confirmation that the game respawned the ship outside the
station, finish with the usual throttle-0 and three current visual stop
observations. Completion includes `queueRecovery` with the exact System
address, Location and Status timestamps. An unverified reentry ends without a
flight input. Menu or session failures propagate without another relog.

After Auto Launch is confirmed, a
single conflicting docking prompt leaves control with the game and clears the
pending handover evidence. The event preserves the prompt text and capture
timestamp. Two distinct consecutive docking-prompt observations end the
workflow explicitly. If the observed Auto Launch lifecycle
itself releases Mass Lock after movement was proved, the Action records
`AUTO_LAUNCH_MASS_LOCK_RELEASE`, commands 0%, and proceeds directly to visual
stop verification; it must not inject a late 100% command after the ship has
already left the station's Mass Lock range. Otherwise it calls
`elite-dangerous/set-throttle` with `100` and emits the resolved preset,
binding file, logical control, and physical key. After Mass Lock is `OFF` for
two consecutive samples, it calls the same Action with `0` and enters
`VERIFYING_STOP`. Completion requires three consecutive current-frame
`STOPPED` samples backed by the dedicated slashed-zero pixel topology in
`ship-speed`. A qualified multi-digit OCR observation makes that classifier
conflicting rather than stopped. The stop loop invokes only `ship-speed`;
it does not rerun flight-prompt or ship-status OCR after the already-confirmed
Mass Lock OFF gate, and its events mark those unobserved fields explicitly.
Each contributing frame must be classified `STOPPED`; `LOW_SPEED`, `MOVING`,
or `UNKNOWN` clears the count. Failure to confirm zero within 60 samples fails
the workflow instead of reporting completion from the throttle command alone.

If commanded 100% yields no measured departure progress halfway through
the existing 20-sample progress gate, two current stopped or low-speed
observations with Mass Lock ON and the Auto Launch prompt absent allow one
reapplication of that same binding. The event records the reapplication.
The existing progress deadline and 0% failure compensation still apply.

Every update separates `commandedThrottle` from `observedSpeedState` and
`observedSpeedDisplayValue`. A successful input command is not reported as
observed speed. Events retain the speed classifier state, diagnostic raw
candidate, reason, raw text and confidence, plus the Auto Launch age, movement
latch, peak speed, classified low-speed confirmation count, selected handover
evidence mode, handover-candidate flag and explicit gate decision. Stop
verification also reports its age, zero confirmation count, and decision. The
terminal result records the final command and the evidence from the final
independent visual speed observation.

The fixed observation interval is 250 ms between sequential samples. The
workflow skips at most five explicitly coded transient WGC capture failures,
including the stable `SCREEN_CAPTURE_FAILED` wrapper returned by a failed
screen observation child,
emitting every skipped sample as `OBSERVATION_ERROR`; a sixth such failure or
any non-WGC child failure terminates explicitly. Before commanding 100%, it
registers a runtime failure compensation that unconditionally invokes throttle
0 if any later failure occurs. A successful normal-path throttle-0 command
clears the compensation.

The workflow fails explicitly if Auto Launch is not observed within 600 samples,
if lifecycle handover is not confirmed within 720 samples, if Mass Lock becomes
`OFF` before the 100% command, if Mass Lock remains `UNKNOWN` for 20 samples,
if speed state and values contradict each other, if throttle 100 does not
produce a `MOVING` observation within 20 successful samples, if departure does not release
Mass Lock within 600 samples, or if zero speed is not visually confirmed within
60 samples after the 0% command. Cancellation stops the workflow and prevents
later controls. Speed verification uses current visual evidence throughout,
including after the separate Journal and Status checks for a Solo reentry.
