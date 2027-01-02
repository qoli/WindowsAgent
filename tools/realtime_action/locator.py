"""Local inference only. One private stdin/stdout pipe per detector and episode."""

import hashlib
import json
import os
import re
from pathlib import Path
import sys
from types import SimpleNamespace

from PIL import Image


class TextDetector:
    name = "PP-OCRv6_small/onnxruntime-cpu"

    def __init__(self, path):
        from .ppocr import PPOCR

        self.reader = PPOCR(self, Path(path) if path else Path.home() / ".cache/windowsagent/realtime")
        self.reader.load()

    def event(self, name, **fields):
        if name in ("ocr.expanded", "ocr.matched", "ocr.rejected"):
            self.regions.append(fields["native"])

    def check(self):
        pass  # The parent owns cancellation and terminates the process.

    def detect(self, image, request, viewport):
        from .ppocr import Stop, View

        self.regions = []
        frame = SimpleNamespace(image=image, id="pinned")
        candidate = dict(poi=request.get("roi"), text=request["text"])
        try:
            match = self.reader.resolve(frame, candidate, 0, "locate", region=View(*viewport))
        except Stop as exc:
            if not exc.code.startswith("TEXT_"):
                raise
            if not self.regions:
                self.regions.append(viewport)
            return dict(boxes=[], viewports=self.regions, miss=exc.code)
        return dict(boxes=[dict(bounds=match.box.bounds(), score=match.recognition)],
                    viewports=self.regions)


def verify_center_color(image, phrase, result):
    """Check only explicit center descriptions, preserving SAM scores and rejected boxes."""
    match = re.search(r"\bwith (?:an? )?(red|green|blue|cyan|magenta|yellow) cent(?:er|re)[.]?$",
                      " ".join(phrase.lower().split()))
    if not match:
        return result

    import numpy as np

    color = match[1]
    # Pillow HSV uses one byte per channel. Compare circular hue on a unit scale.
    hue = ("red", "yellow", "green", "cyan", "blue", "magenta").index(color) / 6
    kept, rejected = [], []
    for box in result["boxes"]:
        l, t, r, b = box["bounds"]
        if not (0 <= l < r <= image.width and 0 <= t < b <= image.height):
            raise ValueError("SAM3_INVALID_DETECTIONS")
        dx, dy = (r - l) / 4, (b - t) / 4
        x, y = int(l + dx), int(t + dy)
        patch = image.crop((x, y, max(x + 1, round(r - dx)), max(y + 1, round(b - dy))))
        h, s, v = np.asarray(patch.convert("HSV"), dtype=np.float32).transpose(2, 0, 1) / 255
        delta = np.abs(h - hue)
        matches = (np.minimum(delta, 1 - delta) < 1 / 12) & (s >= .2) & (v >= .2)
        (kept if matches.mean() > .5 else rejected).append(box)
    return dict(result, boxes=kept, centerColor=color, colorRejected=rejected)


class ObjectDetector:
    name = "SAM3-bf16/mlx-gpu"

    def __init__(self, path):
        import mlx.core as mx
        from mlx_vlm.models.sam3.generate import Sam3Predictor
        from mlx_vlm.models.sam3.processing_sam3 import Sam3Processor
        from mlx_vlm.utils import load_model
        from transformers import CLIPTokenizer

        if mx.default_device() != mx.gpu:
            raise RuntimeError("SAM3_GPU_REQUIRED")
        if not path:
            from huggingface_hub import snapshot_download
            path = snapshot_download("mlx-community/sam3-bf16", local_files_only=True,
                                     revision="dfe573c3171dbcfda8399c650d9135afa7e94592")
        model = load_model(Path(path), strict=True)
        model.eval()
        processor = Sam3Processor.from_pretrained(path)
        processor._tokenizer = CLIPTokenizer.from_pretrained(path, local_files_only=True)
        self.predictor = Sam3Predictor(model, processor)

    def detect(self, image, request, viewport):
        import mlx.core as mx
        import numpy as np

        p = self.predictor
        pixels = mx.array(p.processor.preprocess_image(image)["pixel_values"])
        p._text_cache.clear()

        emb, mask = p._get_input_embeddings(request["object"])
        out = p.model.detect(pixels, inputs_embeds=emb, attention_mask=mask)
        scores = mx.sigmoid(out["pred_logits"].astype(mx.float32)).reshape(-1)
        scores *= mx.sigmoid(out["presence_logits"].astype(mx.float32)).reshape(-1)
        coords = np.asarray(out["pred_boxes"][0].astype(mx.float32))
        scores = np.asarray(scores)
        if (coords.shape != (len(scores), 4) or not np.isfinite(coords).all()
                or not np.isfinite(scores).all()):
            raise ValueError("SAM3_INVALID_DETECTIONS")
        boxes = []
        for rect, score in zip(coords, scores):
            if score <= 0.30:
                continue
            bounds = rect.clip(0, 1) * ([image.width, image.height] * 2)
            boxes.append(dict(bounds=bounds.tolist(), score=float(score)))
        result = dict(boxes=boxes, viewports=[[0, 0, image.width, image.height]])
        return verify_center_color(image, request["object"], result)


class ContainerDetector:
    name = "Grounding-DINO-Tiny/fp32/mps"

    def __init__(self, path):
        os.environ["PYTORCH_ENABLE_MPS_FALLBACK"] = "0"
        import torch
        from transformers import AutoProcessor, GroundingDinoForObjectDetection

        if not torch.backends.mps.is_available():
            raise RuntimeError("DINO_MPS_REQUIRED")
        if not path:
            from huggingface_hub import snapshot_download
            path = snapshot_download("IDEA-Research/grounding-dino-tiny", local_files_only=True,
                                     revision="a2bb814dd30d776dcf7e30523b00659f4f141c71")
        self.processor = AutoProcessor.from_pretrained(path, local_files_only=True, backend="pil")
        self.model = GroundingDinoForObjectDetection.from_pretrained(
            path, local_files_only=True, use_safetensors=True, dtype=torch.float32
        ).eval().to("mps")

    def detect(self, image, request, viewport):
        import numpy as np
        import torch

        phrase = request["container"].strip().rstrip(".") + "."
        with torch.inference_mode():
            inputs = self.processor(images=image, text=phrase, return_tensors="pt")
            # Single phrase, excluding the leading CLS and trailing period and SEP.
            length = inputs.input_ids.shape[1]
            out = self.model(**inputs.to("mps"))
            logits = out.logits[0, :, 1:length-2].sigmoid().cpu().numpy()
            coords = out.pred_boxes[0].cpu().numpy()
        if not np.isfinite(coords).all() or not np.isfinite(logits).all():
            raise ValueError("DINO_INVALID_DETECTIONS")
        boxes = []
        if logits.shape[1]:
            scores = logits.max(axis=1)
            center, half = coords[:, :2], coords[:, 2:] / 2
            bounds = np.concatenate((center - half, center + half), axis=1).clip(0, 1)
            for i in scores.argsort()[::-1]:
                if scores[i] <= 0.30:
                    break
                rect = bounds[i] * ([image.width, image.height] * 2)
                if rect[0] < rect[2] and rect[1] < rect[3]:
                    boxes.append(dict(bounds=rect.tolist(), score=float(scores[i])))
        return dict(boxes=boxes, viewports=[[0, 0, image.width, image.height]])


def main(tool, path):
    os.environ["HF_HUB_OFFLINE"] = os.environ["TRANSFORMERS_OFFLINE"] = "1"
    output = sys.stdout
    sys.stdout = sys.stderr
    detectors = {"locate-text": TextDetector, "locate-object": ObjectDetector,
                 "grounding-dino-tiny": ContainerDetector}
    detector = detectors[tool](path)
    stream = sys.stdin.buffer
    while header := stream.readline():
        job = json.loads(header)
        size = job["width"], job["height"]
        data = stream.read(4 * size[0] * size[1])
        if hashlib.sha256(data).hexdigest() != job["sha"] or job["request"]["tool"] != tool:
            raise ValueError("LOCATE_FRAME_MISMATCH")
        image = Image.frombytes("RGB", size, data, "raw", "BGRX", 0, -1)
        result = detector.detect(image, job["request"], job.get("viewport"))
        result.update(seq=job["seq"], sha=job["sha"], model=detector.name)
        print(json.dumps(result, allow_nan=False), file=output, flush=True)


if __name__ == "__main__":
    main(*sys.argv[1:])
