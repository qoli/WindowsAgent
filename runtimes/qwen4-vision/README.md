# Qwen4 inference on the Harness

[Realtime Action](../../docs/design/realtime-action.md) Phase 2 runs a
trusted local [Go process](../../cmd/qwen4-runtime) with two resident
workers on an Apple M2 Ultra. It exposes inference over stdin and stdout.
It cannot dispatch input, grant permission, infer a successful action from
a receipt, or start or stop a Windows recording. The
[Go episode runner](../../cmd/realtime-action/README.md) embeds the same
inference library and owns its separate input adapter. The experimental
[Python episode runner](../../tools/realtime_action/streaming/README.md)
is separate. Python is unnecessary for native inference.

## Build

Use arm64 macOS, Go, CMake 3.22 or later, a C++20 compiler and the
Metal-enabled MLX 0.33.0 C++ package. Set `MLX_DIR` to the directory
containing `MLXConfig.cmake`. Keep its shared library and Metal library
installed. Build from the repository root.

```sh
cmake -S runtimes/qwen4-vision -B .build/qwen4 \
  -DCMAKE_BUILD_TYPE=Release -DMLX_DIR="$MLX_DIR"
cmake --build .build/qwen4
ctest --test-dir .build/qwen4 --output-on-failure
go build -o .build/qwen4/qwen4-runtime ./cmd/qwen4-runtime
```

For portable CPU pixel tests alone use a separate build directory and
`-DQWEN4_PIXELS_ONLY=ON`. The tests compare bottom-up BGRX conversion,
Lanczos-3 rounding and merged patch order against fixed reference checksums.

## Select artifacts

Use absolute paths to private artifacts outside the checkout. No model,
tokenizer, engine, profile or credential is downloaded by these commands.

- `QWEN4_TEST_MODEL` points to the Qwen4-35B-A3B-oQ4e-mtp checkpoint.
  The worker retains only the 333 BF16 `vision_tower` tensors. The Go
  tokenizer checks the Qwen4 byte ranks, control IDs, split expression
  and matching Strata vocabulary. No checkpoint-supplied code runs.
- `QWEN4_TEST_VISION` points to the built `qwen4-vision` executable.
- `QWEN4_TEST_PROFILE` points to a trusted Strata `qwen4exp_q4_lite`
  Metal profile. The adapter starts a **new stdio child** with that
  profile's executable, directory, pack, native GGUFs, PLE, expert profile,
  context length and Strata environment. Supported candidates are
  `qwen4-35b-a3b-ud-iq4_xs`, `qwen4-35b-a3b-gsq-rco-q4_k_s` and
  [`qwen4-35b-a3b-ud-q6_k_xl`](../qwen4-strata/README.md#build-the-ud-q6_k_xl-variant-on-m2-ultra).
  Use a separate launch for each variant. The profile must specify FP16,
  Metal KQP, MTP on and its explicit `qwen4_mtp_spec` window. This value
  overrides the profile's generic `--spec` argument. The adapter sets
  `--short-read 0`, `--spec-min-p 0.5`, vision and three prompt slots.
  The standalone JSON API uses zero conversation slots. Realtime Action
  allows two parked conversations within a combined 1024 MiB budget so
  image and decision checkpoints can survive alternating requests.
  It checks the worker's engine version (0.1.89-metal), device, MTP and
  context at startup. It never connects to a chat service or edits a profile.
- `--width` and `--height` default to 960 and 544. Both must be positive
  multiples of 32 with at most 2,048 image tokens. Geometry is fixed for
  one process. Native frames are bounded by the Evidence source pixel limit.

Set `REPLAY_DIR` to a private directory of opaque PNG or JPEG fixtures.
Validate metadata without launching either worker, opening a reader or
performing inference.

```sh
export QWEN4_TEST_VISION="$PWD/.build/qwen4/qwen4-vision"
.build/qwen4/qwen4-runtime --model "$QWEN4_TEST_MODEL" \
  --vision "$QWEN4_TEST_VISION" --strata-profile "$QWEN4_TEST_PROFILE" \
  --replay-root "$REPLAY_DIR" --check
```

Remove `--check` for inference when the accelerator is available.
`--startup-timeout` defaults to two minutes. Keep stdout and stderr private.
They may include prompts' answers, foreground paths, artifact paths and
worker diagnostics. `configurationSha256` fingerprints configuration,
tokenizer metadata and executables. It does not attest the weight bytes.
A `checked` event describes a plan. Only `ready` reports running workers.

## Evidence mode

Replace `--replay-root` with `--pull-config "$PRIVATE_READER_PROFILE"`.
This is a client profile, distinct from the Recorder's
[server configuration](../../docs/design/evidence-pull-transport.md).
Provide exactly five fields. Example for a loopback fixture follows.

```json
{
  "accept": "127.0.0.1:9443",
  "serverName": "127.0.0.1",
  "clientCertificateFile": "/private/fixture/reader.pem",
  "clientKeyFile": "/private/fixture/reader-key.pem",
  "serverCAFile": "/private/fixture/recorder-ca.pem"
}
```

Use a specific private, shared-address-space or loopback IP and port.
`serverName` must match the Recorder certificate even in reverse mode.
Both directions require mutual TLS 1.3. Redirects are never followed.

| Harness field | Recorder field | Connection |
| --- | --- | --- |
| `accept` | `connect` | The Harness listens once. After `listening` the authorized Windows owner invokes the existing local run connect operation. Windows acts as TLS and HTTP/2 server. |
| `dial` | `listen` | The Harness opens HTTPS to the configured Recorder listener over HTTP/1.1. |

The recording owner supplies an active run ID. The Harness never obtains
its control token. Reader demand lasts until detach, expiry, disconnect in
reverse mode or run end. Use `detach` before a long pause. No automatic
reattach or direction change occurs.

## Streaming from Go

For a continuous input stream, attach one Evidence reader and call
`Native.OpenStream` with a positive long poll in `StreamOptions.Pull`
and a binding validator. `StreamOptions.ReuseIdentical` defaults to false.
Keep the parent context live through verification. The stream borrows the
reader. Close the stream, reader and native pair in that order. Use one
decision owner. A native pair accepts either this session or local IPC.

- `Begin` pins the newest verified sample beyond the cursor. Repeated
  `Ask` calls use that sample. `Latest` inspects a newer guard without
  disturbing the active visual prefix. There is one replaceable waiting
  slot. The episode owner uses `Snapshot` to subscribe to changes, cancel
  obsolete work and rebind before subsequent requests.
- A binding or display change revokes the pin. The validator checks
  every observed transition before publication, including an intermediate
  application the model never reads. Rebind on an authorized change.
  A failed validation or transport ends the feed.
- Use `Refresh` for a fresh preflight guard while preserving the decision
  pin. A foreground change still invalidates both.
- Call `Barrier` after a confirmed operation, a wait or a veto. The feed discards any
  in-flight pre-receipt frame, requests a new Windows clock threshold
  and keeps it across empty replies and gaps. Never infer action success
  from a receipt or a changed image digest.
- `Verify` drains the bounded active pull, then obtains a fresh frame on
  the same reader for one isolated verdict. Negative or inconclusive proof permits a fresh decision.

Reader FPS is requested capture demand. Actual frame publication depends
on capture and transport. Use the feed counters, frame sequences, local
pull durations and conservative age bounds to measure those separately.
Do not drive continuous ingestion by sending repeated IPC `observe`
commands, which intentionally supersede an outstanding question.

## Local protocol

Each record is one UTF-8 JSON line shorter than 64 KiB. Wait for the
`ready` event with `protocol` equal to `windowsagent-qwen4-v1`, the expected
`mode` and `runtime` identity. Send positive, strictly increasing `id` values
up to 2^53−1. Ordinary requests return `event="result"` and the same `id`.
A response with `error` is unsuccessful. A `fatal` worker error ends the
session. `listening` is an intermediate event for reverse `attach`.
Use one outstanding operation apart from explicit cancellation, replacement
or close. Wait for the result before constructing a dependent request.

| Operation | Fields | Behavior |
| --- | --- | --- |
| `attach` | `runId`, `fps` (1–30) | Open one Evidence lease. The reply includes reader ID, expiry and idle limit. |
| `observe` | Evidence options or replay `file` | Invalidate the old handle and bind one new observation. Encoding waits for the first question. |
| `ask` | `frame`, `prompt`, `limit` (1–256 tokens) | Query the current handle. The runtime returns the model's own text. |
| `verify` | `frame`, `condition`, plus Evidence wait/age options or replay `file` | Consume the decision handle. Acquire a fresh picture and ask only about the visible condition. Return `YES`, `NO` or `UNKNOWN`. |
| `drop` | `frame` | Invalidate the named frame. |
| `cancel` | `target` | Cancel that request ID. The acknowledgement and the target's terminal record are separate. |
| `detach` | none | Invalidate the frame, DELETE the lease and close the connection. |
| `close` | none | Cancel outstanding work, release the lease and terminate both children. Wait for process exit. |

`attach`, `detach`, `observe`, `ask` and `verify` accept `timeoutMs` up to
120,000 ms, default 30,000. A later `observe` supersedes an active `observe`
or `ask`. Only the newest waiting observation survives. Other overlapping
work gets `QWEN4_BUSY`. A cancelled inference loses its handle. The runtime
drains the in-flight record, sends `STOP` for a language request and kills
an unresponsive owned child after two seconds. EOF abandons outstanding
work. A caller must never dispatch a late response after requesting a
replacement, cancellation or shutdown.

Offline example, substituting the actual returned handle in each request.

```json
{"id":1,"op":"observe","file":"screen.png"}
{"id":2,"op":"ask","frame":"HANDLE","prompt":"Read the visible number. Reply with digits only.","limit":16}
{"id":3,"op":"verify","frame":"HANDLE","file":"proof.png","condition":"The display reads exactly 64."}
{"id":4,"op":"close"}
```

Replay accepts basenames only. It never supplies Windows provenance or
proves that an input was executed. Live observation options are `waitMs`
(0–5000, default 2000), `maxAgeMs` (1–5000, default 500) and `fresh`
(default false). Send `fresh=true` **after** a confirmed input receipt.
`verify` sets a fresh barrier itself. On `EVIDENCE_NO_FRAME` or
`EVIDENCE_GAP`, continue with `observe` without `fresh` or repeat the
same `verify` with the same basis. The reader retains the applied Windows
clock threshold. Sequence, acquisition start and WGC time are checked
independently. An unchanged response reuses bytes only. The reply retains
the new observation's full source, foreground epoch, Rule binding and clocks.
A foreground change invalidates outstanding proposals even on return to
the original pixels. An authorized transition needs a new observation and
the episode owner's explicit scope and binding checks.

## Native worker contracts

Go Realtime defaults to the Strata profile’s own GPU reader. The Harness
converts bottom-up BGRX to RGB, scales to the configured grid with Catmull-Rom
and streams P6 pixels through a private FIFO beside the feature pipe. Each
`ENC` returns SVE1 on stdout followed by a matching OK line. The pipes
are removed at shutdown. The following Q4V1 contract applies to the standalone
runtime and [opt-in custom vision](../../cmd/realtime-action/README.md#local-vision-selection).


`Q4V1` is a private little-endian stream on a local, anonymous Unix
socket pair inherited as the vision child's stdin and stdout. It has
no network address, pathname or listening socket. The worker reads
whole blocks of pixels, reuses its input allocation and flushes each
reply. EOF is clean only between records. The worker announces its grid,
BF16 and output width. Each request is `Q4V1`, two 32-bit dimensions and
packed bottom-up BGRX. Each reply is one `SVE1` record with count, grid
columns, grid rows and width 2048 followed by row-major float32 features.
For each new image the parent sends the `GENI` request for the pinned
frame before starting MLX. Strata waits for the complete `SVE1` record
on a private FIFO. No image or embedding file is created on the Evidence
path. When cancelled, the owner still finishes the pending record and
drains Strata. Torn features terminate the pair. A stalled drain kills
both owned workers after two seconds.

The standalone Go runtime and Realtime Action default to `reasoningEffort=off`.
The prompt ends with `<think></think>` and generation starts with the answer.
Realtime Action can select `low` per profile or tool. The prompt then ends
with `<think>`. The first generated control token must be `</think>`.
Only the tokens after that boundary can become answer text or token scores.
The output limit counts both parts. Unexpected control tokens inside the
response invalidate it.
GENI defaults to temperature 1.0, top_p 0.95, top_k 20, min_p 0, disabled
penalties and a fresh seed per request. The [Realtime Action profile](../../cmd/realtime-action/README.md#sampling-and-diagnostics)
can override sampling at launch. The runtime identity and native input
trace report the selected parameters.
Only complete answers can reach the action parser.

Realtime Action starts each turn with a four-image Stability request.
The Go stream sends four ordered vision blocks and matching SVE1 records
in a single GENI request with `ckpt=0`. At 960×544 this consumes 2,040
image tokens. Only the last image stays resident for the later stages.

User text cannot introduce special tokens. At 960×544 the 510 image
tokens end inside a 528-token shared prefix for Observe and Locate.
Each observation gets a new handle. JSON-lines requests and default Go
streams use a new image key too. Only the Go stream can opt into exact
reuse across observations. A nonzero image hit must match that exact
boundary on a warm frame. Decide uses the same visual features with a
different token order. Its checkpoint ends after the task and retained
history, before the current observation and image. Nonzero text hits must
match an earlier checkpoint length and token digest. A miss costs a full
prefill. Reused tokens still count against the context limit.
Truncated output is withheld. Verification requests
use new keys, disable checkpoint creation and must resume from zero.
The runtime never converts a verdict to episode acceptance by itself.

## Validation

```sh
go test -race ./internal/qwen4 ./internal/evidencereader ./internal/evidencehttp
```

The fixture tests use child processes and the Recorder's real HTTP mux with
synthetic clocks and pixels. With the three artifact variables set the
tokenizer comparison runs too. The following additional test explicitly
loads the model, opens a loopback reverse TLS connection, checks top/bottom
color orientation and same-frame reuse, then checks a positive and a
negative independent verdict.

```sh
QWEN4_NATIVE_ACCEPTANCE=1 go test -count=1 -timeout=4m -v \
  -run '^TestNativeQwen4Evidence$' ./internal/evidencehttp
```

Record first-question, same-frame and proof latencies separately.
`observeMs`, `visionMs`, `firstTokenMs`, `languageMs` and `elapsedMs`
use local monotonic time. On a new encode the first-token and language
timers start when the features are ready. `elapsedMs` includes the entire
request. `prefillMs` and `decodeMs` come from the engine.
Keep Windows QPC measurements on the Windows time base. Report replay
localization separately from closed-loop success and time to verified
completion, including any model-selected recovery.

### Opt-in native replay

With the same artifact variables, check clean EOF and rejection of torn
headers, invalid geometry and incomplete pixels on the real worker.
For the optional localization regression, supply the private 18-target
fixture directory as `QWEN4_LOCALIZATION_DIR`. Its `cases.json` contains
an array of objects with `file` (image basename), `sha256` (file digest),
`target` (description) and `box` (left, top, right, bottom in original
pixels). Neither the boxes nor prior answers enter the model. Keep logs
and screenshots outside the checkout.

```sh
QWEN4_NATIVE_ACCEPTANCE=1 go test -count=1 -timeout=8m -v \
  -run '^TestNativeQwen4(Framing|Localization)$' ./internal/qwen4
```

On the M2 Ultra, the UD-IQ4_XS / MTP4 profile at 960×544 localized
34 of 36 targets on both transports. The 18 targets on eight archived
screens were repeated twice, after a warm-up. The strict scorer accepts
only an integer pair at scale 0–999 and uses the original inclusive
boxes. Both misses were the same bracketed answer. A later
[replay with the episode parser](../qwen4-strata/README.md#replacing-a-game-screenshot)
also placed that answer outside the target box. The local median from
file read through completed reply went from 1,183 to 854 ms,
including a change from 541 to 212 ms for pixel transfer, preprocessing,
vision encoding and feature return. This was a sequential, same-host
comparison without capture, network, dispatch or verification.

### Vision and language overlap

Run the same private replay with two feature buffers. Each trial asks
about a prepared current frame and encodes the next frame. The experiment
rotates schedule order, uses a new language key on every call, compares
answers and checks the full SVE1 digest before swapping buffers. A token
count can trigger the experiment. No partial answer reaches an operator.

```sh
QWEN4_NATIVE_ACCEPTANCE=1 go test -count=1 -timeout=8m -v \
  -run '^TestNativeQwen4Overlap$' ./internal/qwen4
```

M2 Ultra, same profile, 36 matched triples after warm-up. Times in ms
include worker transfers. The current image is already encoded. The joint
measurement ends when both the current answer and next features are ready.

| Start next vision pass | Current answer p50 / p95 | Both ready p50 / p95 | Strict hits |
| --- | --- | --- | --- |
| After the answer | 581 / 592 | 795 / 804 | 34/36 |
| At language start | 723 / 736 | 723 / 736 | 34/36 |
| At first token | 681 / 727 | 758 / 763 | 34/36 |

All three schedules gave identical answers and features. Both overlapping
schedules delayed the current answer on all 36 trials. The joint savings
assume the next frame is already available and will be used. In a live
episode a binding change or a receipt can make all that work unusable.
The decision stream therefore keeps capture and transport asynchronous
and gives the current inference priority over speculative GPU work.

### Submitting the current frame

On this Strata build the idle loop checks memory pressure every 100 ms.
One trigger is a rise in wired memory of more than 1 GB above its low
point during the wait. In the original order, Strata sometimes released
and restored its 19.9 GB model mapping while MLX was encoding. Even
resumes reporting zero SSD reads cost time. Sending the current request
before encoding moves this wait to the feature pipe. The engine, memory
policy, model, vision grid and operation order are unchanged.

Eight runs of `TestNativeQwen4Episode/YES` alternated the two orders in
ABBA BAAB order with fresh workers, the same panel replay and exact image
reuse disabled. Each run required two successful simulated receipts,
the same final state and a fresh `YES`. All eight passed.

| When the current request was submitted | Releases across four runs | Median episode with startup |
| --- | --- | --- |
| After encoding | 10 | 9.41 s |
| Before encoding | 0 | 7.88 s |

These are replay measurements. An unrelated workload or a long gap
between requests can still cause a release. The effect on localization
depended on whether a release happened during the timed trials. One
36-trial run with three releases had a 1,437 ms p95. Another without them
had a p95 of 895 ms. The early submission run measured 887 ms at p95 with
no releases. The answers were identical across all three runs.

### Conversation acceptance

`TestNativeQwen4Conversation` requires `QWEN4_CONVERSATION_DIR` with the
private 2560×1440 isolated panel replay. Supply the unchanged two-part
`guide.txt`, `preflight-1.png` (blue START), `preflight-2.png` (orange
NEXT) and `proof.png` (green PASS). The expected operations and hit boxes stay outside the prompts.
Test assertions check the central rectangle after localization.

```sh
QWEN4_NATIVE_ACCEPTANCE=1 go test -count=1 -timeout=8m -v \
  -run '^TestNativeQwen4(Evidence|Conversation|Episode)$' ./internal/evidencehttp
```

The real workers run against the recorder mux over reverse mutual TLS
with synthetic capture ticks and receipts. An immediate update requires
two model-selected operations followed by a new observation and DONE.
Each turn checks the visible word and the frame shared by Observe, Decide
and any Locate request. A one-turn delay
after each input requires the model to wait both times. A persistent
unchanged panel must lead to handoff. These fixtures issue no real input.

`TestNativeQwen4Episode` runs the full Go loop, including the direct pointer
controller with an isolated synthetic driver. For the same terminal screen,
the matching condition must produce `DONE` and the mismatched condition
must produce `HANDOFF`. A stop during cursor preflight must issue no clicks and release the
reader. A read-only run across `WAIT` must record the exact source of the
second frame's prefix and read the screen again. These tests do not touch
the Windows desktop.

**Recovery replay.** Set `QWEN4_RECOVERY_DIR` to a private directory of
768×576 calculator frames (`read-01.png` through `read-09.png` and a separate
`proof.png`), the original `guide.txt` and `targets.json`. The last file
holds four arrays of native left, top, right, bottom coordinates with
exclusive right and bottom edges. These are assertions after localization.

```sh
QWEN4_NATIVE_ACCEPTANCE=1 go test -count=1 -timeout=3m -v \
  -run '^TestNativeQwen4Recovery$' ./internal/evidencehttp
```

The fixed guide permits removing a mismatched digit. In this recording a
request for 9 is followed by 7. After checking the delayed display, Qwen4
selected Backspace, 9 and 7 and verified 97 on a new frame. The fixture
supplies the archived sequence with synthetic input acknowledgements.
It tests the model's reaction to a wrong result. It cannot establish
what caused the original wrong digit or prove a live recovery.

The keyboard-only Go episode reuses frames 1, 3, 5, 7 and 9 from that
archive, omitting the delayed duplicate frames. Run it in an exclusive
inference window with the same private model and recovery paths.

```sh
QWEN4_NATIVE_ACCEPTANCE=1 go test -count=1 -timeout=3m -v \
  -run '^TestNativeQwen4KeyboardRecovery$' ./internal/evidencehttp
```

The first two guide drafts produced the correct reading of 7, followed by
a repeated proposal for 9. The repeat limit blocked the second press.
The revised guide makes the append direction and required first digit
explicit. Without changing the limit, Qwen4 selected 9, Backspace, 9, 7
and `DONE` in three consecutive replays. A new observation returned
`YES` each time. The test checks typed proposals after execution. Its
simulated driver advances the recording independently of the key chosen.
See the [signed-in mixed trial](../../cmd/realtime-action/README.md#keyboard-and-mixed-input)
for the observed Windows events.

### Prefix reuse and interruption

See the [isolated Metal worker](../qwen4-strata/README.md) to rebuild the
control and measure cancellation through the replacement screen's answer.

Use `QWEN4_LOCALIZATION_DIR` and `QWEN4_CONVERSATION_DIR`. Run the tests
sequentially on an otherwise idle accelerator. These tests use the same
M2 Ultra, UD-IQ4_XS, MTP4 and 960×544 profile as the overlap comparison.

```sh
QWEN4_NATIVE_ACCEPTANCE=1 go test -count=1 -timeout=10m -v \
  -run '^TestNativeQwen4(Identical|Incremental|Interrupt)$' ./internal/qwen4
```

**Exact images.** The stream keeps at most one successful image's features
and key. It requires a higher sequence number, the same run and reader,
unchanged foreground epoch, executable, process, path, Rule binding,
display, pixel format and the same SHA-256 over all native pixels.
The first `Ask` records `reusedImageSequence` when it uses those features.
Each answer is generated again. A failed or interrupted inference removes
the reuse candidate. Guards do not change the image checkpoint. An A → B
→ A sequence of distinct model inputs requires three encodes.

On 36 paired localization trials, every answer matched byte for byte.
Both paths scored 34/36 under the strict format and hit tests. A sample
run gave the following wall times from `Ask` to the completed answer,
with decoded input already in memory. Each pair follows an untimed seed
question. Order alternates, and an epoch change forces the cold path.

| New observation | Vision tokens represented | Prefix resumed | p50 / p95 |
| --- | --- | --- | --- |
| Fresh encode | 510 | 0 | 790 / 801 ms |
| Exact match | 510 | 528 | 194 / 209 ms |

These timings exclude image loading, capture, transport and dispatch.
They do not predict the hit rate on moving images. Even a tiny animation
can change the digest. No crops, similarity threshold or lower-resolution
tokens enter this path.

**Incremental prefill.** With zero conversation slots on Strata
0.1.89-metal a common image and text
prefix could resume 630 tokens. Switching to another image key resumed
zero, as did switching back. `ckpt=0` alone still allowed a 528-token
resume with the same key. This is why proof requires a distinct key and
checks the returned token count.

The offline `GENI` test also appended one full `SVE1` record per step,
cycling START, NEXT and PASS for seven frames. The growing checkpoint
resumed 528 through 3,093 tokens. The two history schedules produced the
same words, including the same incorrect START on frame five. Times cover
the language request, FIFO transfer and reply after assembling the inputs.
They exclude the first frame and vision encoding.

| Input | Correct current word | Language p50 |
| --- | --- | --- |
| Extend previous history | 6/7 | 604 ms |
| Recompute the same history | 6/7 | 1,507 ms |
| Current screen alone | 7/7 | 524 ms |

After Stability, the live path keeps bounded text history and presents
only the current image. The seven-frame comparison demonstrates one failure case. It
cannot estimate general accuracy.

**Interruption on the original worker.** Six trials per point requested `STOP` and drained the
terminal `DONE … cancel` record before asking about a different image.
All 30 requests withheld the partial answer. All 30 successors read NEXT.
The time below starts at local cancellation. A token already in flight
can arrive during the drain.

| Cancellation requested | Drain p50 / maximum |
| --- | --- |
| 10 ms after request start, during MLX | 569 / 571 ms |
| 30 ms after request start | 337 / 338 ms |
| 250 ms after request start | 117 / 118 ms |
| On first observed token | 1.1 / 1.1 ms |
| On fourth observed token | 1.1 / 1.2 ms |

Only the first case includes MLX. The other four start with prepared
features. All three early cancellations completed without producing a
token. The runtime revokes the proposal immediately but must allow the
current chunk of prefill to drain. No partial output can initiate an
operation.

To compare chunk sizes, run `TestNativeQwen4Interrupt` and
`TestNativeQwen4Localization` with separate copies of the private
profile, changing only `env.STRATA_METAL_PROMPT_CHUNK`. The localization
column includes replay file loading. All three runs returned identical
answers and scored 34/36.

| Prefill chunk | Drain p50 at 30 ms | Drain p50 at 250 ms | Localization p50 / p95 |
| --- | --- | --- | --- |
| 4,096 | 337 ms | 117 ms | 855 / 887 ms |
| 256 | 195 ms | 206 ms | 1,003 / 1,032 ms |
| 128 | 129 ms | 69 ms | 1,184 / 1,210 ms |

Cancellation can arrive on either side of a chunk boundary. Smaller
chunks slowed uninterrupted inference. The runner leaves this setting
to the selected profile. The reference profile retains 4,096.

The optional [interruptible Metal worker](../qwen4-strata/README.md#interruptible-prefill)
keeps that row limit and the full image. It checks for `STOP` between
groups of transformer layers. The linked measurements distinguish the
time to stop the old request from the time to answer about its replacement.
