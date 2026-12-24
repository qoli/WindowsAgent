# Incremental Qwen4 vision replay

Use a private recording to compare a frozen visual context with full inference.
The experiment accepts recorded RGB frames and prior history. It has no
surface, dispatch, live configuration or automatic model selection. The
[streaming provider](../streaming/qwen4.py) still encodes changed images in full.

## Replay one recording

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

## Reuse boundary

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
