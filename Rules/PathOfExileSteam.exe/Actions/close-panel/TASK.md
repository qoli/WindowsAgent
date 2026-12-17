# Close one verified panel

Require the named panel. Optional after requires newer panel evidence. Close CHARACTER with C or STASH or INVENTORY
with Escape once. For INVENTORY require an independently confirmed standalone
backpack. Both controller and keyboard inventory layouts are supported.
Require a newer unobscured HUD in a known mode.

Use the current Steam PID, default 2560×1440 Traditional Chinese UI and
a settled, unobscured view. Require exclusive input, empty cursor, default bindings,
released controls and a safe town or hideout. Stop on cancellation, stale
evidence, PID drift, unexpected state or child failure. Never retry input,
transfer items or use the clipboard. The host releases bounded inputs.

After the single key, allow two more observations 200 ms apart while the original panel remains in the original mode. Reject stale frames and other transitions.
