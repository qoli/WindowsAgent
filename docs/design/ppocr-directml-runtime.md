# PP-OCR DirectML runtime

## Status

**Landed for text-line recognition and text-region boxes.**

The reproducible official-model preparer, fixed-shape recognition artifact,
strict request/config contracts, DirectML runtime, CTC decoder, framed resident
worker, Rule-scoped lifecycle manager, reference-density Rule Action, installer,
publisher, developer benchmark tool, and Windows contract tests are
implemented. The same executable also implements a separately declared
`text-region-detection-recognition` pipeline.

## Boundary

`ppocr-onnx-dml-v1` is a game-neutral OCR foundation. Its implemented pipeline
is `text-line-recognition`: a trusted caller supplies one already cropped RGB24
text-line region, exact dimensions, capture time, artifact identity, and
SHA-256. In worker mode the runtime validates the profile's pinned recognition
ONNX model and generated character dictionary once, then handles
strictly framed finite recognition requests through that same initialized
DirectML session.

The runtime does not capture the screen, choose a region, classify game state,
write the event stream, invoke another Action, or switch models. The
game-neutral text-regions worker accepts one caller-owned RGB24 region and
returns PP-OCR quadrilaterals, detection confidence, recognized text,
recognition confidence, provenance, and timings. The executable-specific
`ppocr-w480-text-v1` Action owns its
reviewed 1920x1080 reference rectangle and reference sampling choice. A Rule
runtime profile may keep the initialized worker alive only while that Rule is
active; reuse does not make the OCR runtime a Monitor.

The runtime executable uses the Windows GUI PE subsystem so a resident worker
cannot allocate an interactive console window. Its worker protocols still use
only the standard input, output, and error handles explicitly redirected by the
Agent; changing the subsystem does not change the framed protocol.

The Elite Dangerous path is:

```text
1920x1080 reference rectangle
  -> one centered 16:9 native local WGC region capture
  -> same-frame 400x40 reference RGB route
  -> pure Rule-internal semantic decision
  -> optional declared native CV Gate
  -> optional same-frame bottom-half / center-band reference RGB routes
  -> selected unrestricted CTC text plus route, Gate, provenance, model, timing
```

The preprocessor preserves the supplied region's aspect ratio at height 48 and
right-pads the remaining model width instead of stretching the content. For
the 10:1 flight-prompt region this still fills 480x48 exactly. The Action
returns no semantic `state` field. The separately declared pure
`elite-dangerous/flight-status-classifier` is the single decision Action used
for every executed route; Core does not duplicate its aliases or thresholds.
The public `elite-dangerous/flight-status` Action accepts the selected decision
and reports whether text such as
`SUPERCRUISE`, docking, or FSD alignment reaches the reviewed confidence and
separation thresholds. It returns `UNKNOWN` when the evidence does not support
a finite state. Capture, preprocessing, OCR, decision, or provider failures are
terminal and never become `UNKNOWN` or authorize another route. Connecting
repeated OCR results to events remains an explicit registration concern.

The Elite Dangerous ship-status path uses a second profile and three finite
layers:

```text
reference-density 320x150 lower-right ROI
  -> resident PP-OCRv6 small detection + w480 recognition
  -> raw boxes plus same-line, same-frame left-context pixels
  -> pure MASS / LANDING / CARGO prefix classifier
  -> independent ON / OFF / UNKNOWN indicators
```

Boxes touching the ROI's left edge return an explicitly empty left context.
Only the game classifier interprets left context; a required label with missing
or ambiguous context becomes `UNKNOWN`.

The visual ship-speed and ship-heat paths each own a reference-density ROI in
their Rule Action manifest. Both consume the line recognizer's raw and
digit-constrained results.

```text
speed HUD search window → Rule-owned same-frame number crop
  -> aspect-preserved 480x48 recognition input with right padding
  -> unrestricted and digit-only CTC candidates
  -> confidence and raw-versus-constrained margin checks
  -> STOPPED 0 / LOW_SPEED 1-9 / MOVING >=10 / UNKNOWN
```

A text-line manifest can declare `cropDecisionActionId`. The Agent passes the
reference-density image to that internal pure decision and checks the selected
crop before applying the line pixel filter. A text-regions manifest can declare
`lineRefinement` with a decision Action and a resident line recognition profile.
The decision receives current region geometry and the Action parameters. It
selects a region and rectangle within that raster or reports that the line is
unavailable. Refinement evidence includes the source capture and appears
alongside the original regions.

Digit-constrained decoding restricts each CTC timestep to blank plus `0`–`9`,
while retaining the unrestricted candidate as evidence. The classifier accepts
one through four digits only when constrained confidence is at least `0.55`
and `max(0, rawConfidence - constrainedConfidence)` is at most `0.12`.
`STOPPED` requires the Rule-owned slashed-zero glyph evidence. `1-9` becomes
`LOW_SPEED` without a public exact
`displayValue`; values of at least `10` become `MOVING` with the concrete
display value. Otherwise it reports `UNKNOWN`; Player Journal, `Status.json`, and requested
throttle are not fallback sources. The detector-based speed Action remains a
separate diagnostic and is not in the fixed-coordinate pipeline.

### Detected line proportions

Order the four finite corners clockwise around their convex hull. When
two corners tie for the smallest sum of coordinates at 45 degrees, start
with the longer outgoing edge to preserve the line direction. Reject
degenerate quadrilaterals before sampling.

For each ordered text quadrilateral, measure the longer of the two opposing
edges in each direction. The rectifier samples RGB at model height and at
the ceiling of the scaled line width, bounded to 1 through the model width.
For example, a 59×32 box occupies 89 columns at height 48. The line
recognizer fills the rest of the 480-column tensor with normalized zeros.
Black RGB would normalize to −1. Lines wider than 10:1 retain the existing
width cap and are compressed horizontally. Detection coordinates, the fixed
ONNX input shape and the single recognition per detected box are unchanged.
Rule-declared line refinement remains a separate same-frame operation.

## OCR on a stored capture

`POST /v1/captures/{id}/ocr` recognizes a single rectangle of an existing
`native-png` capture. A client can request region detection and then confirm
an individual line against the same PNG. Use the concrete capture ID, the
process ID and Rule from its metadata, and the PNG content digest. The
rectangle uses integer native pixels relative to the image's top left.

```json
{
  "expectedRule": {"id": "Reader.exe", "generation": "<64 lowercase hex digits>"},
  "expectedProcessId": 1234,
  "sha256": "<PNG digest, 64 lowercase hex digits>",
  "runtimeProfile": "ocr/text-regions",
  "region": {"left": 14, "top": 80, "width": 600, "height": 360},
  "preset": "bright"
}
```

Only `preset` is optional. A Rule may add the following field inside a
runtime profile in `rule.json`. Each of up to eight names starts with a
lowercase letter and contains up to 63 lowercase letters, digits, underscores
or hyphens. Each value obeys the [FX contract](#rule-owned-fx-preprocessing).
Only a region profile may declare a detection pass.

```json
{
  "capturePresets": {
    "bright": {"recognition": [{"filter": "stretch.fx", "backend": "d3d11"}]}
  }
}
```

The builder admits only referenced filter files. Each preset uses the
sources in the pinned Rule generation. A raw confirmation omits `preset`.
Missing profiles, missing presets and failed preprocessing end the request.
There is no implicit retry or backend substitution.

The service verifies the stored bytes on every read. It keeps at most one
decoded image and a pinned Rule snapshot until the original seven-second
expiry, replacement or shutdown. A request has at most 4.5 seconds and
cannot extend the expiry. The captured executable, foreground process and
current Rule generation must still agree before and after inference.
The service accepts one request at a time and rejects contention without a
queue. It never obtains another capture, accepts uploaded pixels, selects a
process, executes an Action or accepts filter source, paths or parameters.

| Check | Limit or outcome |
| --- | --- |
| PNG dimensions | Each side ≤ 8192 pixels and total ≤ 16,777,216 pixels |
| Crop | Inside the PNG, up to 4096 × 2048 and 2,000,000 pixels |
| Line | At most 1024 rows and 128,000 pixels |
| Regions | At detector width 1280 the height must fit 2048 rows |
| Detection FX | At most 262,144 original pixels. Recognition-only FX runs on individual lines. |
| Failure | 400 invalid request, 404 missing capture, 409 changed identity or source, 410 expired, 429 busy, 502 invalid worker evidence, 503 unavailable profile, preset or worker, 504 timeout |

A successful response echoes `captureId`, `sha256`, `processId`, `rule`,
`runtimeProfile`, `region` and any `preset`, with exactly one of `detection`
and `line`. The worker result includes the HTTP request ID, model IDs,
DirectML provider and adapter, timings, original cropped RGB24 digest and
optional preprocessing evidence. Its artifact ID has the form
`{captureId}:{left}:{top}:{width}:{height}`. Quadrilaterals are relative
to the crop. The API returns recognized text to the caller with
`Cache-Control: no-store`. Completion logs record identifiers and model
selection without recognized text. This uses the Capture Agent's existing
trusted-network boundary. Clients with access to stored captures can also
consume GPU time and read text from them.

## Rule-owned FX preprocessing

A Rule can keep reviewed `.fx` sources under `Filters/` beside `rule.json`.
The [example Rule](../examples/ocr-fx/) contains [a region Action](../examples/ocr-fx/Actions/labels/manifest.json)
and [a line Action](../examples/ocr-fx/Actions/line/manifest.json) that share a
contrast filter. Copy the needed filters into the target Rule and add a
`preprocessing` object to the relevant Action manifest. Omit this property to
keep the original worker method and response.

```json
{
  "preprocessing": {
    "detection": [
      {"filter": "multi.fx", "backend": "d3d11", "parameters": {"low": 108, "gain": 3}}
    ],
    "recognition": [
      {"filter": "stretch.fx", "backend": "cpu"}
    ]
  }
}
```

| Stage | Source and scope |
| --- | --- |
| `detection` | One RGB24 region before detector preprocessing. Available to `ppocr-text-regions-v1` and region capture presets. |
| `recognition` on regions | Rectify each detected box from the **original** RGB24 region, filter the resulting lines independently, then normalize and pad each line. Left context and optional `lineRefinement` also keep their original source. |
| `recognition` on a single line | Use the selected crop, if present, before model resizing and normalization in `ppocr-w480-text-v1`. Use manifest v2. Combining FX with `pixelFilter` or a v3 cascade fails validation. |

Declare at least one stage. Each declared stage has 1–3 ordered passes.
The first pass consumes the stage source. Each subsequent pass reads the
previous pass's complete RGB24 output at the same dimensions. Each pass
requires an explicit `cpu` or `d3d11` image backend. Both ONNX sessions
continue to require DirectML adapter 0 with CPU EP fallback disabled. Measure
the target workload before choosing a backend. A D3D11 dispatch reads back
one batch of up to 64 lines, and the synchronization cost can dominate on
small images.

### FX v1 language

The [Go compiler](../../internal/imagefx/) accepts a small, integer-only
expression language. Use a scalar `score` for a grayscale mask or an RGB
`filter` for independent output channels. Each file defines exactly one
function. Both examples below are complete files.

```c
int score(int3 c) {
    int intensity = min(c.r, min(c.g, c.b));
    return (intensity - p.low) * p.gain;
}
```

```c
int3 filter(int3 c) {
    int ridge = max(c.r, red(-1, 0));
    return int3(ridge, c.g, c.b);
}
```

- Use decimal integer literals, immutable `int` locals, parentheses,
  `+`, `-`, `*`, `/`, `min(a,b)` and `max(a,b)`. Division truncates
  toward zero. Use `max(1, delta)` when the divisor may be zero. The compiler
  rejects possible signed 32-bit overflow and any divisor it cannot prove
  positive. Each output channel is clamped to 0–255 after each pass.
- Read the current pixel with `c.r`, `c.g` and `c.b`. Read a nearby pixel
  with `red(dx,dy)`, `green(dx,dy)` or `blue(dx,dy)`. Both offsets must be
  literals from −2 through 2. Coordinates clamp to the current image edge.
- `percentile(q)` uses a literal from 1 through 100. Both backends share
  an integer histogram computed per image on the host. The value is the
  lowest bin covering at least `q` percent of the pixels, using luminance
  `(77*r + 150*g + 29*b) >> 8`. See [stretch.fx](../examples/ocr-fx/Filters/stretch.fx).
- Read parameters with `p.name`. A pass may declare up to 16 parameters.
  All must be used and all references must be supplied. Literals and parameter
  values range from −65535 through 65535. Identifiers use ASCII letters,
  digits and underscores, start with a letter or underscore, and have at
  most 32 characters.
- A portable filename matches `^[a-z][a-z0-9_-]{0,62}\.fx$`. Windows device
  names, links, paths and external includes are forbidden. Each source is
  limited to 8 KiB, expression depth 24 and 96 distinct register operations.
  Comments use `//` or `/* ... */`. Full HLSL, ReShade, loops, arbitrary
  functions and access to files, processes or capture APIs are unsupported.

### Preview and verify

Preview one declared stage on an opaque PNG containing a region or one
already cropped line. The tool accepts at most 8 MiB, 4096×2048 and 262144
pixels. The output must be a new file. A preview runs only the selected
stage, so its plan digest covers only that stage. It loads no models and
does no detection, rectification, capture or desktop input.

```bash
dotnet build runtimes/ppocr-directml/PpOcr.DirectML -c Release
worker=runtimes/ppocr-directml/PpOcr.DirectML/bin/Release/net8.0-windows/PpOcr.DirectML.dll
go run ./tools/ppocr-runtime/preview \
  --worker "$worker" --rule-dir docs/examples/ocr-fx \
  --action demo/line --stage recognition \
  --input line.png --output filtered-line.png
```

On a Windows machine with a hardware D3D11 adapter use the published worker
for the detection example.

```powershell
go run ./tools/ppocr-runtime/preview --worker .\.build\ppocr-directml\PpOcr.DirectML.exe --rule-dir docs/examples/ocr-fx --action demo/labels --stage detection --input panel.png --output mask.png
```

Run `go test ./internal/imagefx ./internal/rulepackage ./internal/actionlaunch ./internal/ocrworker ./tools/ppocr-runtime/preview`
and `dotnet run --project runtimes/ppocr-directml/PpOcr.DirectML.ContractTests -c Release`.
Set `PPOCR_FX_WORKER` to the executable or Release DLL for the cross-language
preview test. For the Windows Action test set `PPOCR_FX_RUNTIME` to an
absolute bundle directory containing the worker and both pinned models.
Run `go test -count=1 -run '^TestFXDirectML$' ./internal/actionlaunch` in the
interactive session. The test supplies synthetic pixels and foreground
identity and uses real resident workers.

### Package, protocol and provenance

The Rule builder projects only referenced sources. The Rule generation
covers the shared source bytes and the Action package digest covers its
own manifest and schemas. An admitted invocation uses pinned copies of
both. Filter selection and parameters come from the manifest. The public
Action request cannot provide a program, source path or backend override.

The Go launcher validates and compiles the filters before capture. The
worker receives a versioned list of bounded register operations in the
`recognizeFx` or `detectRecognizeFx` method. It revalidates the program,
compiles the CPU expression or a generated D3D11 compute shader, and retains
up to 32 compiled kernels per serial worker. Only validated operations and
integer operands enter the shader template. Every filter runs in the
existing PP-OCR worker. D3D11 requires a hardware adapter at index 0.
Neither backend substitutes another on failure.

`evidence.rgbSha256` identifies the original worker input. The optional
`evidence.preprocessing` holds a plan SHA-256 including parameters and ordered
`detection` and `recognition` arrays. Each record identifies the filter,
backend, source digest, output digest, image count and elapsed milliseconds
including any compilation, transfers, synchronization and hashing. The
output digest covers concatenated RGB24 bytes in detector order. A pass
over zero lines reports zero images and the digest of empty input.
Malformed evidence, unavailable backends, invalid plans and worker failures
are terminal. A worker-side FX error returns `OCR_PREPROCESSING_FAILED`.
Install a compatible Agent and worker before activating a Rule that uses FX.
A legacy worker rejects the new methods. The Agent never retries without FX.

## Rule lifecycle

Rule schema version 7 declares worker residency independently from Action and
registration declarations:

```json
{
  "runtimeProfiles": {
    "ocr/w480": {
      "runtime": "ppocr-onnx-dml-worker-v1",
      "residency": "while-rule-active",
      "artifactId": "ppocrv6-small-rec-onnx-official-w480"
    },
    "ocr/text-regions": {
      "runtime": "ppocr-onnx-dml-text-regions-worker-v1",
      "residency": "while-rule-active",
      "artifactId": "ppocrv6-small-det-onnx-official"
    }
  }
}
```

The foreground reconcile loop starts the worker when the owning Rule becomes
active and stops it when that Rule loses ownership. Initialization failure is
remembered for the rest of that Rule activation. The manager neither retries
silently nor changes provider or artifact. The runtime profile appears at
`GET /v4/rules/{rule-id}/runtimes`; it creates no timer or event subscription.

## Model preparation

PaddleOCR publishes separate ONNX detection and recognition packages for
PP-OCRv6 small. The preparer downloads both official archives, verifies their
pinned archive, ONNX, and YAML digests, extracts the 18,709-entry recognition
dictionary, and specializes the dynamic recognition input to one explicit
width:

```bash
python3 -m pip install -r tools/ppocr-model/requirements-build.in
python3 tools/ppocr-model/prepare.py \
  --output-dir /absolute/empty/output \
  --recognition-input-width 480
```

The `w480` specialization has input `[1,3,48,480]`. Its source is the official
PP-OCRv6 small recognition ONNX artifact with SHA-256
`5435fd747c9e0efe15a96d0b378d5bd157e9492ed8fd80edf08f30d02fa24634`;
the specialized artifact SHA-256 is
`5352753ebb51f62d5e37d66b3efb1268280edad0f0ffe4ac9a993b535dca3cd5`.
The transform changes only declared input dimensions and runs ONNX shape
inference and the full checker.

The same preparer pins the [official PP-OCRv5 English Mobile ONNX export](https://huggingface.co/PaddlePaddle/en_PP-OCRv5_mobile_rec_onnx)
and its character dictionary. It converts the graph from opset 7 to opset 11
and specializes it to the same fixed input shape. The `w480` model ID is
`ppocrv5-english-mobile-rec-onnx-official-w480`, with SHA-256
`8ff88e6ddce0e6d8c6dbdfc128d07bbb13a72108f3d220af1e25b24ec3e2a21d`.

The Agent uses `runtime-config.json` and the original root-level files for the
PP-OCRv6 Small line recognizer. Each additional line recognizer uses
`recognition/<artifactId>/runtime-config.json`, `model.onnx`, and
`characters.json` under the bundle root. The installer copies the files
required by the supplied Rule profiles. At startup, the worker verifies the
model and dictionary hashes from its config and the Agent verifies the
initialized artifact ID against the Rule declaration.

## DirectML and failure policy

The runtime pins ONNX Runtime DirectML 1.24.4, adapter 0, sequential execution,
disabled memory patterns, and `session.disable_cpu_ep_fallback=1`. The official
dynamic recognition model is rejected because ONNX Runtime assigns graph nodes
to the default CPU provider. The fixed `w480` graph initializes and runs with
CPU provider fallback disabled.

Unknown fields or arguments, path escape, missing artifacts, filename or hash
mismatch, malformed RGB length, unsupported character constraint, changed model I/O,
non-finite model output, malformed worker frame, unavailable DirectML, and any
required CPU provider assignment are terminal. The runtime never switches to
the dynamic model, CPU, PP-OCR tiny, a different width, or stretched input.

## Windows evidence

On 2026-08-07, the strict `w480` runtime recognized the reviewed Elite
Dangerous `800x80` Supercruise ROI as `SUPERCRUISE ASSIST ACTIVE` with confidence
`0.958969`. The exact RGB24 evidence SHA-256 was
`6dd02e520537d6476b843097ae173b19e9968cde73f016714ef911e5b271c3a3`.

One bounded ten-run same-session measurement produced identical text and
confidence in all ten runs. Model load was `1465.78 ms`; warm wall time ranged
from `28.67 ms` to `167.77 ms`, with median `108.26 ms`. Inference median was
`84.68 ms`. Separate-process cold runs were materially slower, so a reusable
bounded session is required before timer-driven use. These measurements are
device- and contention-specific and are not a portable performance guarantee.

The later flight-status calibration replayed 28 reviewed reference-density
crops five times through one resident worker, for 140 recognition calls. Every
image produced identical text and confidence across its five passes. Across
all calls, inference median was `12.29 ms` and p95 was `30.61 ms`; total worker
median was `30.76 ms` and p95 was `48.07 ms`. The separate semantic Action uses
`OCR confidence * phrase similarity >= 0.30` and a best-versus-runner-up margin
of at least `0.10`. In the reviewed set, the weakest accepted example scored
`0.3149`, while the strongest unknown interference scored `0.2382`.

On 2026-08-14, an OCR-blind review grouped 1,195 historical screenshots into
1,076 exact central-prompt ROI representatives. The explicit performance-first
cascade retained all 107 catalog-supported visible states, kept all seven
reviewed out-of-catalog prompts as `UNKNOWN`, and ran one, two, or three OCR
routes for 1,040, 31, and 5 representatives respectively. Its macOS
CPUExecutionProvider replay measured p50 `15.258 ms`, p95 `17.776 ms`, and p99
`32.245 ms` including the selected inference calls. This corpus participated
in threshold exploration and is not an untouched holdout; the provider was not
DirectML. These numbers justify the checked-in route contract and regression
fixtures, but do not constitute live Windows, DirectML, UI-scale, or
generalization acceptance.

On 2026-08-08, the text-regions worker processed the reviewed Elite Dangerous
ship-status crop at the configured 320x150 reference density. It returned
`MASS LOCKED`, `LANDING GEAR.`, and `CARGO SCOOP` as separate boxes with
recognition confidence `0.954942`, `0.989826`, and `0.998809`. Model load was
`862.16 ms`; the measured complete request was `698.28 ms`, including six line
recognitions. This is one device-specific validation sample, not a throughput
guarantee.

On 2026-08-09, the docking-distance optimization replayed 99 Auto Dock frames
through one resident text-regions worker. The initial 1536x864 native lower-left
crop produced a median pipeline time of `429.08 ms` and detected a distance in
98 frames after diagnostic normalization. The accepted reference-density
horizontal band is `x=0,y=730,w=768,h=240`: it reduces the detector input from
approximately 1280x736 to 1280x416 and produced a median pipeline time of
`291.69 ms`, a 32 percent reduction. Strict, unrepaired distance text was
present in 95 frames; one frame contained no visible HUD and three malformed or
unitless results remain explicit `UNKNOWN` evidence for the temporal range
Gate. ScreenParser is not part of this path.

## Deferred

- add explicit registration execution for multi-frame confirmation and event
  emission;
- benchmark a separately declared PP-OCRv6 tiny artifact only if small remains
  too slow after session reuse.
