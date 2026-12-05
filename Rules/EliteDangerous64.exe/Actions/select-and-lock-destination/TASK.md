# Select and lock a Navigation destination

This interruptible linear Streaming Action accepts an exact visible Navigation
row name and owns the complete interaction from the forward cockpit view. It
opens the left panel when absent, reads the active four-state tab directly,
cycles with `NEXT_PANEL` until NAVIGATION is observed, locates
the named row through current PP-OCR boxes, moves focus one settled row at a
time, opens its detail card, activates the confirmed focused `LOCK DESTINATION`
tile, and requires two distinct bracket-bearing observations of the named row.
Either bracket is sufficient because PP-OCR may crop one edge of a skewed HUD
text box; each observation reports `BOTH`, `LEADING_ONLY`, or `TRAILING_ONLY`
bracket evidence. A normal focused row has neither bracket and is not accepted.

The compact forward-view HUD can place unrelated orange pixels under more than
one calibrated tab sample and therefore honestly return `UNKNOWN` instead of
`ABSENT`. When Navigation text is also absent, the Action performs at most two
settled `FOCUS_LEFT_PANEL` probes and requires a known four-tab state before it
continues. This is a bounded state probe, not permission to reinterpret
`UNKNOWN` as an absent panel. The probe is reported in stream events and the
Action closes the panel it established on failure.

Within NAVIGATION, an already bracket-bearing named row is direct destination
lock evidence and returns `EXISTING`. This meaning is deliberately local to
NAVIGATION; angle brackets in CONTACTS describe a different ship-target lock.
For an unlocked row, highlight is only keyboard focus: the Action must move the
highlight to the named row before `SELECT` may enter its destination detail.
A confirmed focused `UNLOCK DESTINATION` detail also returns `EXISTING` without
toggling the lock. On every successful `EXISTING` or `ACQUIRED` path, the Action
closes the left panel and requires two current `ABSENT` observations before it
reports completion. `openedPanel` records whether this invocation originally
opened the panel; it does not weaken the successful forward-view postcondition.
When the Action opened the panel, it also registers the close operation as
failure compensation.

The Action reads the destination name and lock brackets from PP-OCR. For a
visible, unlocked target, it then calls `elite-dangerous/navigation-focused-row`
to locate the keyboard highlight independently in a single screen capture.
The captures must agree on foreground process and frame size. The focused-row
capture must be at least as recent as the OCR capture. The Action compares both
ends of the target text centerline with the projected edges of the highlight
band. Both ends must agree that the target is within, above, or below the band.

Each directional input or row selection requires two distinct, temporally
ordered OCR and focus pairs that agree on the name, focused band and relative
position. Each input starts a new confirmation. The Action waits for fresh
evidence within four samples when focus or target identity is `UNKNOWN`. One
missing read may fall between matching current observations. Ambiguous bands,
conflicting geometry and duplicate target names reset confirmation. After
`LOCK DESTINATION`, two current bracket-bearing OCR reads confirm the lock and
can span one missing bracket read. The stream reports capture identities,
geometry, and any bridged sample. `focusObservationElapsedMs` times the
focused-row child call from invocation to return, including its screen capture,
classification, and process overhead. The preceding OCR call is timed
separately by its own provider. Persistent uncertainty, unknown detail
labels, and unexpected panel states produce an explicit terminal result within
the existing budget.

A unique normalized exact-name match remains selectable even when a similarly
named neighboring system lowers the fuzzy runner-up margin; duplicate exact
names remain ambiguous and are rejected.
Exact matches use a linear scan and do not spend edit-distance steps on every
other visible row. Fuzzy similarity is evaluated only when no exact row exists,
so the full eight-input visible-list traversal remains inside the declared
Starlark step budget.
When the requested name contains digits, a fuzzy row must preserve the exact
digit sequence. A different numeric identity is rejected rather than treated
as a tolerable OCR edit, so `23 ARIETIS` cannot authorize movement for
`47 ARIETIS`.
