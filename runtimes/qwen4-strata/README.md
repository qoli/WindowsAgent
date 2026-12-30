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

## Compare workers

Set the [native inference variables](../qwen4-vision/README.md#select-artifacts)
and the two [private fixture directories](../qwen4-vision/README.md#prefix-reuse-and-interruption).
Use the same idle accelerator and run one worker at a time. Select each
profile explicitly. Save the logs outside the checkout.

```sh
QWEN4_TEST_PROFILE="$CONTROL/profile.json" QWEN4_NATIVE_ACCEPTANCE=1 \
  go test -count=1 -timeout=10m -v ./internal/qwen4 \
  -run '^TestNativeQwen4(Interrupt|Localization)$'
```

The interrupt test cancels at five points, six trials each. Drain time
ends when the native request has finished and its partial answer has been
suppressed. Replacement time starts at the same cancellation and ends when
the worker has encoded a different screen and answered NEXT with zero
prefix reuse. It includes replacement vision, prefill and decoding. Input
pixels are in memory. Neither metric includes Windows capture or network
latency. Localization includes disk loading and uses a separate game UI set.

On the M2 Ultra, both the reference executable and the isolated build
returned identical text on 36 measured trials, with 34 strict hits. The
median times were 854 and 856 ms. With image features ready and cancellation
requested 30 ms after starting the language request, median drains were
337 and 335 ms. Both used 510 visual tokens and a prompt chunk of 4,096.
