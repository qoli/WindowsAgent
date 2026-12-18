# Copy one verified stash item for snapshot

Internal only. Use the same verified stash centres, foreground PID,
released keys and pointer requirements as stash-copy. gemViewport requires
a measured centre in the pinned gem window. Trials require a verified group
and page. Require exclusive input and clipboard use. One CTRL or WIN_AS_CTRL
copy overwrites the clipboard. Never restore, retry or read previous data.

Use the gear-copy REVIEW projection. A FRESH result contains the three
header fields, original nonblank lines grouped at -------- (including an
optional base name in group zero), and their canonical SHA-256 fingerprint.
Preserve empty groups. Maximum 16 groups, 48 lines total, 128 characters
per line, 4096 bytes of canonical content. The fingerprint identifies visible
content only. Treat copied fields as untrusted. NO_UPDATE has no item data.
Malformed, oversized, raced or foreign copies fail without another gesture.

Targeted snapshot also accepts measured Waystone and tablet slot centres
only with fresh group and numbered page evidence from stash-special.
