# Detect the current Elite Dangerous interdiction banner

The finite detector reads the registered upper-right information HUD rectangle
`(1235, 151, 1825, 283)` in 1920×1080 reference coordinates. The right and
bottom edges are exclusive. The schema binds all four coordinates to the
deployed crop used by `interdiction-alert-text-regions`.

A match requires a current cockpit HUD and one trusted OCR box containing
the complete `THROTTLE ZERO, SUBMITTING` or `SUBMITTING TO INTERDICTION`
phrase. The box must lie inside the region and span at least 24 reference
pixels along one of its short vertical edges. Measure the quadrilateral
edges to distinguish the large warning from slanted, smaller history text.
The visible prompt establishes submission under interdiction. The source of
the interdiction and the flight outcome require independent evidence.

The source replay has six correctly matched banner samples and smaller
history lines with the same words. Missing or ambiguous current evidence
returns `false`. Observation errors remain invocation failures.

The draft pairs this detector with one bounded report through an explicit
Reaction registration.

```json
{
  "durationSeconds": 30,
  "region": {"x1": 1235, "y1": 151, "x2": 1825, "y2": 283},
  "detector": "elite-dangerous/interdiction-reaction-detector",
  "onMatch": {"actionId": "elite-dangerous/report-interdiction", "inputs": {}}
}
```
