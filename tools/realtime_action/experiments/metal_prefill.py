"""Opt-in, offline Qwen4Exp prefill kernels for the M2 Ultra replay.

Use a separate model view over the original evaluated weights. The full
image, token sequence, router, KV ownership and decoder stay in place.
"""

from copy import copy
from importlib.metadata import version

from . import _prefill_metal as kernels


class _View:
    """The native single-token verifier reads the original layer attributes."""

    def __init__(self, base):
        self.base = base

    def __getattr__(self, name):
        return getattr(self.base, name)


def _tokens(x):
    import mlx.core as mx

    if (
        x.ndim != 3
        or x.shape[0] != 1
        or x.shape[2] != 2048
        or x.dtype not in (mx.bfloat16, mx.float16)
        or not 0 < x.shape[1] * 8 * 2048 < 2**32  # Metal uses uint element offsets.
    ):
        raise ValueError("expected one BF16 or FP16 sequence of width 2048")
    return x.shape[1]


class _Delta(_View):
    def __init__(self, layer):
        from mlx_vlm.models.qwen4_exp.language import Qwen4ExpGatedDeltaNet

        if (
            not isinstance(layer, Qwen4ExpGatedDeltaNet)
            or layer.training
            or (layer.num_k_heads, layer.num_v_heads) != (16, 32)
            or (layer.head_k_dim, layer.head_v_dim) != (128, 128)
            or (layer.conv_kernel_size, layer.conv_dim) != (4, 8192)
        ):
            raise ValueError("unsupported gated delta layout")
        super().__init__(layer)

    def __call__(self, inputs, mask=None, cache=None):
        import mlx.core as mx
        import mlx.nn as nn
        from mlx_vlm.models.qwen3_5.gated_delta import _compute_g_beta

        length = _tokens(inputs)
        layer = self.base
        if length == 1:
            return layer(inputs, mask=mask, cache=cache)
        if (
            mask is not None
            or cache is None
            or cache.lengths is not None
            or cache.history_capacity
            or cache.left_padding is not None
        ):
            raise ValueError("requires unpadded prefill without speculative history")

        history = cache[0]
        if history is None:
            history = mx.zeros((1, 3, 8192), dtype=inputs.dtype)
        if history.shape != (1, 3, 8192) or history.dtype != inputs.dtype:
            raise ValueError("unexpected convolution history")
        state_shape = (1, 32, 128, 128)
        if cache[1] is not None and (
            cache[1].shape != state_shape or cache[1].dtype != mx.float32
        ):
            raise ValueError("unexpected recurrent state")

        window = mx.concatenate([history, layer.in_proj_qkv(inputs)], axis=1)
        q, k, v = mx.split(nn.silu(layer.conv1d(window)), [2048, 4096], axis=-1)
        q, k = layer._normalize_qk(
            q.reshape(1, length, 16, 128), k.reshape(1, length, 16, 128)
        )
        v = v.reshape(1, length, 32, 128)
        b, a = layer._project_gates(inputs)
        decay, beta = _compute_g_beta(layer.A_log, a, b, layer.dt_bias)
        if (
            decay.shape != (1, length, 32)
            or beta.shape != decay.shape
            or decay.dtype != mx.float32
            or any(t.dtype != inputs.dtype for t in (q, k, v, beta))
        ):
            raise ValueError("unexpected delta projection")

        def transition(state, steps):
            if steps is not None:
                raise ValueError("intermediate recurrent states are unsupported")
            if state is None:
                state = mx.zeros(state_shape, dtype=mx.float32)
            return kernels.delta(q, k, v, decay, beta, state)

        cache.update_window(0, window, 3, lengths=None)
        values, _ = cache.update_recurrent(1, length, transition)
        cache.advance(length)
        z = layer.in_proj_z(inputs).reshape(v.shape)
        return layer.out_proj(layer.norm(values, z).reshape(1, length, 4096))


def _check_projection(layer, outputs, inputs, dtype):
    import mlx.core as mx
    from mlx_vlm.models.switch_layers import QuantizedSwitchLinear

    if not (
        isinstance(layer, QuantizedSwitchLinear)
        and (layer.mode, layer.bits, layer.group_size) == ("affine", 4, 64)
        and "bias" not in layer
        and layer.weight.shape == (256, outputs, inputs // 8)
        and layer.weight.dtype == mx.uint32
        and layer.scales.shape == layer.biases.shape == (256, outputs, inputs // 64)
        and layer.scales.dtype == layer.biases.dtype == dtype
    ):
        raise ValueError(
            "expected 256 affine Q4 experts with matching scales and biases"
        )


class _Experts(_View):
    def __init__(self, block):
        import mlx.core as mx
        from mlx_vlm.models.qwen4_exp.language import Qwen4ExpSparseMoeBlock
        from mlx_vlm.models.switch_layers import SwitchGLU

        if not (
            isinstance(block, Qwen4ExpSparseMoeBlock)
            and not block.training
            and block.top_k == 8
            and block.norm_topk_prob
            and block.gate.weight.shape == (256, 2048)
            and block.gate.weight.dtype in (mx.bfloat16, mx.float16)
            and isinstance(block.switch_mlp, SwitchGLU)
            and block.switch_mlp.num_experts == 256
            and not block.switch_mlp.training
        ):
            raise ValueError("unsupported routing configuration")
        switch = block.switch_mlp
        self.dtype = block.gate.weight.dtype
        _check_projection(switch.up_proj, 512, 2048, self.dtype)
        _check_projection(switch.gate_proj, 512, 2048, self.dtype)
        _check_projection(switch.down_proj, 2048, 512, self.dtype)
        super().__init__(block)

    def __call__(self, x):
        import mlx.core as mx
        from mlx_vlm.models.linear import DECODE_BLOCK_SIZE

        length = _tokens(x)
        if x.dtype != self.dtype:
            raise ValueError("expert input precision mismatch")
        block = self.base
        if length <= DECODE_BLOCK_SIZE:
            return block(x)

        # Keep native top-k selection and score normalization before sorting.
        gates = mx.softmax(block.gate(x), axis=-1, precise=True)
        choices = mx.stop_gradient(mx.argpartition(gates, kth=-8, axis=-1)[..., -8:])
        scores = mx.take_along_axis(gates, choices, axis=-1)
        scores = scores / scores.sum(axis=-1, keepdims=True)
        if x.dtype == mx.float16:
            # Bin all routes in one threadgroup, returning token rows directly.
            order, ids, inverse = kernels.bucket()(
                inputs=[choices.flatten()],
                output_shapes=[(choices.size,)] * 3,
                output_dtypes=[mx.uint32] * 3,
                grid=(256, 1, 1),
                threadgroup=(256, 1, 1),
            )
            stride = 1
        else:
            order = mx.argsort(choices.flatten())
            ids = choices.flatten()[order]
            inverse = mx.argsort(order)
            stride = 8
        switch = block.switch_mlp
        if ids.size < 4 * switch.num_experts:
            up = kernels.project(switch.up_proj, x, ids, order, stride=stride)
            gate = kernels.project(switch.gate_proj, x, ids, order, stride=stride)
            rows = kernels.project(switch.down_proj, switch.activation(up, gate), ids)
        else:
            # From four routes per expert on average MLX selects a matrix
            # kernel. Its rounding differs from QMV. Preserve this dispatch.
            routed = x.reshape(-1, 1, 2048)[order if stride == 1 else order // 8]
            up = switch.up_proj(routed, ids, sorted_indices=True)
            gate = switch.gate_proj(routed, ids, sorted_indices=True)
            rows = switch.down_proj(
                switch.activation(up, gate), ids, sorted_indices=True
            )

        mixed = kernels.combine(rows, inverse, scores)
        shared = block._shared_expert_scale(x) * block.shared_expert(x)
        return mixed + shared


def metal_prefill_model(model, *, gated_delta: bool, experts: bool):
    """Create an inference-only replay view, optionally after prefill_model()."""
    if not (gated_delta or experts):
        raise ValueError("use the input model for the control")
    if version("mlx") != "0.33.0" or version("mlx-vlm") != "0.8.6":
        raise ValueError("requires MLX 0.33.0 and MLX-VLM 0.8.6")

    import mlx.core as mx
    from mlx_vlm.models.qwen4_exp import Model

    if (
        mx.default_device() != mx.gpu
        or not mx.metal.is_available()
        or mx.device_info()["device_name"] != "Apple M2 Ultra"
    ):
        raise ValueError("the measured replay target is M2 Ultra on Metal")
    if not isinstance(model, Model) or model.training or model.language_model.training:
        raise ValueError("requires an evaluated Qwen4Exp model")
    trial = copy(model)
    lm = trial.language_model = copy(model.language_model)
    lm.model = copy(lm.model)
    layers = lm.model.layers = list(lm.model.layers)
    if not layers or (gated_delta and not any(layer.is_linear for layer in layers)):
        raise ValueError("requested Qwen4Exp layers not found")
    for i, original in enumerate(layers):
        layer = layers[i] = copy(original)
        if gated_delta and layer.is_linear:
            layer.linear_attn = _Delta(original.linear_attn)
        if experts:
            layer.mlp = _Experts(original.mlp)
    return trial
