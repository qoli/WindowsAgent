#!/usr/bin/env python3
"""Run one auditable OmniParser v2 parse against a captured screen image."""

from __future__ import annotations

import argparse
import base64
import hashlib
import json
import platform
import sys
import time
from pathlib import Path


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--omniparser-root", type=Path, required=True)
    parser.add_argument("--weights-root", type=Path, required=True)
    parser.add_argument("--input", type=Path, required=True)
    parser.add_argument("--output-json", type=Path, required=True)
    parser.add_argument("--output-overlay", type=Path, required=True)
    parser.add_argument("--box-threshold", type=float, default=0.05)
    return parser.parse_args()


def validate_elements(elements: object) -> list[dict[str, object]]:
    if not isinstance(elements, list):
        raise ValueError("parsed_content_list must be an array")

    validated: list[dict[str, object]] = []
    for index, raw in enumerate(elements):
        if not isinstance(raw, dict):
            raise ValueError(f"element {index} must be an object")
        kind = raw.get("type")
        bounds = raw.get("bbox")
        if kind not in ("icon", "text"):
            raise ValueError(f"element {index} has unsupported type {kind!r}")
        if not isinstance(bounds, list) or len(bounds) != 4:
            raise ValueError(f"element {index} bbox must be normalized xyxy")
        coordinates = [float(value) for value in bounds]
        left, top, right, bottom = coordinates
        if not (
            0.0 <= left < right <= 1.0
            and 0.0 <= top < bottom <= 1.0
        ):
            raise ValueError(f"element {index} has invalid bbox {coordinates!r}")
        validated.append(
            {
                "id": str(index),
                "type": kind,
                "interactivity": bool(raw.get("interactivity", False)),
                "content": raw.get("content"),
                "source": raw.get("source"),
                "bbox_xyxy": coordinates,
            }
        )
    return validated


def main() -> int:
    args = parse_args()
    root = args.omniparser_root.resolve()
    weights = args.weights_root.resolve()
    input_path = args.input.resolve()
    detector = weights / "icon_detect" / "model.pt"
    captioner = weights / "icon_caption_florence"
    for required in (root / "util" / "omniparser.py", detector, captioner / "model.safetensors"):
        if not required.exists():
            raise FileNotFoundError(required)

    sys.path.insert(0, str(root))
    import easyocr
    import torch
    import transformers
    from PIL import Image

    easyocr_reader = easyocr.Reader

    def quiet_easyocr_reader(*reader_args: object, **reader_kwargs: object) -> object:
        reader_kwargs["verbose"] = False
        return easyocr_reader(*reader_args, **reader_kwargs)

    easyocr.Reader = quiet_easyocr_reader
    from util.omniparser import Omniparser

    if not torch.cuda.is_available():
        raise RuntimeError("CUDA is required for this validation run")

    image_bytes = input_path.read_bytes()
    with Image.open(input_path) as image:
        width, height = image.size
    parser = Omniparser(
        {
            "som_model_path": str(detector),
            "caption_model_name": "florence2",
            "caption_model_path": str(captioner),
            "BOX_TRESHOLD": args.box_threshold,
        }
    )

    started = time.perf_counter()
    overlay_base64, parsed_content = parser.parse(base64.b64encode(image_bytes).decode("ascii"))
    elapsed = time.perf_counter() - started
    elements = validate_elements(parsed_content)
    overlay_bytes = base64.b64decode(overlay_base64, validate=True)
    args.output_overlay.parent.mkdir(parents=True, exist_ok=True)
    args.output_overlay.write_bytes(overlay_bytes)

    report = {
        "schema_version": 1,
        "provider": "microsoft/OmniParser-v2.0",
        "upstream_commit": "b0d5c9f5701f7e2be4771872e6e928da77759df3",
        "input": {
            "sha256": hashlib.sha256(image_bytes).hexdigest(),
            "width": width,
            "height": height,
        },
        "runtime": {
            "python": platform.python_version(),
            "torch": torch.__version__,
            "transformers": transformers.__version__,
            "cuda": torch.version.cuda,
            "device": torch.cuda.get_device_name(0),
        },
        "parameters": {"box_threshold": args.box_threshold},
        "parse_latency_seconds": elapsed,
        "element_count": len(elements),
        "interactive_count": sum(bool(item["interactivity"]) for item in elements),
        "elements": elements,
    }
    args.output_json.parent.mkdir(parents=True, exist_ok=True)
    args.output_json.write_text(json.dumps(report, ensure_ascii=False, indent=2), encoding="utf-8")
    print(
        json.dumps(
            {
                "status": "validated",
                "element_count": report["element_count"],
                "interactive_count": report["interactive_count"],
                "parse_latency_seconds": report["parse_latency_seconds"],
                "device": report["runtime"]["device"],
            },
            ensure_ascii=True,
        )
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
