"""Optional on-device regression tests. No downloads or recorded screens."""

import importlib.util
import unittest
from types import SimpleNamespace
from unittest.mock import patch

from .experiments import metal_prefill as trial


class MetalBoundary(unittest.TestCase):
    def test_require_an_explicit_experiment_and_the_tested_stack(self):
        with self.assertRaisesRegex(ValueError, "control"):
            trial.metal_prefill_model(None, gated_delta=False, experts=False)
        with patch.object(trial, "version", return_value="other"):
            with self.assertRaisesRegex(ValueError, "MLX"):
                trial.metal_prefill_model(None, gated_delta=True, experts=False)


@unittest.skipUnless(
    importlib.util.find_spec("mlx") and importlib.util.find_spec("mlx_vlm"),
    "requires the optional MLX-VLM environment",
)
class MetalParity(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        import mlx.core as mx

        if (
            trial.version("mlx") != "0.33.0"
            or trial.version("mlx-vlm") != "0.8.6"
            or not mx.metal.is_available()
            or mx.device_info()["device_name"] != "Apple M2 Ultra"
        ):
            raise unittest.SkipTest("requires the M2 Ultra replay stack")
        cls.mx = mx

    def assert_bits(self, a, b):
        mx = self.mx
        self.assertEqual((a.shape, a.dtype), (b.shape, b.dtype))
        self.assertTrue(mx.array_equal(a.view(mx.uint8), b.view(mx.uint8)).item())

    def test_delta_keeps_convolution_and_recurrent_state(self):
        for dtype in (self.mx.bfloat16, self.mx.float16):
            with self.subTest(dtype=dtype):
                self.check_delta(dtype)

    def check_delta(self, dtype):
        from mlx_vlm.models.cache import ArraysCache
        from mlx_vlm.models.qwen4_exp.language import Qwen4ExpGatedDeltaNet

        mx = self.mx
        layer = Qwen4ExpGatedDeltaNet(
            SimpleNamespace(
                hidden_size=2048,
                linear_num_value_heads=32,
                linear_num_key_heads=16,
                linear_key_head_dim=128,
                linear_value_head_dim=128,
                linear_conv_kernel_dim=4,
                rms_norm_eps=1e-6,
                output_gate_type="sigmoid",
            )
        )
        layer.set_dtype(dtype)
        layer.eval()
        candidate = trial._Delta(layer)
        a, b = ArraysCache(2), ArraysCache(2)
        for n in (27, 118, 2, 1, 31):
            with self.subTest(length=n):
                x = mx.random.normal((1, n, 2048), dtype=dtype)
                self.assert_bits(layer(x, cache=a), candidate(x, cache=b))
                self.assert_bits(a[0], b[0])
                self.assert_bits(a[1], b[1])

        with self.assertRaisesRegex(ValueError, "unpadded"):
            candidate(x, cache=ArraysCache(2, left_padding=[1]))
        with self.assertRaisesRegex(ValueError, "unpadded"):
            candidate(x, mask=mx.ones((1, n)), cache=b)
        b[1] = b[1].astype(mx.bfloat16)
        with self.assertRaisesRegex(ValueError, "recurrent"):
            candidate(x, cache=b)

    def test_projection_routing_and_sum_on_both_sides_of_dispatch(self):
        for dtype in (self.mx.bfloat16, self.mx.float16):
            with self.subTest(dtype=dtype):
                self.check_moe(dtype)

    def check_moe(self, dtype):
        import mlx.nn as nn
        from mlx_vlm.models.qwen4_exp.language import Qwen4ExpSparseMoeBlock

        mx = self.mx
        # Quantize a small bank and repeat the packed rows to build the
        # full layout without allocating 256 uncompressed experts.
        block = Qwen4ExpSparseMoeBlock(
            SimpleNamespace(
                hidden_size=2048,
                num_experts=4,
                num_experts_per_tok=8,
                moe_intermediate_size=512,
                shared_expert_intermediate_size=64,
                norm_topk_prob=True,
            )
        )
        block.gate = nn.Linear(2048, 256, bias=False)
        block.set_dtype(dtype)
        switch = block.switch_mlp
        block.num_experts = switch.num_experts = 256
        for name in ("up_proj", "gate_proj", "down_proj"):
            layer = getattr(switch, name).to_quantized(group_size=64, bits=4)
            for key in ("weight", "scales", "biases"):
                layer[key] = mx.tile(layer[key], (64, 1, 1))
            setattr(switch, name, layer)
        block.eval()
        candidate = trial._Experts(block)
        for n in (1, 8, 9, 27, 118, 127, 128, 129, 450):
            with self.subTest(length=n):
                x = mx.random.normal((1, n, 2048), dtype=dtype)
                self.assert_bits(block(x), candidate(x))

        # All tied router scores still use the native partition and order.
        block.gate.weight = mx.zeros_like(block.gate.weight)
        self.assert_bits(block(x[:, :31]), candidate(x[:, :31]))
        with self.assertRaisesRegex(ValueError, "BF16"):
            candidate(x.astype(mx.float32))
        with self.assertRaisesRegex(ValueError, "one BF16"):
            candidate(mx.stack([x[0], x[0]]))
        switch.up_proj.group_size = 32
        with self.assertRaisesRegex(ValueError, "affine Q4"):
            trial._Experts(block)
        block.top_k = 4
        with self.assertRaisesRegex(ValueError, "routing"):
            trial._Experts(block)

    def test_fp16_replay_retains_only_two_image_prefixes(self):
        import hashlib
        from PIL import Image
        from .experiments.fp16_replay import FP16Replay, Qwen4MLX

        adapter = object.__new__(FP16Replay)
        adapter.cached = None

        def lookup(self, image, prompt, maxout):
            key = (hashlib.sha256(image.tobytes()).hexdigest(), image.size, (42,))
            hit = self.cached is not None and self.cached[0] == key
            self.cached = (key, None)
            return {"hit": hit}

        with patch.object(Qwen4MLX, "ask", lookup):
            hits = [
                adapter.ask(Image.new("RGB", (2, 2), color), "new prompt", 1)["hit"]
                for color in ("red", "blue", "red", "green", "blue")
            ]
        self.assertEqual(hits, [False, False, True, False, False])

    def test_fp16_rejects_long_context_and_overflow(self):
        import mlx.nn as nn
        from .experiments.fp16_replay import _Short, fp16_model

        mx = self.mx
        short = _Short(None)
        with self.assertRaisesRegex(ValueError, "short prefill"):
            short.select(mx.zeros((1, 2, 1)), SimpleNamespace(offset=2047), None)
        model = nn.Linear(2, 2, bias=False)
        model.weight = mx.full((2, 2), 1e6, dtype=mx.bfloat16)
        model.eval()
        with self.assertRaisesRegex(ValueError, "FP16 range"):
            fp16_model(model)
        self.assertEqual(model.weight.dtype, mx.bfloat16)
