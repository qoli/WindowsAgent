# Evidence pull transport v1

**Landed in WindowsAgent Runtime.** `windows-evidence-pull-v1` reads native
pixels, including the visible Windows cursor, from one active
[Evidence run](evidence-recorder-runtime.md).
A reader chooses the PC sampling rate. It can pull at any lower cadence,
including once per decision. No request means no hashing, compression or
pixel transfer for that reader. Subscribing keeps WGC sampling until detach
or expiry. The [Go reader](../../internal/evidencereader) implements both
mutual TLS directions for [Qwen4 inference](../../runtimes/qwen4-vision/README.md).
Episode execution and dispatch remain separate Harness responsibilities.

## Trust and connection direction

The local Bearer API can use the pull routes immediately. Remote access is
disabled by default. A remote reader sees the entire primary display and
foreground metadata across application changes, including paths, errors and
Rule generations. Give this access only to approved readers. Protect the
profile, client trust roots, server key and reader keys outside the checkout
and Rule store. Use a dedicated reader CA or explicit trusted reader
certificates. An authorized reader with a run ID can raise sampling demand
and occupy a reader slot.

The remote API exposes the four reader and barrier routes below. It has no
run discovery, recording control, history, push, export, input, forwarding
or generic HTTP proxy operation. Pass the exact run ID to the reader through
the trusted owner. Leave the control Bearer on Windows.

The optional `--pull-config` accepts an absolute path to a private JSON
file. The example uses loopback for a local transport test.

```json
{
  "connect": "127.0.0.1:9443",
  "serverCertificateFile": "C:\\Private\\recorder-cert.pem",
  "serverKeyFile": "C:\\Private\\recorder-key.pem",
  "clientCAFile": "C:\\Private\\reader-trust.pem"
}
```

Supply exactly one of `connect` or `listen` and the three absolute PEM paths.
Use a specific IP and nonzero port on loopback, a private LAN, IPv6 ULA or
the shared address range 100.64.0.0/10. Wildcards, hostnames, public addresses,
duplicate fields and unknown fields fail configuration. Both modes require
TLS 1.3 with a verified client certificate. The Harness must verify the
Recorder certificate chain and server identity in either direction.

- **Connect** uses the configured Harness address. The Harness first listens
  on that address. During a recording the owner sends a bodyless,
  Bearer-authenticated `POST /v1/evidence/runs/{runId}/connect` on loopback.
  Windows makes a single TCP connection to the configured destination and
  acts as the TLS and HTTP/2 **server** on that socket. The Harness accepts,
  performs the TLS client handshake with ALPN `h2`, and sends ordinary HTTP
  requests. A Go probe can use `tls.Client` and
  `http2.Transport.NewClientConn`. A 200 response identifies the run and
  protocol after TLS setup. There is a five-second setup budget. Duplicate
  connections return 409, failed setup returns 502. The connection only
  serves that run, permits eight concurrent HTTP/2 streams and closes at
  acquisition stop, deadline, disconnect or 30 seconds of HTTP inactivity.
  Disconnection releases its readers. Reconnection requires a new explicit
  local request. No destination is accepted in a request.
- **Listen** replaces `connect` with `listen` and the PC binding. The
  Recorder opens a separate HTTPS listener at startup with HTTP/1.1
  keep-alive, a 30-second idle timeout and at most 16 sockets. The Harness
  opens the TCP connection. Readers are bound to the verified client
  certificate and may reuse their lease on another connection. A bind error
  fails startup. This option requires an already reachable private endpoint.

There is no automatic direction change. Neither mode modifies Windows
Firewall. The local command `windows-evidence-recorder.exe --check-pull-config
<absolute-path>` validates the profile and loads the credentials without
opening a socket or starting capture. For an authorized installation pass
`-EvidencePullConfig <absolute-path>` to
[the observation installer](../../scripts/install-windows-observation-processes.ps1).
The installer preflights the profile before stopping tasks. Omitting the
option installs the loopback-only configuration.

## Reader lifecycle

Requests have no body. All paths below are relative to
`/v1/evidence/runs/{runId}`. The owner must have started the recording and
observed state `recording`. The run and reader IDs are distinct.

| Request | Result |
| --- | --- |
| `POST /readers?fps=15` | 201 with `protocol`, `runId`, `readerId`, `fps`, `endsAt`, `idleSeconds`, `encoding` and the relative `frame` URL. `Location` identifies the reader. |
| `GET /readers/{readerId}/frame` | 200 with exactly one frame or gap, or 204 if nothing eligible arrived during the selected wait. |
| `GET /barrier` | 200 with `runId` and Windows performance-counter time `after100ns`. |
| `DELETE /readers/{readerId}` | 204 releases just this subscription and wakes pending selection. |

Each reader contributes 1–30 FPS to the existing shared scheduler. Changes
apply at the next whole UTC second. The four-reader limit includes local
push and all pull readers. A reader retains at most one pending observation.
Each pull consumes it once. Slow clients skip intermediate samples. The
recording rate, immutable deadline, history and 1 Hz tap stay independent.
One pull per reader may be in flight, including the write. Idle readers
expire after 30 seconds. The server limits concurrent writes and encodes
to four even during detach and reattach. Writes have a five-second deadline.

### Selecting a frame

The frame GET accepts only the following optional single-valued parameters.
Use canonical decimal integers without signs or leading zeros.

| Parameter | Meaning |
| --- | --- |
| `waitMs` | 0–5000, default 2000. Zero polls immediately. The budget covers selection. |
| `maxAgeMs` | 1–5000, default 1000. Enforced against compositor time at selection and after encoding on the PC. |
| `afterSequence` | Exclusive unsigned 64-bit source cursor, default 0. |
| `after100ns` | Exclusive nonnegative signed 64-bit Windows counter threshold from the same run, default 0. Applies to acquisition start and compositor time. |
| `fresh=1` | Take the clock barrier on Windows at request handling, then select in the same round trip. Mutually exclusive with `after100ns`. |
| `knownSha256` | Lower-case hex SHA-256 of native BGRX bytes the reader already holds. Exact equality allows a metadata-only reply. |

For the next decision, a client can request
`GET /readers/{readerId}/frame?afterSequence=27&waitMs=500`.
After an input receipt, send
`GET /readers/{readerId}/frame?afterSequence=27&fresh=1` **after** receiving
the receipt, or obtain a barrier after the receipt and supply its
`after100ns`. The response header `X-Evidence-After100ns` reports the applied
threshold, including on 204. On a gap or 204 a reader can retain this
threshold with `after100ns` for a subsequent request. A new `fresh=1`
sets a new threshold and can inadvertently skip an eligible observation.

Require the same run, valid foreground binding, and **both** clocks
strictly beyond the barrier. Windows samples `captureStarted100ns` before
waiting for WGC. A wait already in progress may yield a later compositor
timestamp. A new wait can also retrieve an older buffered image. If WGC
reports a timestamp slightly ahead of the Windows counter, selection waits
for the actual counter within the original `waitMs` budget. A zero-wait
poll returns 204 in that case. Neither timestamp is rewritten.

A gap, receipt, later sequence or arrival time alone cannot prove a later
visual state. Account separately for network and
decoding latency. Never compare Mac monotonic time directly with Windows
counter values. A change of `foregroundEpoch` invalidates prior proposals,
including on a return to identical pixels. Revalidate foreground and Rule
before dispatch. The consumer still owns interpretation of the visible effect.

### Wire format

The response has `Content-Type: application/vnd.windowsagent.evidence-pull.v1`,
`Content-Length` and `Cache-Control: no-store`. Read one big-endian uint32
header length (1–262144), that many UTF-8 JSON bytes, then exactly the
declared `bytes` payload. Require end of body. There is no stream end packet.
Reject truncation, trailing data, duplicate keys, identity mismatch, invalid
bounds or bad digest. See [the bounded Go codec](../../internal/evidencepull/wire.go)
and [HTTP tests](../../internal/evidencehttp/pull_test.go).

The header extends the [Evidence packet](evidence-recorder-runtime.md#streaming-and-history)
with `readerId`, `after100ns`, `selected100ns`, `encoded100ns`, `encoding`,
`bytes` and `sha256`. All counter values use Windows 100 ns units.
`replaced` counts overwritten pending observations. `discarded` counts
ineligible observations consumed while waiting. Both default to zero.
These counts describe the returned pull. Consult the manifests for archive coverage.

- A `gap` carries its scheduled UTC slot, stage and error. It has zero
  payload and no pixel digest. It reports a source failure even while
  waiting for a particular cursor.
- A `frame` includes native geometry, `sequence`, `scheduledAt`, `observedAt`,
  `captureStarted100ns`, actual foreground metadata and the complete
  `source` object. Both `captureStarted100ns` and `source.systemRelative100ns`
  must be greater than `after100ns` and at most `selected100ns`. Require
  `selected100ns <= encoded100ns`. The digest covers the original
  `width × height × 4` tightly packed `bgrx32-bottom-up` bytes, including X.
  Dimensions must match the source and fit the 4096 × 2160 pixel budget.
- With `encoding=unchanged` the payload has zero bytes. Verify the length
  and digest of the supplied immutable pixels. Use the new observation's
  metadata. Pixel equality conveys no authority or identity continuity.
- With `encoding=zstd-sub-planes-v1` the payload contains four concatenated
  Zstandard frames, in B, G, R, X order. Decode exactly four planes of
  `width × height` bytes, bounded by the native size. For each plane, rows
  stay bottom-up. Start each row with zero and cumulatively add each
  byte modulo 256 from left to right. Interleave the four results. Check
  the full native SHA-256 before use. The maximum encoded size is the raw
  byte count plus 65536. Every full response is independently decodable.

### Failure handling

API errors use `{"error":{"code":"...","message":"..."}}`. Handle the
code programmatically. Unknown routes and methods can return standard HTTP
errors without this body.

| Status | Contract |
| --- | --- |
| 204 on GET | No eligible observation. Never infer a match or a gap. |
| 400 | Invalid body or parameters. See `EVIDENCE_READER_INVALID`, `EVIDENCE_PULL_INVALID`, `EVIDENCE_STREAM_REQUEST_INVALID` or `EVIDENCE_CONNECT_INVALID`. |
| 401 or TLS failure | `UNAUTHORIZED` for missing authorization. A failed handshake has no HTTP reply. |
| 404 | `EVIDENCE_RUN_NOT_FOUND` or `EVIDENCE_READER_NOT_FOUND`. Expired and differently owned leases both appear missing. |
| 409 | `EVIDENCE_STREAM_INACTIVE`, `EVIDENCE_READER_BUSY`, `EVIDENCE_ALREADY_CONNECTED` or `EVIDENCE_FRAME_STALE` after encoding. |
| 429 | `EVIDENCE_STREAM_BUSY` when the shared reader or in-flight limit is reached. |
| 500 / 502 | `EVIDENCE_STREAM_FAILED` for a stream or clock failure, or `EVIDENCE_CONNECT_FAILED` during outbound setup. |

For HTTP 500 `EVIDENCE_STREAM_FAILED`, match the optional
`X-Evidence-Diagnostic-Id` response header to `diagnosticId` in the recorder's
private `<data-dir>/stream-diagnostics.jsonl`. The recorder writes a
startup record with its PID, rotates at 8 MiB with two archives and also
writes to stderr when available. The
Realtime Action assessment stores this value in `feed.diagnosticId` and
keeps the original error code. The reader ignores missing, duplicate or
malformed IDs and does not copy server error text into the assessment.

The recorder logs the route pattern, run and reader IDs, failure stage,
original error, packet sequence and available 100 ns clock values. Zero
sequence means no numbered frame was available. A gap has no frame
sequence. A normal gap or empty selection does not emit a failure record.
Use the diagnostic ID to identify the failed pull. The last gap stage and
last frame used for inference can both belong to earlier pulls.

Treat a partial response or disconnected socket as delivery failure. Only
the local run status and committed manifests establish recording completion
and coverage. A transport reply cannot certify a successful Action.

## Acceptance

Run the protocol and concurrency tests and the synthetic native encoder
benchmark from the repository root.

```bash
go test -race ./internal/evidencepull ./internal/evidencehttp ./internal/evidencestream ./internal/evidence ./cmd/windows-evidence-recorder
go test -run '^$' -bench=Pull1440p -benchmem -benchtime=30x ./internal/evidencepull
```

The HTTP tests use isolated keys and loopback sockets to exercise both TCP
directions, certificate ownership, separation of control routes, disconnect,
reader limits, expiry, clock ordering and cancellation. The codec tests
check byte equality on native pixels, including the X channel, and reject
malformed or truncated bodies. The benchmark measures encoding and framing
without a network or a GPU. On the Windows test PC the seeded 2560×1440
fixture took 14.42 ms per full reply and 7.92 ms per unchanged reply
over 30 iterations each. The full body occupied 5,858,031 bytes, down
60% from 14,745,600 native bytes. The unchanged body occupied 824 bytes,
including the header and length prefix.

On signed-in Windows, `TestInteractiveEvidenceReaders` in
[`internal/runtimeacceptance`](../../internal/runtimeacceptance/evidence_windows_test.go)
uses the candidate executables and an isolated Rule, journal and model stub.
Supply `-interactive-evidence`, `-interactive-foreground=<current-exe>` and
`-windowsagent-bin=<candidate-directory>` to the test executable.
It checks a 5 FPS recording, a 10 FPS local stream, three fresh native
pulls from a 15 FPS reader, the 1 Hz Reaction source, Visual Log, detach
and early stop. This fixture performs no input or model decisions.

### Cross-machine observations

On 2026-12-29 an isolated signed-in Windows Recorder used `connect` to
reach a temporary Go probe on a Mac. The probe verified TLS 1.3, HTTP/2,
run and reader identity, advancing sequence, foreground, both Windows
timestamps and the SHA-256 of every reconstructed 2560×1440 frame. It
could neither stop the run nor open the local push stream. The `listen`
profile passed loopback mTLS tests. The inbound LAN attempt timed out.
The tests left Windows Firewall unchanged.

The final run verified 160 native frames on a changing, highly compressible
desktop. Times are milliseconds from request to decoded and verified pixels,
excluding the first successful frame in each group and intentional delays
between requests. They include waiting for a sample. Fresh requests retain
the same barrier across gaps. Network delivery and frame age are different
metrics.

| Requested FPS | Request | Frames | Mean body bytes | Median / p95 ms |
| --- | --- | ---: | ---: | ---: |
| 5 | Full | 14 | 82,949 | 201 / 254 |
| 10 | Full | 26 | 83,590 | 100 / 167 |
| 15 | Full | 40 | 80,150 | 63 / 157 |
| 15 | Known digest | 40 | 78,052 | 64 / 150 |
| 15 | Fresh with known digest | 30 | 39,121 | 119 / 159 |
| 15 | Slow reader | 10 | 78,732 | 42 / 70 |

No successive frames matched in the known-digest group. In the fresh
group 15 of 30 frames reused identical pixels. The reader also received
eight explicit WGC frame deadlines. Ten pulls spaced by at least 570 ms
reported 74 replacements. Disconnecting without DELETE removed the final
reader before stop. All 23 recording slots and 23 event slots were covered.

A separate 5–30 FPS run verified 302 frames, including 130 fresh
observations. It completed with 40 recorded frames and 40 events, with
no archive or tap gaps. An earlier desktop sample with more detail yielded
about 3.34 MB per full response. Content, capture availability and link
speed affect results. These short runs provide no sustained frame rate or
model latency guarantee.
