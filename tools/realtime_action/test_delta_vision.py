"""Synthetic replay tests. Optional MLX checks initialize a tiny random tower locally."""

import importlib.util
import unittest
from unittest.mock import Mock, patch

from PIL import Image

if importlib.util.find_spec("numpy"):
    import numpy as np

    from .experiments import replay
    from .experiments.delta_vision import Budget, DeltaEncoder, Work, _patches, _plan
    from .streaming.feed import Frame, Halt
else:
    np = None


@unittest.skipIf(np is None, "requires NumPy")
class Planning(unittest.TestCase):
    def setUp(self):
        self.anchor = np.zeros((64, 96, 3), dtype=np.uint8)
        self.rgb = self.anchor.copy()
        self.budget = Budget(token_fraction=0.5, pixel_fraction=0.1, max_updates=2)

    def plan(self, updates=0, refresh=False):
        return _plan(self.rgb, self.anchor, updates, self.budget, refresh)

    def test_single_pixel_and_boundary(self):
        self.rgb[31, 31, 2] = 1
        self.rgb[32, 32, 1] = 1
        self.rgb[63, 95] = 255
        work, active = self.plan()
        self.assertEqual(active.tolist(), [0, 4, 5])
        self.assertEqual((work.pixels, work.computed, work.total), (3, 3, 6))
        self.assertTrue(work.approximate)
        self.rgb[0, 64] = 1
        work, active = self.plan()
        self.assertIsNone(active)
        self.assertEqual((work.mode, work.computed), ("tokens", 6))

    def test_pixel_budget_and_age(self):
        self.rgb[:32, :32] = 1
        self.assertEqual(self.plan()[0].mode, "pixels")
        self.rgb[:] = 0
        self.assertEqual(self.plan(2)[0].mode, "identical")
        self.rgb[0, 0] = 1
        self.assertEqual(self.plan(1)[0].updates, 2)
        self.assertEqual(self.plan(2)[0].mode, "period")
        self.assertEqual(self.plan(refresh=True)[0].mode, "refresh")
        self.assertEqual(_plan(self.rgb, None, 0, self.budget, False)[0].mode, "start")

    def test_patch_order_and_duplicate_time_axis(self):
        rng = np.random.default_rng(0)
        rgb = rng.integers(0, 256, self.rgb.shape, dtype=np.uint8)
        full = _patches(rgb, None).reshape(6, 4, 3, 2, 16, 16)
        np.testing.assert_array_equal(full[:, :, :, 0], full[:, :, :, 1])
        sparse = _patches(rgb, np.array([1, 3, 5]))
        np.testing.assert_array_equal(sparse, full[[1, 3, 5]].reshape(-1, 1536))
        corner = rgb[48:, 64:80].astype(np.float32) / 127.5 - 1
        np.testing.assert_array_equal(full[5, 2, :, 0], corner.transpose(2, 0, 1))

    def test_invalid_budget(self):
        for args in (
            {"token_fraction": -1},
            {"pixel_fraction": float("nan")},
            {"max_updates": -1},
            {"max_updates": 0.5},
        ):
            with self.subTest(args=args), self.assertRaises(ValueError):
                Budget(**args)


@unittest.skipIf(np is None, "requires NumPy")
class ReplayBoundary(unittest.TestCase):
    def test_recovery_uses_only_prior_observations(self):
        click = {"op": "CLICK", "observed": "0"}
        self.assertFalse(replay._recovering([]))
        self.assertFalse(replay._recovering([click]))
        self.assertFalse(replay._recovering([click, dict(click, observed="1")]))
        self.assertTrue(replay._recovering([click, click]))
        for op in ("WAIT", "VETO"):
            self.assertTrue(replay._recovering([dict(click, op=op)]))

    def test_refresh_cannot_hit_a_sparse_prefix(self):
        provider = object.__new__(replay._Provider)
        provider.encoder = Mock()
        provider.cached = object()
        provider.work = Work("delta", 100, 1, 1, 1, 1)
        provider.begin(2, False, False)
        self.assertIsNotNone(provider.cached)
        provider.begin(3, False, True)
        self.assertIsNone(provider.cached)
        provider.cached = object()
        provider.work = Work("start", 100, 100, 102400, 100, 0)
        provider.begin(4, False, True)
        self.assertIsNotNone(provider.cached)
        provider.begin(5, True, False)
        self.assertIsNone(provider.cached)
        self.assertIsNone(provider.work)
        provider.encoder.reset.assert_called_once()

    def test_same_actor_in_replay_and_foreground_invalidation(self):
        guide = "Read the number.\nClick the next digit or wait."
        im = Image.new("RGB", (100, 100))
        history = [{"op": "WAIT", "observed": "0"}]
        with patch.object(replay, "_Provider") as make:
            p = make.return_value
            p.work = Work("delta", 100, 1, 1, 1, 1)
            p.refresh = False
            p.vision_ms, p.language_ms = 1.0, 2.0
            p.ask.side_effect = [
                dict(frame="a", ntokens=1, raw=raw, hit=i > 0)
                for i, raw in enumerate(["0", "CLICK 1", "500,500", "0", "WAIT"])
            ] + [dict(frame="wrong", ntokens=1, raw="0")]
            r = replay.DecisionReplay(
                Mock(), guide, budget=Budget(), refresh_on_recovery=True
            )

        def frame(seq, identity=(1,)):
            return Frame(seq, 0, 0, im, identity, "a", {})

        a = r.propose(frame(1), [])
        self.assertEqual(a["point"], (50, 50))
        self.assertEqual(a["action"]["op"], "CLICK")
        self.assertTrue(a["approximate"])
        self.assertFalse(a["prefix_hit"])
        p.begin.assert_called_with(1, True, False)
        with self.assertRaises(ValueError):
            r.propose(frame(1), history)
        b = r.propose(frame(4), history)
        p.begin.assert_called_with(4, False, True)
        self.assertIsNone(b["point"])
        self.assertTrue(b["prefix_hit"])
        with self.assertRaisesRegex(Halt, "MODEL_FRAME_MISMATCH"):
            r.propose(frame(5, (2,)), [])
        p.begin.assert_called_with(5, True, False)


@unittest.skipUnless(
    np is not None
    and importlib.util.find_spec("mlx")
    and importlib.util.find_spec("mlx_vlm"),
    "requires the local MLX-VLM environment",
)
class VisionReplay(unittest.TestCase):
    def setUp(self):
        import mlx.core as mx
        from mlx_vlm.models.qwen4_exp.config import VisionConfig
        from mlx_vlm.models.qwen4_exp.vision import VisionModel

        self.mx = mx
        self.tower = VisionModel(
            VisionConfig(
                depth=2,
                hidden_size=128,
                intermediate_size=256,
                out_hidden_size=64,
                num_heads=2,
                patch_size=16,
                num_position_embeddings=64,
            )
        )
        self.tower.set_dtype(mx.bfloat16)
        self.tower.eval()
        self.size = (96, 64)
        self.image = Image.new("RGB", self.size, "blue")
        self.encoder = DeltaEncoder(
            self.tower, self.size, budget=Budget(token_fraction=0.5)
        )

    def test_native_parity_and_immutable_anchor(self):
        mx = self.mx

        def dense(im):
            data = mx.array(_patches(np.asarray(im), None)).astype(mx.bfloat16)
            return self.tower(data, mx.array([[1, 4, 6]]))[0]

        enc = self.encoder
        first, work = enc.encode(self.image, stream="a", seq=1)
        self.assertEqual(work.mode, "start")
        self.assertTrue(mx.array_equal(first, dense(self.image)).item())
        changed = self.image.copy()
        changed.paste("red", (64, 32, 74, 42))
        sparse, work = enc.encode(changed, stream="a", seq=3)
        self.assertTrue(work.approximate)
        self.assertTrue(mx.array_equal(first[:-1], sparse[:-1]).item())
        self.assertFalse(mx.array_equal(first[-1], sparse[-1]).item())
        all_active, _ = enc._forward(np.asarray(changed), np.arange(6, dtype=np.int32))
        self.assertTrue(mx.array_equal(all_active, dense(changed)).item())
        restored, work = enc.encode(self.image, stream="a", seq=4)
        self.assertEqual(work.mode, "identical")
        self.assertTrue(mx.array_equal(restored, dense(self.image)).item())
        repeated, _ = enc.encode(changed, stream="a", seq=5)
        self.assertTrue(mx.array_equal(sparse, repeated).item())

    def test_stream_boundaries_and_invalid_inputs(self):
        encode = self.encoder.encode
        encode(self.image, stream="a", seq=7)
        with self.assertRaises(ValueError):
            encode(self.image, stream="a", seq=6)
        with self.assertRaises(ValueError):
            encode(self.image.convert("L"), stream="a", seq=8)
        self.assertEqual(encode(self.image, stream="b", seq=1)[1].mode, "start")
        resized = self.image.resize((192, 128))
        self.assertEqual(encode(resized, stream="b", seq=2)[1].mode, "start")
        self.encoder.reset()
        self.assertEqual(encode(resized, stream="b", seq=1)[1].mode, "start")
        self.tower.train()
        with self.assertRaises(ValueError):
            DeltaEncoder(self.tower, self.size, budget=Budget())
