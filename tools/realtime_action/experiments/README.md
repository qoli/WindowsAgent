# Offline Qwen4 replay

Use a private recording to compare [incremental vision](#incremental-vision),
[language prefill](#language-prefill) or [observation timing](#observation-timing)
with native inference. These experiments use recorded RGB frames and
prior history. They have no surface, dispatch, live configuration or
automatic model selection. The
[streaming provider](../streaming/qwen4.py) still encodes changed images in full.

## Incremental vision

Use the same loaded Qwen4Exp model, tokenizer, precision, size and fixed guide
for both runs. This implementation was tested with MLX 0.33.0, MLX-VLM 0.8.6,
the BF16 vision tower in evaluation mode, Pillow and NumPy. It uses internal
MLX-VLM APIs. Check numerical parity on the installed version before measuring
a different stack.

```python
from tools.realtime_action.experiments.delta_vision import Budget
from tools.realtime_action.experiments.replay import DecisionReplay
from tools.realtime_action.streaming.actor import Actor

# source is a fresh Qwen4MLX instance supplied by the private Harness.
baseline = Actor(source)
trial = DecisionReplay(
    source, guide, budget=Budget(token_fraction=0.30), refresh_on_recovery=True
)
for frame, prior_history in recording:
    reference = {}
    action = baseline.decide(frame, guide, prior_history, reference)
    point = None
    if action and action["target"]:
        point = baseline.locate(frame, action["target"], reference)
    proposed = trial.propose(frame, prior_history)
    # Score both proposals independently against the recorded pixels.
```

Instantiate a new pair for each episode. Supply a [Frame](../streaming/feed.py)
with increasing sequence, original foreground identity and SHA-256 of the RGB
bytes. Preserve the history that was available before that frame in both
variants. Never feed either proposal into the next recorded turn. A replay
measures individual decisions. It cannot show which screen a different
action would have produced.

### Reuse boundary

1. Resize exactly as in the native adapter. Compare every RGB channel with
   the last full encode. A single changed pixel selects its entire 32×32
   output group and all four 16×16 input patches.
2. Recompute those patches at their original positions through every vision
   block. Active queries attend to current active keys and values plus
   the frozen keys and values for the rest of the screen. Replace only
   active merger outputs. Sparse results never become anchors.
3. **This is approximate.** Global attention can change a token even when
   every pixel in its group stayed identical. A correct transcription
   can still lead to a different decision or point. Keep the full output
   grid and rebuild the entire language prefix whenever features change.
4. The initial frame, a new binding or image size, a budget overrun, or
   the refresh interval forces a full encode on a new image. An exact
   return to the anchor can reuse its features. The optional recovery
   rule requests full evidence after WAIT, VETO or repeated observations.
   It cannot reuse a sparse prefix as full evidence.

Use a zero token fraction for a dense control. Compare with unmodified
native output including positions, checks after unsuccessful inputs, false
completion and handoff. For timing, warm up each image size and rotate the
order of providers. Report coverage, visual encoding, language prefill,
whole decisions and matched correct turns separately. The returned
`source_encoding` describes the source of the image prefix. A `prefix_hit`
means no new encode occurred, even when its source was approximate.

From the checkout root, run `python3 -m unittest tools.realtime_action.test_delta_vision`.
The numerical tests use a small local tower with synthetic images and skip
when the optional MLX dependencies are absent. Keep real frames, guides and
generated traces outside the checkout.

## Language prefill

Measure this experiment separately, with the original dense vision tower.
Use one evaluated Qwen4Exp checkpoint on Metal, MLX 0.33.0, MLX-VLM 0.8.6
and NumPy 2. The trial shares immutable weights with the loaded model.
Create a fresh adapter per episode and keep both models in evaluation mode.

```python
from tools.realtime_action.experiments.prefill import prefill_model
from tools.realtime_action.streaming.actor import Actor
from tools.realtime_action.streaming.qwen4 import Qwen4MLX

# source is the native Qwen4MLX supplied by the private Harness.
model = prefill_model(source.model, trim_qsa=True, pack_ple=True)
trial = Actor(
    Qwen4MLX(
        model,
        source.tokenizer,
        eos_ids=source.eos,
        vision_end_id=source.vision_end,
        size=source.size,
    )
)
```

The switches can be tested independently.

- `trim_qsa` expects one unpadded sequence with at most 2048 keys during
  indexed prefill. Every complete four-token block fits the 512-block
  budget. Reconstruct the sorted selection and remove only groups of
  eight empty slots, preserving the 32-way reduction order, partial
  tail, indexer state and original decode path.
- `pack_ple` groups n-gram lookups across the original affine 4-bit PLE
  shards. CPU reads of the requested packed rows use read-only unified
  memory views. MLX dequantizes them together on GPU with the original
  BF16 scales and biases. This affects both prefill and decode. The
  supported layout has 16 heads, 128 values per row and group size 32.

Run each provider continuously over a whole clip. Warm each variant,
report transition costs separately and reverse the order across clips.
Switching PLE implementations on every frame can distort timings.
Compare raw responses, points, cache hits and action validity against
native replay on the same pixels, history and guide. Check cache tensors
and logits separately from timing. Synchronize vision embeddings before
timing language prefill and count identical-image hits separately.

Run `python3 -m unittest tools.realtime_action.test_prefill` in the MLX
environment for synthetic boundary, lookup and model equivalence tests.

### M2 Ultra Metal experiment

The [Metal prefill view](metal_prefill.py) takes either the original model
or the view above. It checks for Qwen4Exp, MLX 0.33.0, MLX-VLM 0.8.6 and
Apple M2 Ultra. The [kernels](_prefill_metal.py) target the 35B-A3B layout
with BF16 activations. Keep the loaded weights fixed and create a fresh
adapter for each comparison. Both switches can be measured separately.

```python
from tools.realtime_action.experiments.metal_prefill import metal_prefill_model
from tools.realtime_action.experiments.prefill import prefill_model
from tools.realtime_action.streaming.qwen4 import Qwen4MLX

# source is the native Qwen4MLX supplied by the private Harness.
control = prefill_model(source.model, trim_qsa=True, pack_ple=True)
candidate = metal_prefill_model(control, gated_delta=True, experts=True)
adapter = Qwen4MLX(
    candidate,
    source.tokenizer,
    eos_ids=source.eos,
    vision_end_id=source.vision_end,
    size=source.size,
)
```

- `gated_delta` assigns 16 Metal lanes to each recurrent row. The kernel
  preserves the four-term products and binary reduction order for 128-wide
  heads and updates the complete FP32 state. The original convolution,
  normalization, gates and cache operations still run.
- `experts` keeps the top eight choices out of 256 and the shared expert.
  For 9–127 tokens the affine Q4 kernel reads the token for each sorted
  route directly. At 128 tokens and above MLX uses matrix arithmetic, so
  the trial keeps those projections. Both paths invert the sort during
  the weighted sum and round each product and addition to BF16. Inputs up
  to the native eight-token decode block use the original expert path.

Use single unpadded sequences with the adapter's own cache. The experiment
does not support speculative history, training, or repartitioning experts.
For prefixes that may exceed 2048 keys, set `trim_qsa=False` on **both**
sides or use the original model as the control. Neither new switch changes
the input image, guide, visual tokens, single-token decoder or input dispatch.

Run `python3 -m unittest tools.realtime_action.test_metal_prefill` on the
target stack. The synthetic tests exercise the projection boundary and
state carried into the next call. For recordings, also compare entire logit
and cache tensors after each forward in an untimed run. Recompute visual
observations from full source frames, including uncached small targets,
failed actions and completed scenes. Recheck coordinate accuracy separately
from action legality. Compare proposals against the newest available frame
using the original recording times.

## Observation timing

Use a fresh Qwen4MLX adapter per clip and input size. Keep the original
full-resolution RGB frames, guide, receipts and model weights fixed.
Changing the adapter's `size` resizes the entire screen for the model.
An optional `box=(left, top, right, bottom)` instead restricts all three
requests to a fixed half-open rectangle in source pixels. Check the
surface binding for the entire clip. The returned point is already in
source pixels. Cropping can hide relevant state outside the rectangle.

```python
from tools.realtime_action.experiments.observation import ObservationReplay

# The private Harness supplies one ordered clip and its adapter.
trial = ObservationReplay(source, guide, early_check=True)
for frame, history, started_ms, arrivals in clip:
    row = trial.propose(frame, history, started=started_ms, arrivals=arrivals)
    # Save each row, including cancelled, invalid and incomplete attempts.
```

Use the recorded monotonic clock in milliseconds. Supply only subsequent
frames in publication order up to the next historical input or recording
boundary. At the end of the first valid read, the replay consults only
the newest frame published by that time. A changed binding, changed
geometry or broad scene change cancels the remaining requests. The new
frame never supplies an action or target. For the control, omit both
`early_check` and `arrivals`. Archive loading and source validation are
outside `total_ms`. View preparation and the optional check are timed.

Keep the original proposal-time and dispatch-time guards in any separate
streaming evaluation. A `proposed` row can still be obsolete, including
after a small local change. Compare valid points, WAIT, HANDOFF and
premature DONE on the same inputs. Report cancellations of usable work
separately from stale work. A fixed frame schedule measures inference
cost only. To test scheduling, also advance to the latest published
frame after each rejection, charge for retries and record intervals
that run out of evidence. Never infer the effect of a proposed input
from a recording of a different action.

For the time-dependent comparison, use a new adapter and pass a single
interval between real inputs at a time. Start at the first recorded
decision time. Each retry sees the latest available frame and the same
pre-input history. The interval budget bounds simulated retries.

```python
from tools.realtime_action.experiments.timeline import TimelineReplay

trial = TimelineReplay(source, guide, early_check=True)
for gap in gaps:
    result = trial.interval(
        gap.frames,
        gap.history,
        barrier=gap.previous_receipt_ms,
        started=gap.started_ms,
        until=gap.cutoff_ms,
        max_age_ms=gap.max_age_ms,
        attempts=8,
    )
```

The acquisition start of every frame must be after the barrier. Publication
must be no later than the next input or the recording cutoff. The virtual
clock includes measured proposal and drift-check costs plus any wait for
a newer frame. The `attempts` log retains retries and overruns. A
`candidate` has passed one visual drift check. Score it independently
on the source and guard images. Compare coverage over all intervals and
latency over the same successful intervals. Keep the two metrics separate.

Run `python3 -m unittest tools.realtime_action.test_observation_replay`
with Pillow for deterministic synthetic checks.

### Check for small-target regressions

Keep the original RGB recording as the reference. When a task involves
small objects, include a dense, annotated scene in the acceptance set.
Test each change separately, including where a resize occurs.

- Extracting a region before resampling preserves its source pixels.
  Resampling the whole screen first can mix adjacent objects across the
  boundary. Compare the input regions as well as the model responses.
- Rerun the visual reader and regenerate the permitted choices. Replaying
  stored choices skips errors in color, occupancy and candidate generation.
  Test the first frame, a populated cache and a fresh start midway through
  a recording. Recheck every distinct full region with reuse disabled.
- Score direct pointing without candidate lists separately. Count newly
  missed targets even when other cases improve. Check the original source
  and destination, preservation of settled objects, no-op rejection and
  terminal state independently.
- Include moving backgrounds, local change and loss of cursor visibility.
  Measure early cancellations against valid work on that surface before
  considering a new policy. Region equality alone cannot establish a valid
  foreground, an unobscured target or a safe pointer state.

### Optional FP16 replay on M2 Ultra

Use the same pinned stack and an evaluated Qwen4Exp 35B-A3B Q4 source.
Build the [FP16 model](fp16_replay.py) once and create a fresh adapter for
each offline episode. Keep each sequence unpadded and within 2048 keys.

```python
from tools.realtime_action.experiments.fp16_replay import FP16Replay, fp16_model

model = fp16_model(source.model)
adapter = FP16Replay(
    model,
    source.tokenizer,
    eos_ids=source.eos,
    vision_end_id=source.vision_end,
    size=source.size,
)
```

The conversion checks BF16 parameter ranges before casting, shares packed
integer weights and keeps recurrent state in FP32. FP16 can change decisions
relative to BF16. Validate against a separate FP16 control. The experiment
groups expert routes with a Metal histogram, computes PLE indices on the CPU
and submits visual prefill asynchronously. Compare complete decision times
because prefix submission can finish before GPU execution.

Two exact image prefixes can be resident in one adapter. Each request still
generates its own answer. Report extra cache hits separately and account for
the additional state when sizing memory. Run the prefill and Metal tests
above on the pinned device before comparing replay outputs.
