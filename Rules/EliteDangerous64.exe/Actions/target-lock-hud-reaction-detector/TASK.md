# Detect a locked target in the Elite Dangerous cockpit

This finite Reaction detector receives four integer reference coordinates.
Its region is the calibrated Compass search area `(634, 723, 826, 915)`
with exclusive right and bottom edges. The input schema rejects other
rectangles before the Action runs.

Read the forward cockpit HUD, then the existing ordinary-flight Compass.
Return the JSON Boolean `true` for a current SOLID or HOLLOW target marker in
verified Compass geometry inside the registered region. An absent cockpit,
absent Compass, or ambiguous or out-of-region marker returns `false`.
Capture, runtime, and protocol errors end the
invocation with an error. The detector observes target presence. The
operator verifies the target name independently during setup.

The first live check arms one finite watch after a new Solo cockpit appears
with an unselected target. Register the calibrated rectangle and request
`elite-dangerous/return-to-main-menu` with empty inputs. Then perform
a deliberate target lock in the quiet normal-space interval after login.
Verify one match, one Streaming Action invocation, and that Action's two
distinct current main-menu captures. A watch without a lock should expire.
