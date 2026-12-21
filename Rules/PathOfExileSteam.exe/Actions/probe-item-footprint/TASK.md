# Reposition within one hovered stash cell

Internal linear, interruptible child of a pinned NORMAL or QUAD stash operation.
The caller owns the verified keyboard page, exclusive input, empty cursor,
centre hover, deadline, cleanup and board checks. Supply one-based origin,
PID, strictly previous frame time and one or two remaining measurements.
Only attempt recovery from NO_HIGHLIGHT or NON_RECTANGULAR. Never override
an origin guard, conflicting rectangle, changed page or infrastructure error.

Move to the lower left then, only on insufficient evidence and budget,
upper right of the same cell. Wait 120 ms and require a newer same-PID
guarded cornerCheck observation after each move. Report each landing and
issue without item contents. Stop at the first verified rectangle.
Restore the centre and settle before returning VERIFIED or UNRESOLVED.
The caller parks on cancellation or failure. No copy, click, tab change,
cross-cell exploration, item classification or transfer authority.

attemptStartMs is the monotonic elapsed offset within this invocation
immediately before the final landing move. Only VERIFIED provides usable
geometry. The caller must include dispatch and centre restoration in any
transfer freshness limit.

Only a detailed read-only stash scan may supply readOnlyScan=true. On zero dimensions with ABOVE_GUARD, LEFT_GUARD or BOTH_GUARDS, emit the observed issue, stop probing, restore centre and return UNRESOLVED with zero area. This never clears a guard. All other callers retain the terminal PROBE_CONFLICT behavior.
