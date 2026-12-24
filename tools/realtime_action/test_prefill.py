"""Offline tests with tiny randomly initialized Qwen4Exp layers. No checkpoint."""

import importlib.util
import unittest
from types import SimpleNamespace
from unittest.mock import Mock, patch

if importlib.util.find_spec("numpy"):
    import numpy as np

    from .experiments import prefill
else:
    np = None


@unittest.skipIf(np is None, "requires NumPy")
class PrefillBoundary(unittest.TestCase):
    def test_explicit_compatible_trial(self):
        with self.assertRaisesRegex(ValueError, "native control"):
            prefill.prefill_model(None, trim_qsa=False, pack_ple=False)
        with patch.object(prefill, "version", return_value="unknown"):
            with self.assertRaisesRegex(ValueError, "MLX"):
                prefill.prefill_model(None, trim_qsa=True, pack_ple=False)
        with self.assertRaises(ValueError):
            prefill._ShortIndexer(SimpleNamespace(compress_ratio=4, block_topk=16))

    def test_grouping_preserves_positions_and_duplicates(self):
        for count in (16, 32, 48, 512):
            shards = np.arange(count) * 3 % 7
            visited = np.zeros_like(shards)
            for positions, shard in prefill._row_groups(shards):
                self.assertTrue(np.all(shards[positions] == shard))
                visited[positions] += 1
            np.testing.assert_array_equal(visited, 1)


@unittest.skipUnless(
    np is not None
    and importlib.util.find_spec("mlx")
    and importlib.util.find_spec("mlx_vlm"),
    "requires the local MLX-VLM environment",
)
class PrefillReplay(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        import mlx.core as mx
        import mlx.nn as nn
        from mlx_vlm.models.qwen4_exp import (
            Model,
            ModelConfig,
            TextConfig,
            VisionConfig,
        )

        cls.mx = mx
        text = TextConfig(
            model_type="qwen4_exp",
            hidden_size=256,
            num_hidden_layers=2,
            num_attention_heads=2,
            num_key_value_heads=1,
            full_attention_interval=2,
            linear_num_value_heads=2,
            linear_num_key_heads=2,
            linear_key_head_dim=64,
            linear_value_head_dim=64,
            linear_conv_kernel_dim=4,
            num_experts=4,
            num_experts_per_tok=2,
            shared_expert_intermediate_size=64,
            moe_intermediate_size=64,
            rms_norm_eps=1e-6,
            vocab_size=128,
            max_position_embeddings=4096,
            ple_layer_ids=[1],
            ple_embed_dim=2048,
            ngram_vocab_size_base=37,
            split_ngram_parts=5,
            eos_token_id=2,
        )
        vision = VisionConfig(
            depth=1,
            hidden_size=128,
            intermediate_size=256,
            out_hidden_size=256,
            num_heads=2,
            patch_size=16,
            num_position_embeddings=64,
        )
        cls.model = Model(ModelConfig(text, vision, "qwen4_exp"))
        cls.model.set_dtype(mx.bfloat16)
        cls.table = cls.model.language_model.model.layers[
            0
        ].ple.ple_embedding.ngram_embedding
        cls.table.shards = [
            nn.QuantizedEmbedding.from_embedding(s, group_size=32, bits=4)
            for s in cls.table.shards
        ]
        cls.model.eval()

    def test_native_lookup_parity_from_decode_to_long_prefix(self):
        mx = self.mx
        table = self.table
        lookup = prefill._PackedRows(table)
        edges = [i for end in table.shard_offsets[1:-1] for i in (end - 1, end)]
        for n in (1, 2, 3, 450):
            rows = np.resize([0, table.shard_offsets[-1] - 1, 0, *edges], (1, n, 16))
            ids = mx.array(rows)
            actual = lookup(ids)
            self.assertEqual(actual.dtype, mx.bfloat16)
            self.assertTrue(mx.array_equal(actual, table(ids)).item())
        self.assertTrue(
            all(not v.flags.writeable for views in lookup.views.values() for v in views)
        )

    def test_bad_table_or_indices(self):
        mx = self.mx
        lookup = prefill._PackedRows(self.table)
        for ids in (
            mx.zeros((2, 4, 16), mx.int32),
            mx.zeros((1, 1, 8), mx.int32),
            mx.zeros((1, 1, 16)),
            mx.full((1, 1, 16), -1),
            mx.full((1, 1, 16), self.table.shard_offsets[-1]),
        ):
            with self.assertRaises(ValueError):
                lookup(ids)
        with self.assertRaisesRegex(ValueError, "quantization"):
            prefill._PackedRows(
                SimpleNamespace(dims=128, shards=[None], shard_offsets=(0, 1))
            )

    def test_causal_prefix_tail_and_alignment(self):
        mx = self.mx
        base = Mock(compress_ratio=4, block_topk=512)
        indexer = prefill._ShortIndexer(base)
        for n in (2, 4, 32, 33, 36, 118, 450, 528, 2048):
            counts = mx.arange(1, n + 1, dtype=mx.int32)[None] // 4
            slots = mx.arange(512, dtype=mx.int32)
            native = mx.where(slots < counts[..., None], slots, -1)
            base.select.return_value = SimpleNamespace(
                complete_counts=counts,
                key_len=n,
                zero_padding=True,
                selected_blocks=native,
            )
            trial = indexer.select(mx.zeros((1, n, 1)), None, None).selected_blocks
            removed = 512 - trial.shape[-1]
            self.assertEqual(removed * 4 % 32, 0)
            self.assertEqual(trial.shape[-1], max(8, (n // 4 + 7) // 8 * 8))
            full = mx.pad(trial, [(0, 0), (0, 0), (removed, 0)], constant_values=-1)
            self.assertTrue(mx.array_equal(full, mx.sort(native)).item())

    def test_decode_and_unsupported_selection(self):
        mx = self.mx
        base = Mock(compress_ratio=4, block_topk=512)
        indexer = prefill._ShortIndexer(base)
        base.select.return_value = None
        self.assertIsNone(indexer.select(mx.zeros((1, 1, 1)), None, None))
        self.assertIs(indexer.select_from_projected, base.select_from_projected)
        for n, unpadded in ((2049, True), (32, False)):
            base.select.return_value = SimpleNamespace(key_len=n, zero_padding=unpadded)
            with self.assertRaises(ValueError):
                indexer.select(mx.zeros((1, 3, 1)), None, None)
        with self.assertRaises(ValueError):
            indexer.select(mx.zeros((2, 3, 1)), None, None)

    def test_independent_model_and_native_prefill_and_decode_logits(self):
        mx = self.mx
        original = self.model.language_model
        indexer = original.model.layers[1].self_attn.indexer
        ids = mx.arange(57, dtype=mx.int32)[None]
        pos = mx.broadcast_to(ids[None], (3, 1, 57))

        def output(lm):
            cache = lm.make_cache()
            lm(ids[:, :39], position_ids=pos[..., :39], cache=cache, skip_logits=True)
            prefix = lm(
                ids[:, 39:], position_ids=pos[..., 39:], cache=cache, logits_to_keep=1
            ).logits
            token = mx.argmax(prefix[:, -1:, :], axis=-1).astype(mx.int32)
            decoded = lm(
                token, position_ids=pos[..., -1:] + 1, cache=cache, logits_to_keep=1
            ).logits
            return mx.concatenate([prefix, decoded], axis=1)

        expected = output(original)
        for trim, pack in ((True, False), (False, True), (True, True)):
            model = prefill.prefill_model(self.model, trim_qsa=trim, pack_ple=pack)
            candidate = model.language_model
            self.assertIsNot(candidate, original)
            self.assertIs(candidate.model.embed_tokens, original.model.embed_tokens)
            self.assertEqual(
                isinstance(
                    candidate.model.layers[1].self_attn.indexer, prefill._ShortIndexer
                ),
                trim,
            )
            self.assertEqual(
                isinstance(
                    candidate.model.layers[0].ple.ple_embedding.ngram_embedding,
                    prefill._PackedRows,
                ),
                pack,
            )
            self.assertIs(self.model.language_model, original)
            self.assertIs(original.model.layers[1].self_attn.indexer, indexer)
            self.assertIs(
                original.model.layers[0].ple.ple_embedding.ngram_embedding, self.table
            )
            self.assertTrue(mx.array_equal(output(candidate), expected).item())
