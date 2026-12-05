# Clear a stellar obstruction with explicit Supercruise entry modes

This interruptible linear Streaming Action owns two explicit modes.
`startMode=NORMAL_SPACE` (also the compatibility default) retains the bounded
Escape Vector, heat, FSD-entry, and Supercruise separation workflow described
below. `startMode=SUPERCRUISE` uses the stellar mode of the shared
Supercruise separation Action.

The existing-Supercruise path first commands 0% and requires Status evidence
for idle Supercruise without either FSD charge. It calls
`fixed-supercruise-sphere-separation(mode=STELLAR_ARRIVAL)`. The child observes
two current stellar footprints, selects an outward yaw, and follows the
footprint to the side of the viewport at 0%. After watching the limb leave
and turning farther in the same direction, it confirms idle Supercruise
without overheating before commanding 100%. It checks for the stellar
footprint again during separation, then returns to 0% and confirms
Supercruise twice.

The result retains the `EXISTING_SUPERCRUISE_FIXED_SPHERE_SEPARATION` evidence
value used by other transit Actions. `initialTurnCount` includes any pulses
beyond the nominal eight. The child events record the witnessed edge and
the observed low-signal frames that authorized acceleration. Callers own
target restoration, alignment, and later FSD Gates.

The Action commands 0% throttle and records `hyperspace-target-occlusion` only
as diagnostic context. Forward-view CV does not choose an attitude command or
claim an escape angle. Landing Gear and Cargo Scoop must be visually OFF. The
latest AVAILABLE `Status.json` must describe normal-space idle flight with
Mass Lock OFF, and three visual heat readings at or below 60% are required
before a probe.

## Ephemeral Escape Vector state

The Supercruise Escape Vector exists only while FSD is charging. It is not a
durable target, Monitor result, or state that remains visible after charge is
cancelled. Each prealignment cycle therefore has a strict lifetime:

1. keep throttle at 0% and briefly start Supercruise charging;
2. require a newer charging Status snapshot;
3. sample `compass(mode=ESCAPE_VECTOR_CHARGE)` with 137 ms between observations.
   Keep the confirmed charge open for at most 3,600 ms, with less time when
   the latest confirmed starting heat is nearer 70%. Use 180 ms of probe time
   per percentage point of headroom. The recorded 51% to 69% rise during the
   first three seconds sets the scale of this budget;
4. require two samples with matching SOLID or HOLLOW presentation and at most
   eight reference pixels of total displacement from one another;
5. cancel charge and verify a newer non-charging Status snapshot;
6. consume that Compass snapshot with at most one bounded attitude pulse;
7. invalidate the snapshot and cool before another probe.

Streaming events expose that lifetime as `escapeVectorEvidenceState`:
`LIVE_CHARGE` is a currently visible charging Compass observation,
`CACHED_ONE_SHOT` is Action-local evidence that may authorize only the next
attitude pulse, and `EXPIRED` means no later command may use it. Historical
Compass coordinates in the log are evidence, not a durable world-state claim.

`flight-status=FSD_ESCAPE_VECTOR_REQUIRED`, an absent-to-detected Compass
transition, presentation change, or at least eight pixels of pre/post-charge
movement establishes charge ownership. The OCR-derived flight status covers
the valid case where the pre-existing destination and the Escape Vector have
identical Compass geometry; the Action still requires two consistent SOLID or
HOLLOW samples before using any direction. The zero-input `flight-status`
Action owns fresh prompt OCR and classification, and is sampled both when the
new charging Status first appears and after the bounded Compass window so a
late HUD prompt is not missed. Missing
samples are emitted explicitly instead of silently shrinking the voting
window. The 137 ms interval intentionally walks across the flashing Compass
phase; a fixed 100 ms interval reproduced alternating and then fully
phase-locked `COMPASS_NOT_VISIBLE` bursts. Sixteen samples also cover the
observed delayed HUD presentation after a later probe charge.

An entire probe can coincide with a period where the flashing Compass and
the short OCR prompt are absent. The Action cancels at the time budget,
verifies newer idle Status, cools, and can use another of the eight probes.
An expired probe cannot count as positive direct-entry evidence. The final
charging alignment also uses the charging Compass mode.

When the eighth prealignment probe sends a correction, one further short
probe verifies its result. The verification can establish a centered
Escape Vector and keeps the correction count bounded at eight.

A charging Compass reading in the center completes alignment and hands the
entry countdown to the game. If charge cancellation crosses an independently
confirmed Supercruise entry and commanded 0%, the Action restores outward
throttle. After entry through the confirmed Escape Vector, the Action logs
overheating and continues outward at 100%. It commands 0% after at least
30 seconds, a clear forward observation, and confirmation that overheating has
ended. The existing cooling budget allows a further 30 seconds of outward
flight. If cooling is still unconfirmed at that point while the forward view
and Supercruise remain verified, the Action reports the incomplete result and
retains the outward throttle command for supervision.

Two complete probes with an unchanged pre-existing Compass marker and no
`FSD_ESCAPE_VECTOR_REQUIRED` prompt establish the separate
`DIRECT_SUPERCRUISE_CLEAR_HEADING` mode. This is not treated as missing Escape
Vector evidence: it means the ship is not gravity-gated and may enter ordinary
Supercruise. The Action cancels the second probe, uses the declared stellar CV
`recommendedControl` only while throttle remains 0%, and requires the forward
view to become `CLEAR` within eight one-second attitude pulses. It then starts
one fresh Supercruise charge, commands 100%, retains the 75% heat and Status
safety gates, and requires a newer confirmed Supercruise Status transition.
A most-recent known heat reading no higher than the existing 60% charge-start
Gate permits at most eight seconds of UNKNOWN OCR during the direct FSD
countdown; a known 75% reading or Status Over Heating remains immediately
terminal. The grace is measured from that current known sample and cannot be
renewed by UNKNOWN.
Events and terminal output preserve `escapeVectorDetected=false` and the
direct-mode evidence name; this path is never reported as gravity-well Escape
Vector alignment.

A HOLLOW marker is an antipodal rear projection. Its small signed offset is
not treated as a reliable screen-space angle. The Action reuses the proven
topology rule and initially applies a fixed 3000 ms `PITCH_UP` segment on the
ship's faster primary turning axis. Turning uses an interruptible key lease
rather than a one-second finite key cap. That coarse HOLLOW segment may occur
only once per invocation. If a later fresh probe remains HOLLOW, it authorizes
only a 700 ms follow-up segment in the same great-circle direction. This
prevents the repeated three-second overrun observed live after the first turn
had already reduced center obstruction from about 0.86 to 0.02. A SOLID marker
uses its current offset with 3000/1800/700/300 ms segments at greater-than
40/16/8/4 pixel distance bands. A worsening fresh SOLID distance reverses the
prior direction. Up to eight probe/segment cycles are bounded by the local
heat gates. Every segment consumes exactly one snapshot; the next segment
requires a new probe.

A SOLID Compass observation is only a front-hemisphere Gate. While the probe
charge remains active, the Action calls `escape-vector-visible-position`.
`UNKNOWN` means the reticle is still outside or unresolved in the forward OCR
ROI, so the charge is cancelled and one Compass-derived segment is allowed.
Only two consecutive geometrically consistent `DETECTED` observations within
a three-sample window hand control to heat-protected `align-visible-target`
with `positionSource=ESCAPE_VECTOR` and its bounded `ESCAPE_VECTOR_CHARGE` heat
policy. This keeps a single-frame detection tentative without starting the
child after the label has already disappeared. If the child Action's bounded
observations still become UNKNOWN, the parent logs the failure, cancels that
probe, and resumes fresh Compass-owned snapshots. Successful
visible alignment keeps the same
safe Supercruise charge alive for entry; SOLID alone never enters this path.

Once a probe reports a centered SOLID marker, the probe charge is still
cancelled. Formal entry then starts a new Supercruise charge and commands 100%
throttle. The Action discards the prealignment snapshot and requires fresh
charge-owned Compass evidence before accepting alignment or Supercruise
entry. It may make current-charge corrections while that Compass remains
visible, but it never treats a cancelled-probe observation as a completion
Gate.

A repeated near-center SOLID snapshot with less than one reference pixel of
improvement receives one stronger 600 ms recovery segment instead of repeating
an ineffective 300 ms segment. The completed output reports prealignment
probe, turn, flashing-Compass miss, visible-handoff, prealignment elapsed, and
end-to-end elapsed counters so later tests compare workflow cost rather than
isolated OCR inference time.

## Safety and completion

Known heat at or above 70% cancels a prealignment probe; formal charge cancels
at 75% until visible Escape Vector alignment completes. After that handoff, the
game's FSD entry countdown may raise a heat wall that hides the reticle. The
Action therefore stops requiring reticle evidence, tolerates the generic
Status Over Heating flag, and uses a phase-local 160% visual heat ceiling while
waiting for Supercruise. Heat OCR may become UNKNOWN behind that transient heat
wall, so UNKNOWN is logged but does not cancel during the already-aligned,
bounded countdown. Every heat OCR return is followed by a fresh fast Status
read; a confirmed Supercruise transition wins the race before any cancellation.
The cancellation helper repeats that fast check immediately before its toggle
and while waiting for post-command Status. If the game finishes entry during
this narrow race, it emits
`GAME_SUPERCRUISE_ENTRY_WON_CANCELLATION_RACE` and continues with cruise
verification instead of reporting a false heat-gate failure.
Mass Lock and hyperspace-charge flags remain immediate failures. Before the
visible ROI is acquired, three consecutive UNKNOWN heat samples still fail
closed. During visible alignment, a last known heat no higher than 60% permits
at most four seconds of UNKNOWN caused by the active charge animation; the 75%
known ceiling remains unchanged and the grace is not renewed by UNKNOWN. Failure
and cancellation own local STOP-hold, one charge-cancel command, and 0% throttle
compensation.

After Escape Vector ownership has been established, a confirmed Supercruise
Status transition is itself game-level alignment evidence: Elite Dangerous
does not permit this gravity-well transition until the Escape Vector is
aligned. A final four-pixel Compass observation is retained when available,
but is not allowed to turn a successful transition into a false failure while
the charging HUD disappears. The output distinguishes
`LOCAL_CENTERED_COMPASS` from `GAME_SUPERCRUISE_TRANSITION` and preserves the
actual local confirmation count.

In the `NORMAL_SPACE` branch, after Status confirms Supercruise, the Action
maintains the aligned Escape Vector for 30 seconds while checking cruise and
overheat every second. Legacy colour coverage is diagnostic in this branch and
does not describe the `SUPERCRUISE` mechanical path. Completion leaves the ship
in Supercruise at 0% throttle and reports
`restoreHyperspaceDestinationRequired=true`.
