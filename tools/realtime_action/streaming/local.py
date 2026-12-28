"""Local-only Qwen4 MLX checkpoint loading. No network or checkpoint Python code."""

from __future__ import annotations

import hashlib
import json
from importlib.metadata import version
from pathlib import Path

from .qwen4 import Qwen4MLX


class _Tokenizer:
    def __init__(self, encoding):
        self.encoding = encoding

    def encode(self, text, *, parse_special):
        return self.encoding.encode(
            text, allowed_special="all" if parse_special else set()
        )

    def decode(self, tokens):
        return self.encoding.decode(tokens)


def _tokenizer(path, config, generation, tokens, digest):
    import tiktoken
    from tiktoken.load import load_tiktoken_bpe

    if tokens["tokenizer_class"] != "Qwen4Tokenizer":
        raise ValueError("expected Qwen4Tokenizer")
    special = {v["content"]: int(i) for i, v in tokens["added_tokens_decoder"].items()}
    for name, key in (
        ("image_pad", "image_token_id"),
        ("vision_start", "vision_start_token_id"),
        ("vision_end", "vision_end_token_id"),
    ):
        if special[f"<|{name}|>"] != config[key]:
            raise ValueError("Qwen4 visual token mismatch")
    eos = generation["eos_token_id"]
    if (
        not isinstance(eos, list)
        or any(type(i) is not int or i not in special.values() for i in eos)
        or set(eos) != set(config["eos_token_id"])
        or special["<|im_end|>"] not in eos
    ):
        raise ValueError("Qwen4 EOS mismatch")
    ranks = load_tiktoken_bpe(str(path / "tiktoken.model"), expected_hash=digest)
    encoding = tiktoken.Encoding(
        name="qwen4",
        pat_str=tokens["pretokenize_regex"],
        mergeable_ranks=ranks,
        special_tokens=special,
        explicit_n_vocab=len(ranks) + len(special),
    )
    return _Tokenizer(encoding)


def load_qwen4(path: Path, size: tuple[int, int]) -> tuple[Qwen4MLX, dict]:
    """Load the explicitly selected local weights in their stored precision."""
    path = Path(path).expanduser().resolve(strict=True)
    if not path.is_dir() or min(size) <= 0 or any(n % 32 for n in size):
        raise ValueError("expected a model directory and positive multiples of 32")
    names = [
        "config.json",
        "generation_config.json",
        "tokenizer_config.json",
        "tiktoken.model",
    ]
    if (path / "model.safetensors.index.json").exists():
        names.append("model.safetensors.index.json")
    data = {name: (path / name).read_bytes() for name in names}
    digests = {name: hashlib.sha256(blob).hexdigest() for name, blob in data.items()}
    config, generation, tokens = (json.loads(data[name]) for name in names[:3])
    if config["model_type"] not in ("qwen4_exp", "qwen4_moe") or not config.get(
        "vision_config"
    ):
        raise ValueError("expected a Qwen4 vision checkpoint")
    tokenizer = _tokenizer(path, config, generation, tokens, digests["tiktoken.model"])

    import mlx.core as mx
    from mlx_vlm.utils import load_model

    if mx.default_device() != mx.gpu or not mx.metal.is_available():
        raise RuntimeError("Qwen4 streaming requires the MLX Metal device")
    model = load_model(path, strict=True, trust_remote_code=False)
    model.eval()
    adapter = Qwen4MLX(
        model,
        tokenizer,
        eos_ids=generation["eos_token_id"],
        vision_end_id=config["vision_end_token_id"],
        size=size,
    )
    return adapter, dict(
        provider="Qwen4MLX",
        model=path.name,
        type=config["model_type"],
        device=mx.device_info()["device_name"],
        vision_dtype=str(model.vision_tower.patch_embed.proj.weight.dtype),
        versions={
            n: version(n) for n in ("mlx", "mlx-vlm", "numpy", "Pillow", "tiktoken")
        },
        sha256=digests,
    )
