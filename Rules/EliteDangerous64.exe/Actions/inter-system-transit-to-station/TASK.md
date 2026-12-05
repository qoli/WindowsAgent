# Docking distance source

The parent passes destinationStation as the docking child's explicit target
name. By default the child reads the forward name and distance together.
Callers can select `dockingDistanceSource=TARGET_LOCK_HUD_OCR` before
departure. The parent also passes the resolved destination System address
from the verified route target or the matching FSDJump on a resume.
The docking child then verifies Status.json's Station, System, and body and
uses the left-hand target-lock distance for its entire invocation.

## Elite Dangerous inter-system transit to station

This interruptible linear Streaming Action owns one visual single-hop journey
from an origin Station, confirmed normal space, or confirmed Supercruise to one
exact Station in one exact destination System. A docked start requires the
Docked flag and plots the exact one-hop route while at the Station. A current
Status.json also supplies the open UI focus. When a parked ship's Status.json
timestamp becomes stale, require two distinct current captures of the complete
cockpit menu before plotting. Each qualifying capture contains `STARPORT
SERVICES`, `AUTO LAUNCH`, and `DISEMBARK` from the existing docked-menu OCR.
Up to six samples are observed, and an incomplete frame leaves the current
capture unconfirmed. An unavailable Status.json or a clear Docked flag fails
at preflight. The stream identifies which evidence confirmed the docked start.
Before it delegates Auto Launch to `leave-station`, it freezes that route
and matches the origin to the most recent Journal Location, Docked, or
FSDJump position. Docked supplies the station's System after earlier flight
events have moved outside the bounded tail. A plot or
validation failure at this stage sends no departure or throttle input.
If a prior attempt left the map open with the exact route already plotted,
the docked workflow closes it and revalidates the route before Auto Launch.
After departure the parent compares the current origin and hop against the
frozen plan. A timestamp-only rewrite with identical contents is accepted.
Following a verified station queue recovery through Solo, the recovered System
must match the frozen origin. When the caller omits the map method, a necessary
Galaxy Map context refresh after that recovery uses the binding-resolved
`GalaxyMapOpen` keyboard control.
It restores and confirms the target against that revalidated route before
starting the jump. After departure, the parent owns every time-sensitive flight step.
`SUPERCRUISE` is an explicit start mode with its own confirmation input and
uses the Supercruise Compass control profile; it is never inferred from a
`NORMAL_SPACE` claim.

Before the jump it delegates complete-name Galaxy Map search, exact suggestion
selection, held `PLOT ROUTE`, and exact one-hop `NavRoute.json` validation to
`plot-route-to-system`. It then calls `restore-single-hop-route-target` and
requires the same route identity plus the exact CURRENT Status.json destination
name and SystemAddress before passing a target lock to the jump child. A
retained route file alone is not a current target lock after returning from the
main menu. The parent does not ask the current-System Navigation list to find
an arbitrary unplotted System.

The optional `mapOpenMethod` applies to both the initial route plot and any map
refresh needed to restore its target. Use `BOUND_CONTROL` when the active
keyboard preset has a verified Galaxy Map binding. `NAVIGATION` uses the
reviewed Navigation panel control. Omitting this input uses the normal plot
and restoration defaults, including the queue recovery behavior above.

It delegates the resulting exact target lock, 0% alignment, binding-resolved
`HyperSuperCombination`, FSD charging, hyperspace transition, first-returning-
cockpit-frame 0% brake, and persistent Supercruise arrival evidence to
`hyperspace-jump-to-system`. The jump child's exact matching `FSDJump` or
bounded cockpit-transition arrival evidence authorizes the Station phase. It
deliberately does not require the hyperspace destination label to remain
visible after arrival: Elite Dangerous may clear that target together with
`NavRoute.json` once the jump completes.

Every ordinary arrival and `ARRIVED_SUPERCRUISE` recovery then performs an
unconditional arrival-star separation before the Station is selected. The
parent calls `clear-hyperspace-occlusion` in its existing-Supercruise mode and
requires the shared mechanical contract: two fresh compatible sphere
directions, a fixed 6400 ms outward turn, a fixed 30000 ms separation flight,
persistent Supercruise, and final commanded throttle 0%. No colour-coverage
`CLEAR`, empty detector frame, or sphere disappearance can skip this segment
or authorize thrust. The Station remains deliberately unlocked until the
segment completes because the outward turn changes the ship attitude.

`ARRIVED_SUPERCRUISE` is the explicit recovery entry after a parent-level
failure in the destination System. It requires the latest retained `FSDJump`
to match `destinationSystem` case-insensitively but otherwise exactly and two
current Supercruise HUD observations,
then resumes at arrival-star separation without plotting or repeating the
jump.

Because a hyperspace exit is already in Supercruise, the Action does not wait
for `ship-speed STOPPED`. It locks the exact destination Station, resumes
`supercruise-assist-to-destination` with `supercruiseConfirmed=true`, and then
calls `dock-at-station`, including its conditional safe-distance advance. The
terminal phase remains `VISUAL_CONFIRMATION_REQUIRED`.

The destination Station must be present in the current visible Navigation
list. A stale System-only filter remains an explicit missing-target failure;
the Action does not blindly manipulate the icon-only filter menu.

Missing or partial Galaxy Map results, a route mismatch, missing Station rows,
missing bindings, ambiguous OCR, unconfirmed charging,
cockpit transition failure, missing Supercruise HUD, a destination-name
mismatch, child failure, or cancellation fails explicitly. Compensation
commands 0% from the start of a confirmed-space invocation or after a docked
invocation completes `leave-station`. The departure child owns compensation
for its flight controls and verifies any Solo queue recovery before completing.
The hyperspace child owns throttle until arrival returns to the parent. This
preserves its stellar clearance compensation while an escape is in progress.
The workflow reads `NavRoute.json`
through the filesystem Action and validates it with `nav-route-plan`. It
never uses network data, prior frames, or a different perception pipeline.
It never retries FSD or substitutes the dedicated Supercruise binding.
