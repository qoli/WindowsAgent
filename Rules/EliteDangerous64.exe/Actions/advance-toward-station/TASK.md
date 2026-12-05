# Advance toward Station

Advance under one bounded positive Elite Dangerous throttle preset until the
currently displayed Station target-lock HUD distance reaches the caller's stop
distance. Direct range evidence comes from `elite-dangerous/request-docking-range`.
The Action manages the approach to the caller's stop distance. It does not
observe obstacles or control the ship's attitude.

Before applying throttle, require two mutually continuous Station HUD distance
observations. The caller must already own the intended Station target lock and
must provide a settled forward cockpit view. If the baseline is unavailable,
apply no throttle.

Both HUD modes use the bounded speed estimate below. A unit or scale
discontinuity never becomes a target candidate, even if another equally
misread value follows it. Two trusted samples moving away, timeout,
infrastructure failure, or cancellation stop the ship. Only measured
range and stopped-speed evidence can complete an approach.

Each distance event retains the classifier state, display text, unit,
confidence, and capture time. Diagnostic raw text is limited to eight fragments
of 128 characters to fit the event budget; it is never used to repair a value.
Child infrastructure errors retain their code and are terminal, including
during baseline acquisition.

Optional targetName explicitly selects the named forward HUD source for every
baseline, movement, and confirmation sample. Omission retains the lower-left
HUD source. The selection is immutable for the invocation and appears in the
events and terminal output. No failed named observation changes the source.

## Approach with a speed estimate

Before applying or resuming throttle, read `Status.json` for mode flags that
would contradict a normal-space approach with Flight Assist engaged. The game
can retain the same status timestamp when its mode is unchanged. Report its
freshness and use the HUD captures for the projection clock. The initial
baseline seeks two distinct, mutually continuous metre or kilometre readings,
with up to ten observations in the named view or five in the lower-left view.
OCR misses between the pair are allowed while the first reading is at most
five seconds old at the end of the second observation. Throttle stays at its
preflight setting until the pair is confirmed.
Estimate closing speed in metres per second from the last two accepted
distances and their monotonic observation start times. Keep the last measured
distance and its timestamp as the anchor. A missing, stale, or implausible
distance does not refresh it. A new reading has to fit within 100 m of display
rounding plus the speed allowance times its age, capped by the existing
1000 m continuity limit.

An unreadable or implausible OCR frame can keep the existing throttle command
only after rechecking the flight flags and while the projected lower distance
remains beyond the stop point. Compute that lower distance from the anchor
using the larger of the 500 m/s design floor and twice the largest observed
closing speed, with 100 m for HUD rounding and 1.5 seconds of extra time for
the next check and brake command. The age plus that allowance must fit inside
5 seconds. These are controller allowances for a short normal-space
approach without boost, not a measured acceleration or ship speed limit.
Events retain both the estimated distance and this conservative lower value.
The estimate is never an accepted measurement or a docking admission.
For the lower-left HUD, preserving throttle through a miss or resuming after
a brake also requires the same named, system-addressed Status.json Destination
as before movement. Status.json supplies target identity and flight mode.
All distance samples continue to come from the selected HUD source.

When projection loses headroom or expires, or a valid reading reaches the
stop point, command 0%. While coasting, keep sampling the same HUD source.
If two fresh compatible readings are outside the stop point and the observed
closing speed leaves room for another observation, resume the original
throttle. Waiting for actual zero speed before that resume made a single
brief interruption into a ten-second pause in live flight.

Named docking can enable `allowStoppedCompassRecovery`. If the same named
range has gone unverified for five seconds and three current speed samples
confirm STOPPED, correct the view with the docking Compass profile. Aim left
of the right-hand altitude scale and return to the neutral vertical center.
The correction discards the two-reading baseline. A new pair of consistent
measurements is required before any throttle resumes. Further corrections
require at least 100 m of separately measured progress from the last
correction. The recovery-enabled duration can be up to 120 seconds to
include the stationary correction.

For arrival, require two fresh in-range HUD distances and three distinct
STOPPED speed observations. A missing frame can delay those counts. Observed
motion clears the stopped count. The final samples must confirm both
conditions. The caller's single `maxDurationMs` includes movement, braking,
correction where enabled, and confirmation. Timeout and cancellation preserve
the 0% compensation.
