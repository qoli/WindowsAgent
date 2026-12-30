# Move items within one personal stash tab

Public linear interruptible stream. Use a fresh matched Rule generation,
foreground PID, Traditional Chinese keyboard UI at 2560×1440, selected
unfiltered pinned NORMAL or QUAD page, unobscured view, released controls,
empty hand and exclusive input and clipboard access. The caller owns
approval, planning, expiry and durable replay prevention. No navigation,
backpack, automatic sort, stack merging or click on occupied destinations.

Pass expectedProcessId, modifier (CTRL or WIN_AS_CTRL), reviewedAt (UTC Z),
confirmation MOVE_WITHIN_STASH, layout, tabIndex, tabCount, occupancy and
steps. Encode all 144 or 576 cells in row-major order with E for proven
empty and O for occupied. The reviewed map never contains unknowns.
On the first sweep only, hover each uncovered raw U under a reviewed O.
Keep the pointer fixed and inspect all possible occupied origins within
the 2 by 4 limit. Require one guarded full rectangle covering the cell,
no overlap or expected vacancy, and one fresh digest. Check planned
sources against any such rectangle and digest. After resolving any raw U, re-park and require the
identical raw page before continuing. These checks do not replace a
fresh identity check at every pickup and placement.
Each of 1–20 steps supplies row, column, toRow, toColumn (one-based top
left), width 1–2, height 1–4 and the exact gear-copy lowercase SHA-256 of
visible content. Identical digests cannot distinguish identical copies.
Move whole items only. For example exchange two single cells A and B
through a proven empty C using A to C, B to A, C to B. Without enough
vacant scratch space do not request a swap.

The complete geometric plan is checked before pointer movement.
All panel checks run parked at the inert footer, including entry when
a previous tooltip may still obscure the title or tab rail. The initial
PID-bound park is the only operation before the first page check.
The closing panel check of the VACANCY sweep pins the page immediately
before the final source hover. Check the guarded rectangle and copy the
exact fingerprint there, then click the same cell without moving away.
Between held previews park, verify the page and aim again at the rounded
reference-click location. The 1500 ms windows start at the final source
footprint read and final placement highlight read respectively. Check
before and after publishing intent. SWAP_EXPIRED reports the step, phase,
stage, evidence age, total elapsed milliseconds and no dispatch for that
specific click. Earlier effects still require reconciliation. Each step
brackets native grid sweeps with fresh page checks. QUAD uses two halves.
Empty hand is a prerequisite corroborated by no highlight at the vacant
target, unchanged occupancy, exact source hover footprint and fresh copy.
There is no direct cursor inventory API. Pickup must remove exactly the
source. Two green footprint checks around another page observation prove
the placement preview. Placement must add exactly the target. Recheck
its origin, dimensions, fresh digest and the entire parked grid. Budget
600 seconds and at most 1500 ms from final local probe start to click.
After a click, only an exact unchanged pre-click grid allows another
fresh read (three total sweeps, 120 ms gaps). Each sweep checks the page
before and after. Compare unchanged cells exactly, including raw U.
Both destination vacancy and cleared source require native E. A raw U
in the newly placed rectangle is provisional until its exact footprint,
fresh digest and identical parked raw grid pass. Any other change,
including a mixed QUAD frame, stops immediately. Events retain the
logical E/O checkpoint. The raw grid is local to the current invocation. No input retries, compensation or cursor cleanup on failure.

Persist action.poe2.stash-swap events by invocation. CHECK, PICK_PENDING,
HELD, PLACE_PENDING and VERIFIED include one-based step, move, tabIndex,
capturedAt, cursor, completed and occupancy at the last committed boundary.
Pending marks cursor UNKNOWN before dispatch. HELD requires the pickup
delta and preview. EMPTY follows verified placement. Only COMPLETED with
result VERIFIED and the expected completed count and occupancy closes
the plan. On cancellation, failure or missing evidence retain the last
verified prefix and treat any subsequent effect as uncertain. Stop, inspect
the hand, page and both locations, and replan from fresh evidence under
new authorization. Never replay a step or infer a safe drop from the log.

With no unresolved cell on entry, do not repeat the initial sweep
before probing the vacant target. Between consecutive moves on one
page the previous final sweep is the reference for the new VACANCY sweep.
Always measure vacancy again before picking up the next item.
