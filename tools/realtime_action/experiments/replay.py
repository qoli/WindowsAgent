"""Compare the streaming actor on recorded RGB frames, without a Surface."""

from __future__ import annotations

from dataclasses import asdict

from ..streaming.actor import Actor
from ..streaming.feed import Frame, ms
from ..streaming.qwen4 import Qwen4MLX
from .delta_vision import Budget, DeltaEncoder


def _recovering(history):
    if not history:
        return False
    if history[-1]["op"] in {"WAIT", "VETO"}:
        return True
    return len(history) >= 2 and history[-1]["observed"] == history[-2]["observed"]


class _Provider(Qwen4MLX):
    def __init__(self, source, budget):
        super().__init__(
            source.model,
            source.tokenizer,
            eos_ids=source.eos,
            vision_end_id=source.vision_end,
            size=source.size,
        )
        self.encoder = DeltaEncoder(self.model.vision_tower, self.size, budget=budget)
        self.work = None

    def begin(self, seq, new_scope, refresh):
        self.seq, self.refresh = seq, refresh
        if new_scope:
            self.encoder.reset()
            self.cached = self.work = None
        elif refresh and self.work is not None and self.work.approximate:
            # An exact byte match against a *sparse* result is still approximate.
            self.cached = None
        self.vision_ms = self.language_ms = 0.0

    def _prefix(self, image, ids, cut):
        start = ms()
        features, self.work = self.encoder.encode(
            image, stream="replay", seq=self.seq, refresh=self.refresh
        )
        self.mx.synchronize()
        encoded = ms()
        self.vision_ms = encoded - start
        # All image tokens stay in native order, with the original mRoPE positions.
        cfg = self.model.config
        embeds, _ = self.model.merge_input_ids_with_image_features(
            features,
            self.lm.model.embed_tokens(ids),
            ids,
            cfg.image_token_index,
            cfg.video_token_index,
        )
        w, h = self.size
        grid = self.mx.array([[1, h // 16, w // 16]])
        positions, delta = self.lm.get_rope_index(
            ids, grid, None, self.mx.ones_like(ids)
        )
        result = self._prefill(ids, cut, embeds, positions, delta)
        self.language_ms = ms() - encoded
        return result


class DecisionReplay:
    """One immutable guide, one recording. No input or live controller API."""

    def __init__(
        self,
        source: Qwen4MLX,
        guide: str,
        *,
        budget: Budget,
        refresh_on_recovery: bool,
    ):
        self._provider = _Provider(source, budget)
        self._actor = Actor(self._provider)
        self._guide = guide
        self._recovery = refresh_on_recovery
        self._scope = None
        self._seq = -1

    def propose(self, frame: Frame, history: list) -> dict:
        """Supply only history from *before* this frame, shared with the baseline."""
        if type(frame.seq) is not int or frame.seq <= self._seq:
            raise ValueError("out-of-order frame")
        if not frame.identity or frame.image.mode != "RGB":
            raise ValueError("expected a bound RGB frame")
        scope = frame.identity, frame.image.size
        self._seq = frame.seq
        p = self._provider
        p.begin(
            frame.seq, scope != self._scope, self._recovery and _recovering(history)
        )
        self._scope = scope
        row = {"seq": frame.seq, "frame": frame.stamp}
        start = ms()
        action = self._actor.decide(frame, self._guide, history, row)
        point = None
        if action and action["target"]:
            point = self._actor.locate(frame, action["target"], row)
        row.update(
            action=action,
            point=point,
            total_ms=ms() - start,
            vision_ms=p.vision_ms,
            language_prefill_ms=p.language_ms,
            prefix_hit=row["policy"]["observation"]["hit"],
            refresh_requested=p.refresh,
            approximate=p.work.approximate,
            source_encoding=asdict(p.work),
        )
        return row
