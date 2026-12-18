# Move to a stash slot or park outside the grid

Internal move-screen only. Require the original PID, released buttons and
native cursor readback. Allow layout centres, two fixed hover positions per
ordinary cell or the inert park point below the stash. Offsets from the
native cell origin are (5,30) and (29,5) on QUAD, (10,60) and (59,10)
on NORMAL. Only probe-item-footprint uses these additional positions. Never press a button. The parent owns layout verification.
The default gem bindings remain fixed. Snapshot, locate-gems and paged withdrawal may set
gemViewport for a freshly measured centre on one of the twelve gem
columns with y=284..964. Use this flag for verified hover inspection only. Never park with it.
Only the snapshot uses the 12 × 8 Trials centres on a verified group and page.

Targeted snapshot also accepts measured Waystone and tablet slot centres
only with fresh group and numbered page evidence from stash-special.
