# Bind observations to a character

1. Use the response's `subject` unchanged. Verify the visible name, league,
   class and level in the same signed-in session against the selected profile.
   Do not bind by PID alone. Discard inputs after an account or character
   switch, item movement or uncertain identity.
2. For a materials question, use only relevant and authorized observations
   with the foreground Rule. Follow the actual Action contract and postconditions.
   COPY moves the pointer and overwrites the clipboard. GRID cannot identify
   an item. Obtain the full final invocation JSON including `output` from
   each completed `poe2/inventory-scan` or `poe2/stash-scan` Action.
   Reject progress events, bare cell lists, ITEMS results, full snapshots
   and Currency images. Preserve those sources separately with their own scope.
3. Add an `observation` object to the request. Supply the character capture
   identity and Windows PID. Use `screens` for facts the supervising Harness
   read directly from captures. Each screen entry requires the real capture
   ID, UTC creation time and PID. Optional readings are intelligence,
   strength support usage and limit, or an explicitly identified uncut gem
   with kind, level and location. Preserve the distinction between a measured
   stack size and a single observed presence. Do not paste image bytes.
4. Pass the whole private JSON request on stdin. The combined maximum is
   2 MiB. Do not persist game data in the repository. Merge the following synthetic fields into a
   request that already contains the roster and profile. Replace the empty
   scans array with the original invocation objects when available.

```json
{
  "selector": {"characterRef": "example"},
  "observation": {
    "subject": {"realm": "poe2", "accountBinding": "example-binding", "league": "Example", "characterRef": "example"},
    "processId": 7,
    "identity": {"captureId": "cap_example", "capturedAt": "2026-01-01T00:00:00Z", "processId": 7, "name": "Example", "league": "Example", "level": 8},
    "scans": [],
    "screens": [
      {"captureId": "cap_example", "capturedAt": "2026-01-01T00:00:00Z", "processId": 7, "intelligence": 4},
      {"captureId": "cap_stats", "capturedAt": "2026-01-01T00:00:10Z", "processId": 7, "strengthCapacity": {"used": 1, "limit": 1}},
      {"captureId": "cap_tooltip", "capturedAt": "2026-01-01T00:00:20Z", "processId": 7, "uncut": {"kind": "skill", "level": 1, "location": "stash"}}
    ]
  }
}
```

## Interpret the result

- The supplied fetch time does not establish when the game synchronized. Identity and screen readings are Harness attestations.
  Never accept untrusted files as proof of game state.
- One backpack and one GRID or COPY view per stash layout can be included. Scans preserve
  layout, invocation ID, times, coverage, row, column and reported stacks.
  Stash scan schema 2 stores one time per fresh frame in each sweep. A quad
  has two ordered half-page frames. Archived schema 1 retains per-strip times.
  `null` inventory or an empty stash array means no evidence. COMPLETE applies
  only to that view. Never sum across layouts or count occupied cells as items.
  `GEMS_FIRST_ROW` cannot establish what is in lower groups.
- Observations older than ten minutes at the detail fetch are marked stale.
  A stale identity excludes all local evidence from recommendations. A fresh
  check is still required before any use. Do not substitute a previous report
  after a failed API read or scan.
