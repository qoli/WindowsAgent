"""Offline prefill ablations for an evaluated Qwen4Exp model on Apple silicon.

Both switches preserve the input sequence. Neither reuses any hidden state
between different images. This uses private APIs of one specific MLX stack.
"""

from copy import copy
from importlib.metadata import version

import numpy as np


class _ShortIndexer:
    """Keep the native indexer's cache updates and every visible block."""

    def __init__(self, indexer):
        if indexer.compress_ratio != 4 or indexer.block_topk != 512:
            raise ValueError("expected QSA with 512 four-token blocks")
        self.base = indexer

    def __getattr__(self, name):
        # MLX-VLM's single-token verifier uses the projected indexer directly.
        return getattr(self.base, name)

    def select(self, x, cache, position_ids):
        import mlx.core as mx

        if x.shape[0] != 1:
            raise ValueError("expected one unpadded replay sequence")
        selection = self.base.select(x, cache, position_ids)
        if selection is None:  # Native single-token decode.
            return None
        if (
            not selection.zero_padding
            or selection.key_len > self.block_topk * self.compress_ratio
            or selection.selected_blocks.shape != (*x.shape[:2], self.block_topk)
        ):
            raise ValueError("expected unpadded QSA with at most 2048 keys")

        # Here top-k includes *all* complete blocks. The Metal kernel sorts
        # them to [-1, ..., -1, 0, ..., complete-1] and processes tokens in
        # strides of 32. Remove only multiples of 8 empty blocks to preserve
        # the reduction order. The kernel handles the partial tail separately.
        blocks = selection.key_len // self.compress_ratio
        width = max(8, (blocks + 7) // 8 * 8)
        selection.selected_blocks = mx.maximum(
            selection.complete_counts[..., None] + mx.arange(-width, 0, dtype=mx.int32),
            -1,
        )
        return selection


def _row_groups(shards):
    if shards.size <= 32:  # Decode has fewer lookups than shards.
        yield from enumerate(shards)
        return
    order = np.argsort(shards, kind="stable")
    grouped = shards[order]
    cuts = np.flatnonzero(grouped[1:] != grouped[:-1]) + 1
    for positions in np.split(order, cuts):
        yield positions, shards[positions[0]]


class _PackedRows:
    """Gather the requested quantized PLE rows on CPU, dequantize once on GPU."""

    def __init__(self, table):
        import mlx.core as mx
        import mlx.nn as nn

        self.shards = table.shards
        if not self.shards or not isinstance(self.shards[0], nn.QuantizedEmbedding):
            raise ValueError("unsupported PLE quantization or shard layout")
        self.dtype = self.shards[0].scales.dtype
        self.offsets = np.asarray(table.shard_offsets, dtype=np.int64)
        self.views = {}
        if table.dims != 128 or len(self.offsets) != len(self.shards) + 1:
            raise ValueError("expected sharded 128-dimensional PLE embeddings")
        for shard, rows in zip(self.shards, np.diff(self.offsets), strict=True):
            if not (
                isinstance(shard, nn.QuantizedEmbedding)
                and (shard.mode, shard.bits, shard.group_size) == ("affine", 4, 32)
                and shard.weight.dtype == mx.uint32
                and shard.scales.dtype == shard.biases.dtype == self.dtype
                and self.dtype in (mx.bfloat16, mx.float16)
                and shard.weight.shape == (rows, 16)
                and shard.scales.shape == shard.biases.shape == (rows, 4)
            ):
                raise ValueError("unsupported PLE quantization or shard layout")

    def _view(self, index):
        import mlx.core as mx

        if index not in self.views:
            shard = self.shards[index]
            # NumPy has no native BF16. Preserve scale and bias bits without
            # casting. Never copy a whole shard or concatenate the vocabulary.
            arrays = (
                shard.weight,
                shard.scales.view(mx.uint16),
                shard.biases.view(mx.uint16),
            )
            views = tuple(np.asarray(a, copy=False) for a in arrays)
            for view in views:
                if not view.flags.c_contiguous or view.flags.owndata:
                    raise ValueError("expected contiguous MLX-backed PLE views")
                view.setflags(write=False)
            self.views[index] = views
        return self.views[index]

    def __call__(self, indices):
        import mlx.core as mx

        if indices.ndim != 3 or indices.shape[0] != 1 or indices.shape[2] != 16:
            raise ValueError("expected a single sequence with 16 n-gram heads")
        ids = np.asarray(indices, copy=False).reshape(-1)
        if (
            not ids.size
            or ids.dtype.kind not in "iu"
            or ids.min() < 0
            or ids.max() >= self.offsets[-1]
        ):
            raise ValueError("invalid PLE row indices")
        ids = ids.astype(np.int64, copy=False)
        shards = np.searchsorted(self.offsets, ids, side="right") - 1
        weights = np.empty((ids.size, 16), dtype=np.uint32)
        scales = np.empty((ids.size, 4), dtype=np.uint16)
        biases = np.empty_like(scales)
        for positions, index in _row_groups(shards):
            local = ids[positions] - self.offsets[index]
            w, s, b = self._view(index)
            weights[positions] = w[local]
            scales[positions] = s[local]
            biases[positions] = b[local]

        values = mx.dequantize(
            mx.array(weights),
            mx.array(scales).view(self.dtype),
            mx.array(biases).view(self.dtype),
            group_size=32,
            bits=4,
            mode="affine",
        )
        return values.reshape(*indices.shape, 128)


def prefill_model(model, *, trim_qsa: bool, pack_ple: bool):
    """Return a separate inference-only model sharing immutable loaded weights."""
    if not (trim_qsa or pack_ple):
        raise ValueError("use the original model for the native control")
    if version("mlx") != "0.33.0" or version("mlx-vlm") != "0.8.6":
        raise ValueError("requires MLX 0.33.0 and MLX-VLM 0.8.6")

    import mlx.core as mx
    from mlx_vlm.models.qwen4_exp import Model
    from mlx_vlm.models.qwen4_exp.language import (
        Qwen4ExpNGramEmbedding,
        Qwen4ExpQSAIndexer,
        ShardedEmbedding,
    )

    if not isinstance(model, Model) or model.training or model.language_model.training:
        raise ValueError("requires Qwen4Exp in evaluation mode")
    if mx.default_device() != mx.gpu or not mx.metal.is_available():
        raise ValueError("requires MLX Metal")

    trial = copy(model)
    lm = trial.language_model = copy(model.language_model)
    lm.model = copy(lm.model)
    layers = lm.model.layers = list(lm.model.layers)
    qsa_count = ple_count = 0
    for i, original in enumerate(layers):
        if trim_qsa and not original.is_linear:
            indexer = original.self_attn.indexer
            if not isinstance(indexer, Qwen4ExpQSAIndexer):
                raise ValueError("unexpected QSA indexer")
            layers[i] = copy(original)
            layers[i].self_attn = copy(original.self_attn)
            layers[i].self_attn.indexer = _ShortIndexer(indexer)
            qsa_count += 1
        if pack_ple and "ple" in original:
            embedding = original.ple.ple_embedding
            if not isinstance(embedding, Qwen4ExpNGramEmbedding) or not isinstance(
                embedding.ngram_embedding, ShardedEmbedding
            ):
                raise ValueError("expected native sharded PLE")
            layers[i] = copy(layers[i])
            layers[i].ple = copy(original.ple)
            layers[i].ple.ple_embedding = copy(embedding)
            layers[i].ple.ple_embedding.ngram_embedding = _PackedRows(
                embedding.ngram_embedding
            )
            ple_count += 1
    if (trim_qsa and not qsa_count) or (pack_ple and ple_count != 1):
        raise ValueError("requested Qwen4Exp layers not found")
    return trial
