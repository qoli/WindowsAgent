# Precisely align a visible Elite Dangerous HUD target

This interruptible linear Streaming Action refines a target that is already
visible in the forward HUD. It first calls
`elite-dangerous/supercruise-target-position` to acquire the exact requested
identity and a measured reticle centre while no attitude command is active.
The direct SOLID destination path passes the label bounds and centre hint to
`elite-dangerous/track-visible-target-reticle`. Seeding retains the label
features while the ship is stationary. On subsequent captures, sparse optical
flow estimates motion, current visible ring sectors measure the position,
and matching label strokes corroborate its identity on that frame. An occluded
underline requires closer agreement between flow, the ring and the label.
Only a fresh `MULTI_ARC_TRACKING` measurement can authorize a
Pitch or Yaw pulse on this path. The stream publishes its capture time,
process, radius, arc contrast, label support, and optical-flow evidence.

An isolated tracking miss permits one stationary re-observation from the last
measured hint. Ambiguity or a second miss returns to named acquisition. The
capture must advance in the same foreground process. Track features remain in
the invocation. The `DASHED` and caller-owned confirmed-hint profiles use
`elite-dangerous/supercruise-visible-reticle-position` and revalidate identity
after 32 tracked samples or after loss according to the profile. Completion
requires the tracked marker to remain within 12 reference pixels of the
1920×1080 screen centre for three consecutive destination samples.

Every local reticle observation also retains its exact `targetReason` and a
compact `reticleDiagnostics` snapshot in the stream, including on a terminal
profile-hint miss. The snapshot records the current reference ROI, requested
evidence policy, selection reason, and each plane's rejection reason, accepted
pixel count, structural coverage, circle-fit support, residual, covariance,
and mode count. These fields distinguish an empty search window from a
shape rejection or ambiguous fit without retaining pixels or authorizing any
input. They are null for observations that do not provide local CV evidence.

When an owning `supercruise-assist-to-destination` workflow explicitly enables
`blueZoneGateEnabled`, the Action also samples current `flight-status` inside
the alignment loop every three destination samples (about 2.25 seconds at the
declared cadence). The first sample is taken when alignment starts. If the
strict heat checkpoint remains UNKNOWN for all eight same-provider retries,
the Action takes the next game-status sample before failing that heat Gate.
Two uninterrupted fresh observations must either classify as
`FSD_THROTTLE_UP_REQUIRED` or carry source text whose normalized value is
exactly `MOVETHROTTLETOBLUEZONE`. This is independent positive game evidence
that the selected destination is aligned and may complete this Action. An
UNKNOWN classifier is accepted only with that exact same-frame source text;
any other state/text pair resets the confirmation count. One observation never
completes, no fuzzy or cached prompt is accepted, and no game-status observation
authorizes an attitude or throttle command. Callers that do not explicitly
enable this Gate retain the CV-only contract.

An owning workflow that has independently confirmed the exact selected target
and has just completed identity-bound Compass alignment may set
`centerHintConfirmed=true`. In that explicit mode the first observation uses
the caller-owned profile ROI as a bounded local-CV hint instead of repeating
the slow label-to-ring acquisition. The hint never authorizes input: a fresh
`supercruise-visible-reticle-position` `DETECTED` result is still required
before any Pitch or Yaw pulse. Direct callers default to false, tracking loss
in the default mode still returns to exact identity acquisition, and Escape
Vector mode rejects the flag. In confirmed-centre mode a tracking miss retains
only the last fresh local hint for bounded stationary re-observation after a
fresh local track has been established. A special one-attempt relocation route
exists only for the initial confirmed centre hint. A caller setting
`centerHintConfirmed=true` must also declare the exact layout context through
`confirmedHintProfile`; `NONE` is rejected. `HYPERSPACE_CHARGE` owns the initial
hint `(800,345)`, based on post-Compass live A/B evidence that detected the
reticle at `(807,345)` while `(960,540)` was `UNKNOWN`.
`SUPERCRUISE_ASSIST` independently owns initial hint `(930,450)`. The Action
starts directly with exactly one call to the same
`supercruise-visible-reticle-position` classifier at the caller-selected
profile hint; it does not first probe `(960,540)`. The profile observation is
candidate-only even when `DETECTED` and therefore cannot authorize control.
Non-confirmed callers must use `NONE`; the child never infers a profile from
the target name or prompt.

After any detector result establishes a true reticle centre, the
`SUPERCRUISE_ASSIST` profile routes the next `LOCAL_140` crop with a fixed
`(-30,-12)` hint bias. Live A/B evidence showed exact-centre hint `(963,449)`
rejecting a dense Assist crop, and later post-pulse hint `(927,446)` rejecting
while the motion-adjusted `(930,454)` detected the same ring. The
bias applies only to the crop origin: the stored target, the 12-pixel
relocalization consistency Gate, centre completion, and `choose_command` all
continue to use the detector's unbiased true centre and offsets.
`HYPERSPACE_CHARGE` and `NONE` remain unbiased. Bounds are checked against the
actual biased hint sent to the local Action, and stream events publish that
`trackingHintX/Y` separately from the true `referenceX/Y`.

The profile observation never establishes identity and never authorizes an
attitude, throttle, Blue-zone, heat, or FSD decision. A detected profile
candidate only supplies the hint for the next fresh `LOCAL_140` tracking frame.
That frame must also detect a centre within 12 pixels of the relocation
candidate before the ordinary controller may resume. Profile-hint `UNKNOWN`, an
untrackable candidate, next-frame `UNKNOWN`, or a geometrically contradictory
next frame fails explicitly. The event stream exposes
`RETICLE_RELOCALIZATION`, its single attempt, and every triggered, candidate,
validated, miss, or contradicted transition together with the caller profile
and actual hint coordinates. No grid search, wider ROI, fuzzy
identity, different capture, or second relocation attempt is permitted.
Destination identity acquisition and 140×140 local observations request the
`HUD_OVERLAY_AWARE` evidence policy. Adaptive orange remains primary; only
when both adaptive planes reject a current frame may a valid strict-RGB
three-quarter ring be selected. Live Obama Reach evidence showed the selected
body and orbit overlay filling every adaptive angular bin while strict RGB
still isolated the SOLID focus ring at `0.830` shape confidence. The selected
plane and policy remain current-frame provenance and neither can rescue missing
target identity or invalid label-to-ring layout.

This is deliberately separate from `align-station-target`. Compass alignment
handles rear-hemisphere and large-angle navigation; visible-target alignment
handles the tighter on-screen Gate needed by FSD and similar forward-target
workflows. The Action does not select a target or engage FSD. By default it
commands 0% throttle before turning. Unknown acquisition or tracking evidence
is tolerated for at most seven consecutive frames because live Pitch/Yaw motion
can temporarily blur the OCR label or reticle; no control input is sent from an
`UNKNOWN` frame, and the eighth consecutive miss fails explicitly. Exact deadline failures and
the specifically identified transient persistent-WGC region-capture failure
each receive at most five skipped observations. WGC retry events retain the
original error code and text and remain infrastructure errors; they are never
converted to target `UNKNOWN`, never authorize steering, and never select a
different capture backend. A sixth such failure is terminal. Other observation
failures remain explicit.

`positionSource=DESTINATION` preserves the selected-destination OCR path.
`positionSource=ESCAPE_VECTOR` instead calls the dedicated
`escape-vector-visible-position` Gate. The latter must actually detect the
two-line blue reticle label; a SOLID Compass marker alone never selects it.

After exact destination identity acquisition, current-frame local tracking
accepts either the reviewed `SOLID` or `DASHED` three-quarter selected-target
reticle presentation. A `DASHED` ring is valid position evidence for a plotted
hyperspace destination; it does not bypass identity, heat, stable-centre,
stellar-obstruction, or caller-owned FSD Gates. `UNKNOWN` still authorizes no
steering.

The Action never searches for an absent target. An UNKNOWN target frame emits
no attitude command, and eight consecutive misses fail explicitly. The owning
workflow must first use Compass or another domain Action to bring the selected
target into the reviewed OCR bands. This keeps rear-hemisphere and large-angle
navigation out of the visible-target fine-alignment loop and prevents an OCR
miss from authorizing blind steering.

The Escape Vector profile is time-sensitive: it samples at 350 ms cadence,
uses 500/300/160 ms correction pulses above 40/20/12 pixels, and accepts two
consecutive within-12-pixel frames. The ordinary destination profile retains
its 750 ms cadence and three confirmations. A newly acquired destination uses
a 120 ms initial correction outside the fine band. Live Evidence measured a
300 ms Pitch pulse moving the reticle 50–53 reference pixels, outside the local
tracker's 28-pixel candidate span. With an unbiased local tracking hint, a
consecutive fresh frame can measure the displacement from the previous pulse.
If the target still needs correction along that same axis and has more than
40 reference pixels of error, the Action can use 160 ms, or 200 ms above
120 pixels of error. It scales the previous measured displacement by the
squared duration ratio and includes the two-pixel centre-jitter margin. A
longer pulse requires projected travel within the 28-pixel local search span.
Each pulse is judged using a fresh reticle frame. Missing progress, an axis
change, reacquired identity, or any interruption resets the pulse estimate.
The events record observed and projected reticle travel for each longer pulse.
The bounded command budget is 160 pulses within 192 total samples. The sample
budget includes the required periodic identity revalidation, heat checkpoints,
and final passive centre confirmations instead of terminating a
still-converging controller at the former 120-sample boundary. Live
normal-space Obama Reach evidence
showed a correctly identified SOLID focus frame continuously converging from
about 405 to 69 reference pixels while exhausting the former 80-pulse budget;
the larger bound preserves the reviewed micro-pulse gain and all current-frame,
heat, cancellation, and failure-compensation Gates instead of increasing pulse
amplitude. The profile retains the proven 80 ms pulse inside 20 pixels. Live v9
evidence needed eleven 80 ms pulses to
traverse roughly 36 to 13 pixels; the split raises only that inefficient
mid-fine band while preserving the near-centre gain.
Near-centre destination Yaw uses 120 ms while Pitch remains at 80 ms. Live
left/right tests showed 80 ms Yaw repeatedly moving only 0–2 reference pixels
and requiring eleven commands to close a 26-pixel error; the already exercised
120 ms Yaw moved about 3.6 pixels per sample in the adjacent band. Escape
Vector gains remain unchanged.
After at least one destination sample has entered the 12-pixel Gate, at most
two 12–14 pixel samples during the same centering attempt are treated as
boundary-jitter observations without sending input. A sample back within the
Gate does not reset this allowance. The stable counter is reset on each
outside sample, so completion still requires three consecutive current samples
at or below 12 pixels. A third outside sample resumes ordinary feedback
control. Any control command or UNKNOWN target invalidates the prior Gate entry.
Live vertical evidence showed
two centred samples followed by 13.27 and 12.32 pixel OCR estimates; one-sample
tolerance issued an unnecessary 80 ms Pitch pulse on the second estimate.

`DESTINATION` mode obtains a bounded visual `ship-heat` checkpoint before the
first target observation and refreshes it every eight target samples. This keeps a
continuously detected same-frame reticle track alive through a full coarse-to-
fine correction when a cockpit pillar temporarily hides the label; a lost
reticle still invalidates the track immediately and forces identity reacquisition.
Known
heat at or above 75% requires a second confirming sample; UNKNOWN or one false
high sample cannot authorize the checkpoint. Intermediate target events report
heat as unobserved (`null`), not as cached current evidence. This avoids rapid
alternation between the constrained w480 worker and the destination
text-regions worker: live Windows evidence reproduced native `0xC0000005`
Agent exits under that alternation, while 44 consecutive text-regions
observations remained stable.
The heat dependency accepts only an explicit raw `%` reading as KNOWN and
preserves missing or low-confidence percent syntax as `UNKNOWN`; a conflicting
digits-only candidate cannot authorize the Gate. The destination checkpoint
uses up to eight same-provider samples with 250 ms between UNKNOWN results to
recover from bounded post-turn HUD inertia without changing ROI, model, or
evidence source. Live Evidence showed five UNKNOWN results exhausted within
0.94 seconds immediately after a 600 ms Yaw input, while the unchanged HUD
then produced ten consecutive explicit `23%` results. The stream includes the
classifier's `heatReason` so future UNKNOWN windows can be attributed without
weakening the Gate. No attitude input is sent until one sample is explicitly
KNOWN and below the heat threshold.

`heatPolicy=RECENT_SAFE_PROJECTION` is an explicitly selected destination-only
failure model for heading alignment. It retains the same raw-percent OCR,
provider, and 75% threshold. Before allowing estimated heat it requires two
KNOWN readings from distinct captures at least one second apart. It retains
the largest positive observed rise rate from the invocation. While OCR reports
UNKNOWN, its upper estimate is the last KNOWN percentage plus two percentage
points of measurement allowance, plus elapsed seconds multiplied by the larger
of 2 percentage points/second and the observed rise rate plus 1 point/second.
These are declared engineering allowances, not a measured physical maximum
heating rate. Projection expires twenty seconds after the last KNOWN reading
and must remain strictly below 75%. New KNOWN readings update the model. Any
KNOWN high reading invalidates it until two new safe readings establish a trend;
a single high reading cannot be rescued by an old projection.

An accepted estimate leaves heatState UNKNOWN and heatPercent null. Events and
terminal output expose the model inputs, age, rate allowance, upper estimate,
and whether projection was used. Its age starts before the OCR invocation, so
OCR latency does not extend its lifetime. Repeated capture timestamps cannot
refresh the model. The estimate is checked every target cycle and again after
perception before any pulse or completion, including the intended pulse duration. An expired or unsafe estimate
requires fresh OCR before further control; the existing bounded checkpoint
fails if fresh evidence cannot restore it. A target captured before a slow
heat refresh is discarded and must be observed again. Missing baselines, Action or
infrastructure failures, and Escape Vector charging cannot use this policy.
It does not start FSD or authorize throttle. Supercruise Assist explicitly
selects this policy; STRICT remains the default for other callers and
hyperspace preparation. Two game blue-zone prompts cannot bypass an invalid
heat model under this policy.

`ESCAPE_VECTOR` mode still calls visual `ship-heat` every alignment cycle
because active FSD charge changes heat quickly and its target position comes
from CV rather than the text-regions worker. Known heat at or above 75% fails
after two confirmations; three consecutive UNKNOWN heat observations also
fail. Events carry the current `heatState` and `heatPercent`. A charging parent
must register FSD-cancel and 0%-throttle failure compensation before invoking
this Action, so a heat failure closes the charge instead of merely stopping
OCR.

`heatPolicy=ESCAPE_VECTOR_CHARGE` is a narrow exception available only with
`positionSource=ESCAPE_VECTOR`. FSD charge animation can temporarily hide the
heat digits even while the blue Escape Vector remains measurable. After a
known reading no higher than 60%, this policy tolerates UNKNOWN heat for at
most four seconds and emits `HEAT_UNKNOWN_ESCAPE_CHARGE_GRACE`; known heat at
75% still fails immediately. The grace expires without renewal and does not
apply to destination alignment.
