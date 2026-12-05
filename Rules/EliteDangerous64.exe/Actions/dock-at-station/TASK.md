# Named primary distance observation

With no explicit distanceSource, targetName selects the named forward HUD
distance source and is passed unchanged to the safe-advance child. An
unnamed invocation uses the left-hand source. Before a named call, the caller uses
`select-and-lock-destination` to establish the exact Station in NAVIGATION
during the current session. After returning to Solo, repeat that selection and
confirm the Compass is visible. The CONTACTS tab is used later for the docking
request.
Three range samples in the last five attempts that are unreadable,
discontinuous, or show a competing detached upper range trigger a stationary
Compass correction. An isolated successful read can occur between failures
in a view with overlapping HUD text. After the first sign of interference,
the Action completes the five-sample window before applying forward throttle.
For a Compass correction, it checks normal-space flight flags,
commands 0%, and reads two distinct STOPPED frames before using the Compass
`DOCKING_APPROACH` profile. This handles partial cockpit occlusion when the
ordinary alignment radius would accept a marker below center. The same
threshold after the first correction allows a second stationary correction
aimed six pixels above and six pixels left
of Compass center. This moves the Station away from the cockpit edge and
the altitude scale beside its distance text. Each correction discards the
earlier range trend. Ten consecutive unreadable named distances end the
wait explicitly. Only a fresh
named-distance trend can authorize forward throttle or a docking request.

The safe-advance child uses the bounded speed estimate, measured
reacquisition while coasting, and stopped arrival described in
`advance-toward-station`. The named mode also enables stationary Compass
correction. Before requesting docking,
this Action starts a fresh trend and
requires its own measured range confirmations. The terminal result records
targetName and distanceSource.

A caller can choose the left-hand target-lock distance explicitly with
`distanceSource=TARGET_LOCK_HUD_OCR`, the exact `targetName` and
`targetSystemAddress`. Use this for a preverified Station lock when the
forward label crosses busy geometry. The distance source is fixed for the
whole invocation, including any safe advance. The Action requires
`Status.json` to identify the Station, System, and positive body ID in normal
space. It checks that identity before reading range, before an advance,
after range admission, and before submitting each docking request. The
Status.json lock verifies identity independently of the measured range.

## Elite Dangerous dock at station

This interruptible linear streaming Action owns the complete low-latency
docking workflow. It first closes the left panel and waits for the canonical
forward view, then treats each finite `request-docking-range` result as a
candidate in a temporal distance trend. Two readings no more than `1000m`
apart establish a track; a larger one-frame jump is rejected as an OCR outlier
and cannot admit the workflow. Two mutually continuous readings on the new
scale deliberately rebase the track. Admission needs at least three trusted
trend samples and the last two accepted samples must both be `ALLOWED`.
`UNKNOWN` remains a streamed waiting state and cannot authorize forward
throttle. Three trusted `DENIED` samples conditionally invoke `advance-toward-station` once at
75% throttle, with a 7000m stop target and a 120-second hard limit for movement
and confirmation. During a loaded Type-9 approach, the measured progress was
approximately 40 m/s near 10 km, too slow to reach 7 km in 30 seconds. The child
Action owns throttle-zero compensation. After it completes at 0%, this Action
discards the pre-movement trend and independently rebuilds the range Gate.
When the initial trusted samples are already `ALLOWED`, the child is never
invoked. The admitted distance is recorded once and is never sampled again
after admission.

The Action opens CONTACTS, scans at most sixteen current targets for a confirmed
`REQUEST DOCKING` row, focuses it, sends `SELECT`, and requires two consecutive
`CANCEL DOCKING` observations. A field-observed dropped SELECT can return the
focus to the Station row while Request Docking remains available. In that
specific retryable state the Action re-establishes Request Docking focus and
retries, for at most three focused submissions. It never resubmits after
`CANCEL DOCKING` is observed. A high-confidence
`DOCKING REQUEST DENIED.` notification first produces a
`REQUEST_DENIAL_PENDING` event and never causes another `SELECT`. Two current
`CANCEL DOCKING` observations override that transient notification and continue
the workflow. Two current Request Docking observations after the notification,
or exhaustion without `CANCEL DOCKING`, produce the terminal `REQUEST_DENIED`
event; failure cleanup closes the left panel. The notification is reported as
a generic game-side rejection and is never promoted into an inferred cause.
The Action then closes the panel, commands
throttle zero, and monitors `flight-status` plus Landing Gear while the game's
Docking Computer flies the ship. `WAITING_IN_QUEUE`,
`SLOW_DOWN_FOR_AUTO_DOCK`, and `AUTO_DOCK` are all valid docking-lifecycle
states. Queue or slowdown prompts do not count as disappearance of game-side
docking control; only `UNKNOWN` can advance the terminal prompt-absence Gate
after `AUTO_DOCK` was confirmed.

Completion requires that `AUTO_DOCK` was first observed twice, subsequently
became absent for five consecutive samples, and Landing Gear was `ON` for two
consecutive samples. The terminal domain phase is
`VISUAL_CONFIRMATION_REQUIRED`; it never claims the ship is docked. Missing,
ambiguous, contradictory, or unexpected evidence fails explicitly. The Action
does not reuse prior observations, infer missing values, or switch to another
sensing pipeline.

Monitoring child calls use `action.try_call`. A failed observation is emitted
as `OBSERVATION_ERROR` and does not count as disappearance of the Auto Dock
prompt or as an unknown Landing Gear sample. Three consecutive failed samples
terminate explicitly; the Action never switches capture or state providers.
