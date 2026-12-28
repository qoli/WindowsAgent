"""Optional Qwen4 MLX adapter. The Harness owns loading, weights and the matching tokenizer.

This targets the Qwen4Exp visual prefix, mRoPE and cache API. Do not use it as
a generic adapter for a different model. There is no network or provider fallback.
"""

from __future__ import annotations

import hashlib

from PIL import Image

from .feed import Halt, ms


class Qwen4MLX:
    def __init__(
        self, model, tokenizer, *, eos_ids, vision_end_id: int, size: tuple[int, int]
    ):
        import mlx.core as mx
        import numpy as np
        from mlx.utils import tree_flatten

        w, h = size
        if min(w, h) <= 0 or w % 32 or h % 32 or not eos_ids:
            raise ValueError(
                "expected a positive multiple of 32 and explicit EOS tokens"
            )
        self.mx, self.np, self.flatten = mx, np, tree_flatten
        self.model = model
        self.lm = model.language_model
        self.tokenizer = tokenizer
        self.eos = frozenset(eos_ids)
        self.size = size
        self.vision_end = vision_end_id
        self.base = (
            "<|im_start|>system\nReasoning effort is set to off.<|im_end|>\n"
            "<|im_start|>user\n<|vision_start|>"
            + "<|image_pad|>" * (w * h // 1024)
            + "<|vision_end|>"
        )
        self.cached = None

    def fresh(self) -> Qwen4MLX:
        """Share only the loaded weights and tokenizer. Start with no cached prefix."""
        return Qwen4MLX(
            self.model,
            self.tokenizer,
            eos_ids=self.eos,
            vision_end_id=self.vision_end,
            size=self.size,
        )

    def _prefix(self, image, ids, cut):
        mx, np = self.mx, self.np
        w, h = self.size
        rgb = np.asarray(
            image.resize(self.size, Image.Resampling.LANCZOS), dtype=np.float32
        )
        patches = (rgb / 127.5 - 1).reshape(h // 32, 2, 16, w // 32, 2, 16, 3)
        patches = patches.transpose(0, 3, 1, 4, 6, 2, 5)
        pixels = mx.array(
            np.repeat(patches[..., None, :, :], 2, axis=-3).reshape(-1, 1536)
        )
        grid = mx.array([[1, h // 16, w // 16]])
        em = self.model.get_input_embeddings(
            ids, pixels, image_grid_thw=grid, mask=mx.ones_like(ids)
        )
        return self._prefill(
            ids, cut, em.inputs_embeds, em.position_ids, em.rope_deltas
        )

    def _prefill(self, ids, cut, embeddings, positions, delta):
        """Always rebuild the complete language state for new visual features."""
        mx = self.mx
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
        mx.eval(*(v for _, v in self.flatten(state) if isinstance(v, mx.array)))
        mx.synchronize()
        return state, delta

    def ask(self, image: Image.Image, prompt: str, maxout: int) -> dict:
        begin = ms()
        if "<|" in prompt or "|>" in prompt:
            raise Halt("SPECIAL_TOKEN_IN_REQUEST")
        mx = self.mx
        stamp = hashlib.sha256(image.tobytes()).hexdigest()
        text = (
            self.base
            + "\n"
            + prompt
            + "<|im_end|>\n<|im_start|>assistant\n<think></think>"
        )
        seq = self.tokenizer.encode(text, parse_special=True)
        ids = mx.array([seq])
        cut = seq.index(self.vision_end) + 1
        key = stamp, image.size, tuple(seq[:cut])
        hit = self.cached is not None and self.cached[0] == key
        if not hit:
            self.cached = None
            self.cached = key, self._prefix(image, ids, cut)
        state, delta = self.cached[1]
        vision = ms()
        # Each call branches from the same *image-only* prefix. Never reuse prior generated text.
        cache = self.lm.make_cache()
        for slot, value in zip(cache, state, strict=True):
            slot.state = value.copy() if isinstance(value, list) else value
        pos = mx.broadcast_to(
            mx.arange(cut, len(seq))[None, None, :] + delta, (3, 1, len(seq) - cut)
        )
        logits = self.lm(
            ids[:, cut:],
            position_ids=pos,
            rope_deltas=delta,
            cache=cache,
            logits_to_keep=1,
        ).logits
        tokens = []
        for i in range(maxout):
            token = int(mx.argmax(logits[0, -1]).item())
            if i == 0:
                first = ms()
            if token in self.eos:
                break
            tokens.append(token)
            pos = mx.broadcast_to(mx.array([[[len(seq) + i]]]) + delta, (3, 1, 1))
            logits = self.lm(
                mx.array([[token]]), cache=cache, position_ids=pos, logits_to_keep=1
            ).logits
        raw = self.tokenizer.decode(tokens)
        mx.synchronize()
        return dict(
            raw=raw,
            ntokens=len(tokens),
            model_ms=round(ms() - begin, 2),
            prefix_ms=round(vision - begin, 2),
            first_ms=round(first - begin, 2),
            hit=hit,
            full_size=image.size,
            model_size=self.size,
            frame=stamp,
        )
