# Qwen4 Metal worker for Realtime Action

The [Go Harness](../../cmd/realtime-action/README.md) launches its own
Strata process for one episode. This build isolates Metal experiments from
the installed inference service. It uses Python only at build time. The
result runs directly alongside the [MLX worker](../qwen4-vision/README.md).

## Build the unmodified control

Use a trusted local Strata 0.2.37 source export with the M2 Ultra changes,
its matching 0.1.89-metal bundle with SHA256SUMS, a Metal FP16 MTP4
profile, Metal-cpp 26, CMake 3.24 or newer, Ninja and Python 3.10 or newer.
`STRATA_SRC` contains `engine/`, `terminal/data/` and `terminal/ref/`.
The public repository contains no model, private profile or bundled engine.
The source checks in [build.py](build.py) identify the tested M2 revision.
For [Strata #10821](https://github.com/Niko1221/Strata/issues/10821),
the builder stages the pinned M2 `qsa.metal` from source so `qsa_score_t`
reads pooled keys as FP16. The worker resolves kernels beside its executable
without inheriting `STRATA_METAL_KERNELS`. Check `qsaKernelSha256` in
`build.json` against `metal/kernels/qsa.metal` in `SHA256SUMS`. The
engine version alone cannot distinguish this backport from stock 0.1.89.

From the repository root, choose a new private directory outside any
checkout for `CONTROL` and a fresh scratch directory for the build.

```sh
python3 runtimes/qwen4-strata/test_build.py
python3 runtimes/qwen4-strata/build.py \
  --source "$STRATA_SRC" --metal-cpp "$METAL_CPP" --profile "$BASE_PROFILE" \
  --work .scratch/realtime-action/pp-control --output "$CONTROL"
(cd "$CONTROL" && shasum -a 256 -c SHA256SUMS)
```

The builder copies sources before compilation. It verifies the installed
bundle and copies the Metal resources and licenses. The new stdio profile
points at the private executable and references the existing tokenizer,
GGUFs and MTP artifacts in place. Keep the entire output private. There is
no install step, service restart, or change to the profile used by chat.

## Interruptible prefill

Use the same inputs as the control and a new private `REALTIME` directory.
Two layers per submission is the tested setting for this M2 Ultra. The
builder applies [the patch](prefill.patch) only to its own source copy.

```sh
mkdir -p .scratch/realtime-action
c++ -std=c++20 -O2 -Wall -Wextra -Werror runtimes/qwen4-strata/test_prefill.cpp \
  -o .scratch/realtime-action/test-prefill
.scratch/realtime-action/test-prefill
go test ./internal/qwen4 -run '^TestPrefillNegotiation$'
python3 runtimes/qwen4-strata/build.py \
  --source "$STRATA_SRC" --metal-cpp "$METAL_CPP" --profile "$BASE_PROFILE" \
  --work .scratch/realtime-action/pp-two --output "$REALTIME" --pp-layers 2
(cd "$REALTIME" && shasum -a 256 -c SHA256SUMS)
export QWEN4_TEST_PROFILE="$REALTIME/profile.json"
```

Pass that file to `--strata-profile` in either Go entry point. The profile
sets `env.STRATA_METAL_PP_LAYERS` to a decimal string from 1 through 40.
The runtime reports `prefillLayers` and requires a matching `pp_layers=N`
on Strata's `READY` line. A missing, duplicate or mismatched capability
fails startup. Omit `--pp-layers` to build the original worker. To switch
back, select its profile at the next launch.

The worker keeps the prompt row limit, all 510 image tokens and the order
of the 40 transformer layers. The [group scheduler](wa_prefill.hpp)
waits for the submitted Metal group to finish and checks `STOP` before
submitting another one. Only these prompt groups use blocking waits.
Decode and MTP retain their existing scheduling. This extension targets
the resident Metal prompt chain. Short reads below the chain threshold
retain the engine's small-window handling. Kernel profiling and forced
window mode are incompatible with the extension.

On cancellation the worker joins pending host work and withholds the
incomplete chunk from the prompt callback and checkpoint cache. The Go
owner drains `DONE … cancel` before reusing the process. A separate
request can then encode the latest screen. The worker cannot interrupt
an already submitted GPU group or an MLX vision pass. During MLX it must
receive the full SVE1 record before it can skip prefill. New frames do
not automatically cancel a decision or enter its token stream.

## Compare workers

Set the [native inference variables](../qwen4-vision/README.md#select-artifacts)
and the two [private fixture directories](../qwen4-vision/README.md#prefix-reuse-and-interruption).
Use the same idle accelerator and run one worker at a time. Select each
profile explicitly. Save the logs outside the checkout.

```sh
for worker in "$CONTROL" "$REALTIME"; do
  QWEN4_TEST_PROFILE="$worker/profile.json" QWEN4_NATIVE_ACCEPTANCE=1 \
    go test -count=1 -timeout=10m -v ./internal/qwen4 \
    -run '^TestNativeQwen4(Interrupt|PrefillSweep|Localization)$' || exit 1
done
```

The interrupt test cancels at five points, six trials each. Drain time
ends when the native request has finished and its partial answer has been
suppressed. Replacement time starts at the same cancellation and ends when
the worker has encoded a different screen and answered NEXT with zero
prefix reuse. It includes replacement vision, prefill and decoding. Input
pixels are in memory. Neither metric includes Windows capture or network
latency. Localization includes disk loading and uses a separate game UI set.

The sweep issues 40 cancellations between 20 and 332 ms after starting a
request with image features ready. It checks the terminal record, zero
generated tokens and a correct answer with zero prefix reuse on the next
image. Three additional cancellations during text prefill check recovery
from a previously completed image checkpoint. At the tested group sizes
of one to four layers, the sweep also checks the engine trace for actual
stops inside both the image and text chunks. It cancels three more requests
in a row with the same image key. The first completed retry must read the
whole image. Only the following request may reuse it.

## Measurements

On the M2 Ultra, both the reference executable and the isolated build
returned identical text on 36 measured trials, with 34 strict hits. The
median times were 854 and 856 ms. With image features ready and cancellation
requested 30 ms after starting the language request, median drains were
337 and 335 ms. Both used 510 visual tokens and a prompt chunk of 4,096.

The following comparison uses the isolated control and the two-layer
worker on the same M2 Ultra with UD-IQ4_XS, FP16, MTP4 and 960 × 544
vision. All times are milliseconds. Each column uses one run of the
corresponding test.

| Measurement | Control | Two layers |
| --- | ---: | ---: |
| Image prefill drain across 40 offsets, p50 | 191.0 | 8.6 |
| Image prefill drain, p95 | 329.3 | 17.6 |
| Image prefill drain, maximum | 346.6 | 18.6 |
| Cancel to new answer during MLX at 10 ms, p50 | 1,224.7 | 869.5 |
| Cancel to new answer with features ready at 30 ms, p50 | 991.0 | 685.0 |
| Cancel to new answer with features ready at 250 ms, p50 | 771.0 | 676.5 |
| Uninterrupted localization, p50 | 854.5 | 870.5 |
| Uninterrupted localization, p95 | 892.1 | 907.8 |

All 40 interrupted image requests stopped inside the 40-layer stack on
the patched worker. Each successor read the correct word. The normal
localization run took 1.9% longer at the median. All 36 outputs matched
the control exactly, with 34 hits across 18 targets tested twice. These
measurements describe warm workers on this workload. They do not bound
cold starts or other prompt sizes.

An initial sweep with the original wait policy compared groups of one,
two, three and four layers. Drain p95 was 9.2, 16.5, 25.7 and 34.5 ms,
respectively. The corresponding localization medians were 881, 867, 861
and 862 ms. Two layers kept p95 under 20 ms with less overhead than one.
The original wait policy could spin for up to 20 ms on each submission.
Blocking for prompt groups brought the two-layer localization run from
32.57 to 14.97 CPU seconds across the test process and its workers. The
control used 16.00 CPU seconds. These totals sum user and system time
over the entire run.

### Replacing a game screenshot

An offline replay exercised the Go JSON-lines interface using the same 36
localization trials. Each trial began with a different screenshot, nine
positions ahead in the 18-case list, and its own localization question.
Starting from zero, trial `i` sent a replacement `observe` at a target
delay of `270 + 7 * ((11 * i) % 36)` ms after `ask`. Each replacement
loaded the intended screenshot and asked its original question.

| From replacement request to result | Control p50 / p95 | Two layers p50 / p95 |
| --- | ---: | ---: |
| Old request superseded | 180 / 293 ms | 9 / 18 ms |
| New coordinates returned | 1,033 / 1,146 ms | 887 / 934 ms |

All 36 replacements on the patched worker stopped between layer groups.
The old frame handle was rejected every time. All new answers matched
the uninterrupted reference. These intervals include local file loading
and image decoding. Live Evidence uses a separate transport.

The [strict scorer](../../internal/qwen4/localization_test.go) rejected
two bracketed answers for the same target. Replaying each worker's 36
answers through the [episode parser](../../internal/realtime/decision.go)
accepted all 36 coordinate pairs. The same two points landed two native
pixels below the target box. Both workers therefore scored 34/36 even
when allowing brackets. No clicks were dispatched.

### Windows Evidence check

A temporary test panel in the signed-in Windows session changed labels
five times per worker. The reader requested 15 fps from a 2560 × 1440
WGC recording with 1 Hz events. At the same five scheduled offsets, the
client explicitly replaced the pending question and requested a fresh
frame. Both workers rejected every old handle, read all five new labels
and confirmed the final state on a separate fresh image.

Median time to retire the old request fell from 168 to 7.4 ms. Median
time to receive the new answer fell from 1,074 to 960 ms including
capture and transport. The two-layer worker stopped after layers 10, 16,
22, 28 and 32. The samples cover one controlled panel and include capture
and network variation. They measure read-only responses, with no game
input or action completion time.

Both replacement experiments used explicit `observe` requests through
[`qwen4-runtime`](../../internal/qwen4/ipc.go). The [episode runner](../../internal/realtime/session.go)
samples the latest frame before each inference and lets the active request
finish as new frames arrive. The measurements above
exclude detection time and do not measure the episode scheduler.
