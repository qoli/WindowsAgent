# Select a pinned personal or adjacent guild stash tab

## Guild stash

Explicit stashKind GUILD requires the whole horizontal guild row and title on each observation. Only adjacent arrows or a same-page check are allowed. Never use pinned-list coordinates in guild mode.

## Personal stash

Require a fully visible pinned list and the supplied current row and count.
An already selected row needs no input. Step once with an arrow for adjacent
rows or click the destination label once and park for a longer jump.
Verify a newer selection and unchanged count after 260 ms for an arrow
or 100 ms for a click. Only the same original row, layout and section allow
two more reads at 160 ms intervals. Stop on any other row. Once the requested
row appears, only an UNSUPPORTED destination layout allows up to four further
read-only observations pinned to that destination after 160, 240, 320 and
400 ms. Stop waiting as soon as the layout is known. A remaining
UNSUPPORTED proves selection only. Never scan or infer page contents.

Use the current Steam PID, default 2560×1440 Traditional Chinese UI and
a settled, unobscured view. Require exclusive input, empty cursor, default bindings,
released controls and a safe town or hideout. Stop on cancellation, stale
evidence, PID drift, unexpected state or child failure. Never retry input,
transfer items or use the clipboard. The host releases bounded inputs.

Optional after binds the initial observation to a newer WGC timestamp. Optional expectedLayout binds the starting page type.
