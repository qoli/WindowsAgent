"""Offline Qwen4Exp vision replay on MLX. Sparse outputs are approximate.

One encoder owns one full-frame anchor. No generated text, language-model
state, screen capture, target selection or input dispatch lives here.
"""

from __future__ import annotations

from dataclasses import dataclass

import numpy as np
from PIL import Image


@dataclass(frozen=True)
class Budget:
    token_fraction: float = 0.01
    pixel_fraction: float = 0.025
    max_updates: int = 8

    def __post_init__(self):
        for fraction in (self.token_fraction, self.pixel_fraction):
            if not 0 <= fraction <= 1:
                raise ValueError("fractions must be in [0, 1]")
        if type(self.max_updates) is not int or self.max_updates < 0:
            raise ValueError("expected a nonnegative update limit")


@dataclass(frozen=True)
class Work:
    mode: str
    total: int
    changed: int
    pixels: int
    computed: int
    updates: int

    @property
    def approximate(self):
        return self.mode == "delta"


def _plan(rgb, anchor, updates, budget, refresh):
    """Compare the model input to the last *full* image, never a sparse output."""
    h, w, _ = rgb.shape
    total = h * w // 1024
    if anchor is None:
        return Work("start", total, total, h * w, total, 0), None
    changed = np.any(rgb != anchor, axis=2)
    pixels = int(np.count_nonzero(changed))
    if not pixels:
        return Work("identical", total, 0, 0, 0, updates), None
    groups = changed.reshape(h // 32, 32, w // 32, 32).any(axis=(1, 3))
    active = np.flatnonzero(groups).astype(np.int32)
    count = len(active)
    if refresh:
        mode = "refresh"
    elif count == total or count > budget.token_fraction * total:
        mode = "tokens"
    elif pixels > budget.pixel_fraction * h * w:
        mode = "pixels"
    elif updates >= budget.max_updates:
        mode = "period"
    else:
        return Work("delta", total, count, pixels, count, updates + 1), active
    return Work(mode, total, count, pixels, total, 0), None


def _patches(rgb, active):
    """Keep all four 16x16 patches per merger token in native order."""
    h, w, _ = rgb.shape
    patches = rgb.reshape(h // 32, 2, 16, w // 32, 2, 16, 3)
    patches = patches.transpose(0, 3, 1, 4, 6, 2, 5)
    if active is not None:
        patches = patches[active // (w // 32), active % (w // 32)]
    values = patches.astype(np.float32) / 127.5 - 1
    return np.repeat(values[..., None, :, :], 2, axis=-3).reshape(-1, 1536)


def _replace_columns(original, indices, values):
    # MLX assignment rebinds the array. Preserve the full anchor for A -> B -> C.
    result = original[:]
    result[:, indices] = values
    return result


class DeltaEncoder:
    """Single-threaded replay for a fixed, evaluated BF16 Qwen4Exp tower.

    Change stream when the episode or foreground identity changes. Sequence
    numbers may skip producer frames but must increase within the stream.
    """

    def __init__(self, tower, size: tuple[int, int], *, budget: Budget):
        import mlx.core as mx
        from mlx_vlm.models.base import ensure_fused_sdpa
        from mlx_vlm.models.qwen3_vl.vision import apply_rotary_pos_emb_vision
        from mlx_vlm.models.qwen4_exp.vision import VisionModel

        w, h = size
        if min(w, h) <= 0 or w % 32 or h % 32:
            raise ValueError("expected positive multiples of 32")
        if not isinstance(tower, VisionModel):
            raise TypeError("expected mlx-vlm Qwen4Exp VisionModel")
        cfg = tower.config
        if (
            (cfg.in_channels, cfg.patch_size, cfg.temporal_patch_size) != (3, 16, 2)
            or cfg.spatial_merge_size != 2
            or cfg.deepstack_visual_indexes
            or tower.patch_embed.proj.weight.dtype != mx.bfloat16
            or tower.training
        ):
            raise ValueError("unsupported Qwen4Exp vision configuration")
        self.mx = mx
        self._attention = ensure_fused_sdpa
        self._rotate = apply_rotary_pos_emb_vision
        self.tower, self.size, self.budget = tower, size, budget
        grid = mx.array([[1, h // 16, w // 16]])
        self._position = tower.fast_pos_embed_interpolate(grid)
        self._rotary = tower.rot_pos_emb(grid)
        self.reset()

    def reset(self):
        self._scope = self._seq = self._rgb = self._features = None
        self._bank = ()
        self._updates = 0

    def encode(self, image: Image.Image, *, stream: str, seq: int, refresh=False):
        if image.mode != "RGB" or not isinstance(stream, str) or not stream:
            raise ValueError("expected an RGB image and a stream identifier")
        if type(seq) is not int or seq < 0:
            raise ValueError("invalid sequence number")
        scope = stream, image.size
        if scope != self._scope:
            self.reset()
        elif seq <= self._seq:
            raise ValueError("out-of-order frame")
        rgb = np.asarray(image.resize(self.size, Image.Resampling.LANCZOS))
        work, indices = _plan(rgb, self._rgb, self._updates, self.budget, refresh)
        if work.mode == "identical":
            features = self._features
        else:
            features, bank = self._forward(rgb, indices)
            # Commit only after every dependent array has materialized.
            self.mx.eval(features, *(x for pair in bank for x in pair))
            if not work.approximate:
                self._rgb, self._features, self._bank = rgb, features, bank
        self._scope, self._seq, self._updates = scope, seq, work.updates
        return features[:], work

    def _forward(self, rgb, active):
        mx = self.mx
        pos, theta = self._position, self._rotary
        if active is not None:
            merged = mx.array(active)
            patches = (merged[:, None] * 4 + mx.arange(4)).reshape(-1)
            pos, theta = pos[patches], theta[patches]
        pixels = mx.array(_patches(rgb, active)).astype(mx.bfloat16)
        x = self.tower.patch_embed(pixels) + pos
        n = x.shape[0]
        bank = []
        for i, block in enumerate(self.tower.blocks):
            attn = block.attn
            qkv = attn.qkv(block.norm1(x)).reshape(n, 3, attn.num_heads, -1)
            q, k, v = mx.split(qkv.transpose(1, 0, 2, 3), 3)
            q = self._rotate(q[None], theta)[0]
            k = self._rotate(k[None], theta)[0]
            if active is None:
                bank.append((k, v))
            else:
                # Active queries see the entire screen. Inactive K/V and
                # outputs stay frozen even though global attention can change them.
                prev_k, prev_v = self._bank[i]
                k = _replace_columns(prev_k, patches, k)
                v = _replace_columns(prev_v, patches, v)
            y = self._attention(
                q.transpose(0, 2, 1, 3),
                k.transpose(0, 2, 1, 3),
                v.transpose(0, 2, 1, 3),
                attn.scale,
            )
            x = x + attn.proj(y.transpose(0, 2, 1, 3).reshape(n, -1))
            x = x + block.mlp(block.norm2(x))
        result = self.tower.merger(x)
        if active is None:
            return result, tuple(bank)
        output = self._features[:]
        output[merged] = result
        return output, ()
