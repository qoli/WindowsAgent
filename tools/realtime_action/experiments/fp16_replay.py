"""Opt-in M2 Ultra Qwen4 FP16 replay. Import only in the pinned MLX environment."""

import hashlib
from copy import deepcopy
from types import SimpleNamespace

import mlx.core as mx
import numpy as np
from mlx.utils import tree_flatten, tree_unflatten
from mlx_vlm.models.qwen4_exp import language as lib

from ..streaming.qwen4 import Qwen4MLX
from .metal_prefill import _View, metal_prefill_model
from .prefill import prefill_model


def fp16_model(source):
    """Convert once, sharing immutable packed weights with the original model."""
    params = tree_flatten(source.parameters())
    changes = [(k, x) for k, x in params if x.dtype == mx.bfloat16]
    if source.training or not changes or any(x.dtype == mx.float16 for k, x in params):
        raise ValueError("expected an evaluated BF16 model")
    trial = deepcopy(source, {id(x): x for k, x in params})
    for j in range(0, len(changes), 80):
        chunk = changes[j : j + 80]
        peak = mx.stack([mx.max(mx.abs(x)) for k, x in chunk]).max().item()
        if not peak <= 65504:
            raise ValueError("parameter outside FP16 range")
        half = [(k, x.astype(mx.float16)) for k, x in chunk]
        mx.eval([x for k, x in half])
        trial.update(tree_unflatten(half))
    if any(x.dtype == mx.bfloat16 for k, x in tree_flatten(trial.parameters())):
        raise ValueError("incomplete FP16 conversion")
    model = metal_prefill_model(
        prefill_model(trial, trim_qsa=True, pack_ple=True),
        gated_delta=True,
        experts=True,
    )
    layers = model.language_model.model.layers
    embedding = layers[1].ple.ple_embedding
    layers[1].ple.ple_embedding = _Host(embedding)
    for i, layer in enumerate(layers):
        if not layer.is_linear:
            layer.self_attn.indexer = _Short(layer.self_attn.indexer)
        layers[i] = _Fused(layer)
    return model


class _Short(_View):
    """All complete blocks fit. This cache cannot extend beyond 2048 keys."""

    def select_from_projected(self, qk, cache, position_ids):
        if (
            qk.shape[:2] != (1, 1)
            or cache.offset >= 2048
            or getattr(cache, "left_padding", None) is not None
        ):
            raise ValueError("expected unpadded short decode")
        return None

    def select(self, x, cache, position_ids):
        length = x.shape[1]
        end = cache.offset + length
        if (
            end > 2048
            or x.shape[0] != 1
            or getattr(cache, "left_padding", None) is not None
        ):
            raise ValueError("expected unpadded short prefill")
        if length == 1:
            return None
        ends = mx.arange(cache.offset + 1, end + 1, dtype=mx.int32)[None]
        counts = ends // 4
        width = max(8, ((end // 4 + 7) // 8) * 8)
        return SimpleNamespace(
            selected_blocks=mx.maximum(
                counts[..., None] + mx.arange(-width, 0, dtype=mx.int32), -1
            ),
            query_ends=ends,
            complete_counts=counts,
            left_padding=mx.zeros((1,), mx.int32),
            key_len=end,
            zero_padding=True,
        )


@mx.compile
def mix4(p, n):
    a, b, c, d = mx.split(mx.sigmoid(p) * n, 4, axis=-1)
    return (((a + b) + c) + d) * 0.25


def hc(h, x):
    norm = h.hc_norm(x)
    act, _, gate = lib._qwen4_hyper_pointwise(4, 2048)
    mixed = mix4(h.input_mix_weight_up(act(h.input_mix_weight_down(norm))), norm)
    return (
        mixed,
        x,
        gate(lib._row_invariant_quantized_projection(h.block_inject_weight, norm)),
    )


class _Fused(_View):
    def __contains__(self, name):
        return name in self.base

    def __call__(self, hidden_states, input_ids, mask, cache, position_ids):
        layer = self.base
        x = hidden_states
        if "ple" in layer:
            x = x + layer.ple(x, input_ids, cache, mask)
        for i, h in enumerate(
            (layer.attn_hyper_connection, layer.mlp_hyper_connection)
        ):
            m, x, g = hc(h, x)
            if i:
                branch = layer.mlp(m)
            elif layer.is_linear:
                branch = layer.linear_attn(m, mask=mask, cache=cache)
            else:
                branch = layer.self_attn(
                    m, mask=mask, cache=cache, position_ids=position_ids
                )
            x = lib._qwen4_inject(branch, x, g)
        return x


class _Host(_View):
    def __init__(self, e):
        super().__init__(e)
        if e.context_len != 2 or e.heads_per_ngram != 8:
            raise ValueError("unsupported PLE layout")
        self.mult = np.asarray(e.layer_multipliers)
        self.sizes = np.asarray(e.ngram_heads_vocab_sizes)
        self.start = np.asarray(e.ngram_heads_offsets)

    def __call__(self, input_ids, cache):
        if input_ids.shape[0] != 1 or cache is None or cache.history_capacity:
            raise ValueError("expected single-sequence PLE without speculative history")
        prev = (
            np.full((1, 2), self.eos_token_id, np.int64)
            if cache[3] is None
            else np.asarray(cache[3])
        )
        h = np.concatenate([prev, np.asarray(input_ids)], axis=1, dtype=np.int64)
        cache.update_window(3, mx.array(h), 2)
        a, b, c = h[:, 2:], h[:, 1:-1], h[:, :-2]
        pair = (a * self.mult[0]) ^ (b * self.mult[1])
        triple = pair ^ (
            np.where(b == self.eos_token_id, self.eos_token_id, c) * self.mult[2]
        )
        ids = np.concatenate(
            [pair[..., None] % self.sizes[:8], triple[..., None] % self.sizes[8:]],
            axis=-1,
        )
        return self.ngram_embedding(ids + self.start).reshape(1, -1, 2048)


class FP16Replay(Qwen4MLX):
    """One adapter per episode. Keep only the two most recent image prefixes."""

    prior = None

    def ask(self, image, prompt, maxout):
        if self.prior and self.prior[0][:2] == (
            hashlib.sha256(image.tobytes()).hexdigest(),
            image.size,
        ):
            self.cached, self.prior = self.prior, self.cached
        current = self.cached
        result = super().ask(image, prompt, maxout)
        if not result["hit"]:
            self.prior = current
        return result

    def _prefill(self, ids, cut, embeddings, positions, delta):
        cache = self.lm.make_cache()
        self.lm(
            ids[:, :cut],
            inputs_embeds=embeddings[:, :cut, :],
            position_ids=positions[..., :cut],
            rope_deltas=delta,
            cache=cache,
            skip_logits=True,
        )
        state = [c.state for c in cache]
        mx.async_eval(*(v for _, v in self.flatten(state) if isinstance(v, mx.array)))
        return state, delta
