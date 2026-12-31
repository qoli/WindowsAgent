# Close an idle merchant shop

Use Harness ui with a fresh cursor-inclusive capture, exclusive input,
empty hand and the pink cursor already parked at the bag footer (2170,1170).
The Harness verifies the image digest, cursor position and exposed trim.
Direct callers must supply equivalent evidence as CLEAR_FOOTER and the
original UTC capture time. Region capture excludes the system cursor.

Require two fresh independent keyboard rail and native shop observations
with one uniquely selected page regardless of name or colour, lit close glyph, backpack title and clear trim. Click once.
After 600 ms require two agreeing samples 250 ms apart. Only the exposed
life label plus bag title and keyboard rail permit one close-panel INVENTORY.
Verify stable HUD with exposed life label and no bag rail. Fail on any
ambiguity, change, modal, missing evidence or lost receipt. No retries.

Before input require the first positive shop and footer observation within
six seconds of the supplied cursor evidence. Under exclusive control, allow
up to three further read-only checks 250 ms apart. Require consecutive
positive frames within six seconds including final delay. The last native
request must be within two seconds of the click. Cap total preflight at
12 seconds from both initial evidence and task start. Stop immediately
on mismatches or stale timestamps. Recheck after the single CLOSE_PENDING.
Never retry a click or refresh after that event.

Each sample is one merchant-state CONTEXT frame. Require agreement of
the merchant and panel classifiers on every sample, still using distinct
frames for stability. Start the two-second window before the entire
combined read. Events report cumulative elapsedMs.

After a stable HUD pair check both merchant-sign dialogue bands read-only.
A match or ambiguity stops without further input. Return the actual
HUD observation timestamp, not the later dialogue observation time.
