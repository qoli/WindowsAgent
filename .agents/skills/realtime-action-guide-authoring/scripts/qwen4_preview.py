"""Prepare an unmarked full-frame preview for Realtime Action guide authoring."""

import argparse
import json
import tempfile
from pathlib import Path

from PIL import Image


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("image", type=Path, help="capture png_path or supplied frame")
    parser.add_argument("--output-dir", required=True, type=Path)
    geometry = parser.add_mutually_exclusive_group()
    geometry.add_argument("--runtime", type=Path, help="--check JSON or episode manifest.json")
    geometry.add_argument("--size", nargs=2, type=int, metavar=("WIDTH", "HEIGHT"))
    args = parser.parse_args()

    if args.runtime:
        try:
            runtime = json.loads(args.runtime.read_text(encoding="utf-8"))["runtime"]
            width, height = runtime["width"], runtime["height"]
        except (OSError, ValueError, KeyError, TypeError) as exc:
            parser.error(f"cannot read runtime dimensions: {exc}")
    else:
        width, height = args.size or (960, 544)

    if (any(type(n) is not int or n <= 0 or n % 32 for n in (width, height))
            or (width // 32) * (height // 32) > 2048):
        parser.error("invalid Qwen4 vision dimensions")

    with Image.open(args.image) as source:
        preview = source.convert("RGB").resize((width, height), Image.Resampling.LANCZOS)
    preview.info.clear()
    with tempfile.NamedTemporaryFile(dir=args.output_dir, prefix="qwen4-", suffix=".png",
                                     delete=False) as output:
        preview.save(output, format="PNG")
    print(json.dumps({"preview_path": str(Path(output.name).resolve()),
                      "width": width, "height": height}, ensure_ascii=False))


if __name__ == "__main__":
    main()
