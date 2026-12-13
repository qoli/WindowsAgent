# Event Stream Runtime

## Status

**Partially landed.**

The repository now contains a strict append-only journal, authenticated local
append/replay/time-range/live-stream HTTP surface, `windows-event-stream.exe`, and an
interactive-user Scheduled Task installation path. The journal rotates JSONL
segments and checkpoints its disk index. Module lifecycle remains deferred.

## Responsibility

The event stream is the shared durable timeline for independent Game runtimes,
Action invocations, Visual Log, and high-level model readers. It assigns event
identity, commit time, and a contiguous global sequence. It does not interpret,
merge, summarize, or replace producer-owned event semantics.

Streaming Action invocations now use the journal as their callback channel.
The Agent commits `action.started` before returning the watch URL, correlates
all records by invocation ID, owns terminal events, and exposes a filtered
NDJSON endpoint that closes at the terminal event. Finite Actions do not write
callback records.

The [Reaction Action runtime](reaction-action.md) uses this journal for match
and handoff evidence.

The process listens only on an explicit loopback IP and requires one canonical
bearer token from an absolute token file for append and replay. `/healthz` is
the only unauthenticated endpoint.

## Current contract

`POST /v1/events` accepts one strict `AppendRequest`. The journal rejects
unknown fields, duplicate JSON keys, invalid identifiers, inconsistent
foreground evidence, non-UTC observation time, invalid payload JSON, and
oversized records. Foreground-bound producers must provide an executable and
positive revision. A host capability that does not require a foreground window
may instead record `available: false` with no executable or revision. The
journal assigns `schemaVersion`, `sequence`, `eventId`, and `committedAt`.

An append may supply `expectedPreviousSequence` with `correlationId`.
The journal checks the latest sequence for that stream and correlation
under the write lock. Zero requires a new correlation. A stale writer
receives HTTP 409 `event_correlation_conflict` without consuming a sequence.
Update Event Stream before or together with the Agent and its event consumers.
The Agent requires the authenticated index endpoints at startup.

`GET /v1/events?after=<sequence>&limit=<count>` returns ordered events plus the
next cursor and current last sequence. A cursor ahead of the journal is an
explicit HTTP 409 conflict. Import and tail replay reject malformed,
non-newline-terminated, oversized, unknown-field and non-contiguous records.
No automatic repair or truncation takes place.

An optional canonical `stream=<name>` selector filters the replay response.
`nextCursor` still advances across every scanned journal record, including
unmatched streams, so a stream-specific consumer can reach the current tail
without transferring unrelated event bodies. Omitting `stream` preserves the
unfiltered replay contract. Per-stream sequence indexes let filtered replay and time
range queries skip unrelated streams.

`GET /v1/events/stream?after=<sequence>` replays any committed events after the
cursor and then waits for newly committed records as NDJSON. It does not emit
invented heartbeat or summary events.

`GET /v1/events/range?from=<UTC>&to=<UTC>&stream=<name>&after=<cursor>&limit=<count>`
returns events whose producer `observedAt` is in the half-open interval
`[from,to)`. The stream selector is required. Results retain global sequence
order and cursor pagination. Timestamps filter the result without changing
the durable cursor. `complete=false` means the caller must continue from `nextCursor`.

Each successful append is flushed and synchronized before it is acknowledged.
A write or sync failure poisons the writer instance so later operations cannot
pretend the journal remains authoritative.

## Segments, checkpoints and retention

`events.jsonl` remains the first segment. Later files use
`events-<20-digit-first-sequence>.jsonl`. The writer rotates after 1,024 records
(`--segment-events`) or before an append would exceed 16 MiB. Existing large
journals are imported in place. Subsequent records use a new segment when
the imported file already exceeds either bound.

`journal-v1.bolt` is a derived bbolt index with a single writer lock. A
transaction records offsets, SHA-256 checksums, per-stream positions, the
latest sequence for each correlation, open Action IDs and terminal record
locations. It checkpoints every 256 records, at rotation and on clean close.
A restart validates the segment list and checkpoints, then reads the unindexed
suffix. Each record read verifies its checksum and schema. If the index is
absent, the writer rebuilds it from the ordered segments. A missing indexed
segment, malformed record or damaged index fails explicitly. Preserve the
entire directory during backup or migration. An older single-file writer
must never reopen a segmented directory.

Authenticated `GET /v1/events/actions?pendingAfter=<id>` pages through pending
IDs in ascending order, beginning with an empty value.
`GET /v1/events/actions?id=<id>` returns the start and latest event or JSON
`null` for an unknown ID. `GET /v1/events/cursor` returns the current tail
and optionally checks `after`. The default replay window is unlimited. A
positive `--replay-window-events` restricts replay to that many recent records.
Choose a window covering all live consumers' startup and reconnect ranges.
Replay, range, live stream and Action watch requests with older cursors
receive HTTP 410 `event_cursor_expired` before streaming. History lookup,
conditional writes and recovery remain independent of this window.

Segments and the disk index grow with traffic. This version never deletes
evidence. The replay window limits cursor validity only.

## Windows acceptance

`internal/runtimeacceptance` kills a test writer after the next segment has
received three durable but uncheckpointed records. A second restart checks
that the terminal receipt and stale-writer fence survive. The opt-in desktop
test also interrupts a streaming Action and verifies one recovery failure
against its watch, status and on-disk records after two restarts.

## Deferred

- Game session creation and closure records;
- module credentials issued by the Windows Agent control plane.
