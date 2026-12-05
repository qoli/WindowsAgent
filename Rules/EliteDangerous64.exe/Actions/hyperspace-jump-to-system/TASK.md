# Elite Dangerous hyperspace jump to one System

This interruptible linear Streaming Action owns exactly one hyperspace
jump to an exact System. With `targetLockConfirmed=false` it verifies or
acquires the named Navigation target. With `targetLockConfirmed=true` it uses
the caller's explicit evidence boundary and does not reopen Navigation. It first
requires the current stellar `safeToCharge` Gate and completes any necessary
stellar-angle clearance. If the view is `CLEAR` but a sample fails the strict
Gate, command 0% and reobserve before selecting the clearance maneuver. Two distinct
`safeToCharge` captures within four rechecks, including the final capture, pass
the initial Gate. A contradictory blocking or partial view takes the existing
clearance path immediately. When the latest view remains unsafe after the
rechecks, the existing clearance path applies. If only the last view is safe,
the Action stops before choosing a maneuver. The stream reports each sample
and the number of qualifying captures. In normal space it then checks the selected target
with `supercruise-target-position` using `HUD_OVERLAY_AWARE`. When the current
observation confirms both the selected identity and a reticle, the workflow
hands off to `align-visible-target`, which commands 0% before steering and
independently reacquires the target. All other normal-space observations, and
Supercruise starts, use the `HYPERSPACE_CHARGE` Compass purpose at 0%
(four-pixel entry and three consecutive SOLID observations within the
six-pixel verification band) to bring the target into view. `entryEvidence`
reports what authorized the handoff. The required `align-visible-target`
child owns exact reticle centering before any FSD input. A current `DASHED` three-quarter
destination reticle is acceptable under exact identity and stable-centre
evidence; hyperspace does not require the presentation to become `SOLID`. It
uses the visible child's ordinary exact-name identity acquisition after the
Compass handoff. Compass direction does not establish a screen-space hint:
normal-space failure evidence showed a stable `(-4,+10)` Compass contact with
no reticle in the former fixed `(800,345)` search window. The child must now
locate the requested name and a geometrically compatible reticle before a
fresh local tracking frame can authorize steering. Missing identity or shape
evidence still fails before FSD; no alternative fixed window is tried. It
immediately rechecks substantial stellar coverage after choosing the entry
evidence and before visible-target fine alignment, so
a destination behind the arrival star is cleared before its reticle becomes
washed out. It then fine-aligns, rechecks substantial stellar coverage again,
and requires three fresh numeric heat
observations at or below 60%. Only after all of those Gates pass may it send FSD
input. The ordinary stellar Gate deliberately runs before target alignment. A
post-alignment recheck ignores only small orange-ratio contamination from the
centered destination reticle; a `BLOCKING` result, at least 0.08 total stellar
coverage, or at least 0.10 central coverage forces another bounded stellar
escape and complete realignment. The Action then records the latest allowlisted navigation Journal timestamp and invokes only the binding-resolved
`HyperSuperCombination`, and requires FSD charging. A newer `FSDJump` matching
the target name case-insensitively but otherwise exactly, plus the optional
SystemAddress, is the primary arrival Gate. This accepts an all-caps HUD name
against the Journal's canonical title casing without fuzzy identity matching.
Two stable cockpit-HUD-absent samples remain a visual transition path when the
Journal evidence is unavailable.

During the FSD countdown and cockpit transition, `hyperspace-state` may lose a
WGC region read while the game replaces its render surface. The owning workflow
skips at most five explicitly identified persistent-WGC region capture errors
across that transition and emits each skipped sample. A skipped frame does not
count as charging, cockpit absence, or cockpit return. A sixth such error, or
any non-WGC child failure, remains fatal and retains the registered 0% throttle
compensation. This bounded retry never substitutes an old frame or another
state source.

If neither visual charging nor a newer matching Journal `StartJump` appears
within approximately five seconds, the owning Action reissues the same resolved
FSD control exactly once. A Journal `StartJump` suppresses that retry and can
also trigger the required 100% throttle, preventing a blind second keypress
from cancelling an already accepted charge.

`PARTIAL` or `BLOCKING` stellar evidence before FSD delegates to
`clear-hyperspace-occlusion` with the jump Action's explicit start mode before
either alignment child is allowed to run. From
normal space that child enters dedicated Supercruise and completes a bounded
tangential escape. Its completed result confirms Supercruise. The jump Action
uses that mode for subsequent alignment and any remaining clearance attempt.
From an existing Supercruise arrival the clearance child turns at 0% until
the stellar view is stably `CLEAR`. The parent then runs the
strict Compass and visible-target Gates. At most two such escapes are allowed;
FSD input is never sent through a currently obstructed target line.

Compass and stellar evidence never substitute for visible-target completion.
An UNKNOWN or ambiguous visible target, deadline, WGC, schema, runtime, or any other child
failure is terminal before FSD control. If the game nevertheless returns
`ALIGNMENT_REQUIRED` after charge begins, the Action cancels that charge and
fails explicitly; it does not perform attitude correction under active charge.

On a matching `FSDJump`, or on the first returning cockpit-HUD sample in the
visual path, the Action immediately commands 0% throttle. Two persistent
Supercruise HUD samples are then required before completion. This arrival brake
is deliberately owned by the fast workflow rather than a higher-model callback.

`NORMAL_SPACE` and `SUPERCRUISE` are explicit start modes with matching caller
confirmations. A Supercruise start uses the Supercruise Compass control profile.
An alignment-required prompt after charging commands 0%, cancels the active
charge, and fails explicitly. It never tries to steer while charging.

The Action does not read `NavRoute.json`, choose a later route hop, select a
Station, approach a Station, or dock. Missing target rows, ambiguous visual
evidence, missing bindings, unconfirmed charging, arrival transition failure,
child failure, cancellation, or missing Supercruise arrival evidence fails
explicitly. This Action installs 0% compensation for its own flight stages.
During stellar clearance, the child owns throttle and compensation, including
retaining outward flight on a verified Escape Vector if the cooling window
ends while overheating persists. The jump Action resumes throttle ownership
after the child completes. It permits one evidence-gated retry of FSD control.
