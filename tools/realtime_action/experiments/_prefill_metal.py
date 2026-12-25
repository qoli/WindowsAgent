"""Metal primitives for the single-sequence Qwen4Exp prefill experiment.

The caller checks the model layout, precision, cache and dispatch limits.
Only the kernel objects are cached. They hold no frame or model tensors.
"""

from functools import cache


@cache
def _delta_kernel():
    import mlx.core as mx

    # Two rows per SIMD group. Each lane keeps eight FP32 state entries
    # and reproduces two consecutive four-term products. The five binary
    # reduction levels are one local addition and four lane exchanges.
    return mx.fast.metal_kernel(
        name="replay_delta16",
        input_names=["q", "k", "v", "decay", "beta", "initial"],
        output_names=["y", "final_state"],
        source=r"""
        uint lane = thread_index_in_simdgroup % 16;
        uint row = thread_position_in_grid.y * 2 + thread_index_in_simdgroup / 16;
        uint head = thread_position_in_grid.z;
        uint base = (head * 128 + row) * 128 + lane * 8;
        uint col = (head / 2) * 128 + lane * 8;
        uint index = head * 128 + row;
        float state[8];
        for (int i = 0; i < 8; i++) state[i] = initial[base + i];
        for (int t = 0; t < q_shape[1]; t++) {
            uint pos = col + t * 2048;
            float pred[2] = {0, 0};
            for (int i = 0; i < 8; i++) {
                state[i] *= decay[t * 32 + head];
                pred[i / 4] += state[i] * float(k[pos + i]);
            }
            float dot = pred[0] + pred[1];
            for (ushort d = 1; d < 16; d *= 2) dot += simd_shuffle_xor(dot, d);
            float change = (float(v[index + t * 4096]) - dot) * float(beta[t * 32 + head]);
            float result[2] = {0, 0};
            for (int i = 0; i < 8; i++) {
                state[i] += float(k[pos + i]) * change;
                result[i / 4] += state[i] * float(q[pos + i]);
            }
            float value = result[0] + result[1];
            for (ushort d = 1; d < 16; d *= 2) value += simd_shuffle_xor(value, d);
            if (lane == 0) y[index + t * 4096] = T(value);
        }
        for (int i = 0; i < 8; i++) final_state[base + i] = state[i];
        """,
    )


def delta(q, k, v, decay, beta, state):
    return _delta_kernel()(
        inputs=[q, k, v, decay, beta, state],
        template=[("T", q.dtype)],
        grid=(32, 64, 32),
        threadgroup=(32, 2, 1),
        output_shapes=[v.shape, state.shape],
        output_dtypes=[v.dtype, state.dtype],
    )


@cache
def _project_kernel():
    import mlx.core as mx

    # One SIMD group handles four output columns for one routed vector.
    # Read the original token directly for gate/up and a sorted row for down.
    # Keep the four products within a packed ushort in the same order as QMV.
    return mx.fast.metal_kernel(
        name="replay_expert_qmv",
        input_names=["x", "w", "scales", "biases", "ids", "order"],
        output_names=["y"],
        source=r"""
        uint lane = thread_index_in_simdgroup;
        uint row = thread_position_in_grid.y;
        uint col = thread_position_in_grid.x / 32 * 4;
        uint token = GATHER ? order[row] / STRIDE : row;
        uint start = (ids[row] * N + col) * K;
        float sums[4] = {};
        for (uint i = lane * 16; i < K; i += 512) {
            float4 vec[4];
            float total = 0;
            auto src = (const device ::vec<T,4>*)(x + token * K + i);
            for (int a = 0; a < 4; ++a) {
                float4 f = float4(src[a]);
                total += f.x + f.y + f.z + f.w;
                vec[a] = f * float4(1.0f, 1/16.0f, 1/256.0f, 1/4096.0f);
            }
            for (int j = 0; j < 4; ++j) {
                uint pos = start + j * K + i;
                ushort4 packed = *(const device ushort4*)(w + pos / 8);
                float dot = 0;
                for (int a = 0; a < 4; ++a) {
                    float4 t = float4(ushort4(packed[a]) & ushort4(15, 240, 3840, 61440));
                    dot += vec[a].x * t.x + vec[a].y * t.y + vec[a].z * t.z + vec[a].w * t.w;
                }
                sums[j] += float(scales[pos / 64]) * dot + total * float(biases[pos / 64]);
            }
        }
        for (int j = 0; j < 4; ++j) {
            float value = simd_sum(sums[j]);
            if (lane == 0) y[row * N + col + j] = T(value);
        }
        """,
    )


def project(layer, x, ids, order=None, *, stride=8):
    width = layer.weight.shape[1]
    return _project_kernel()(
        inputs=[
            x,
            layer.weight,
            layer.scales,
            layer.biases,
            ids,
            ids if order is None else order,
        ],
        template=[
            ("T", x.dtype),
            ("N", width),
            ("K", x.shape[-1]),
            ("GATHER", order is not None),
            ("STRIDE", stride),
        ],
        output_shapes=[(ids.size, 1, width)],
        output_dtypes=[x.dtype],
        grid=(width // 4 * 32, ids.size, 1),
        threadgroup=(64, 1, 1),
    )[0]


@cache
def _combine_kernel():
    import mlx.core as mx

    # Invert sorting during the weighted read. Preserve both 16-bit roundings
    # and the original top-eight order, including for tied router scores.
    return mx.fast.metal_kernel(
        name="replay_weighted_sum",
        input_names=["rows", "inverse", "scores"],
        output_names=["y"],
        source=r"""
        uint i = thread_position_in_grid.x;
        uint col = i % 2048;
        uint first = (i / 2048) * 8;
        T acc = 0;
        for (int a = 0; a < 8; ++a) {
            uint j = first + a;
            T part = rows[inverse[j] * 2048 + col] * scores[j];
            acc += part;
        }
        y[i] = acc;
        """,
    )


def combine(rows, inverse, scores):
    count = scores.shape[1]
    return _combine_kernel()(
        inputs=[rows, inverse, scores],
        template=[("T", rows.dtype)],
        output_shapes=[(1, count, 2048)],
        output_dtypes=[rows.dtype],
        grid=(count * 2048, 1, 1),
        threadgroup=(256, 1, 1),
    )[0]


@cache
def bucket():
    import mlx.core as mx

    return mx.fast.metal_kernel(
        name="replay_bucket",
        input_names=["choice"],
        output_names=["order", "ids", "inverse"],
        source="""
    threadgroup atomic_uint counts[256];
    threadgroup uint sums[8];
    uint t=thread_index_in_threadgroup;
    uint warp=t/32;
    uint n=choice_shape[0];
    atomic_store_explicit(counts+t,0,memory_order_relaxed);
    threadgroup_barrier(mem_flags::mem_threadgroup);
    for(uint i=t;i<n;i+=256)
        atomic_fetch_add_explicit(counts+choice[i],1,memory_order_relaxed);
    threadgroup_barrier(mem_flags::mem_threadgroup);
    uint size=atomic_load_explicit(counts+t,memory_order_relaxed);
    uint start=simd_prefix_exclusive_sum(size);
    if(t%32==31)sums[warp]=start+size;
    threadgroup_barrier(mem_flags::mem_threadgroup);
    for(uint k=0;k<warp;k++)start+=sums[k];
    atomic_store_explicit(counts+t,start,memory_order_relaxed);
    threadgroup_barrier(mem_flags::mem_threadgroup);
    for(uint i=t;i<n;i+=256){
        uint e=choice[i];
        uint j=atomic_fetch_add_explicit(counts+e,1,memory_order_relaxed);
        order[j]=i/8;
        ids[j]=e;
        inverse[i]=j;
    }
    """,
    )
