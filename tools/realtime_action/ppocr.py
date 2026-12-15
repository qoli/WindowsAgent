"""Explicit Harness CPU path. Only a selected click_text may start recognition."""

from dataclasses import dataclass
import hashlib
import json
import math
import time

from .runtime import Stop
from .view import View

# tools/ppocr-model/prepare.py, PP-OCRv6 small, recognition width 480.
HASHES = {
    "ppocrv6-small-det.onnx": "d73e0058b7a8086bbd57f3d10b8bcd4ff95363f67e06e2762b5e814fe9c9410e",
    "ppocrv6-small-rec-w480.onnx": "5352753ebb51f62d5e37d66b3efb1268280edad0f0ffe4ac9a993b535dca3cd5",
    "ppocrv6-small-characters.json": "157e6ec025b79170274637f268fd7a31936d0c433b07d3172bc3f35d06e3293f",
}
PROVIDER = "CPUExecutionProvider"
MAX_REGIONS = 64


@dataclass(frozen=True)
class Match:
    text: str
    box: View
    detection: float
    recognition: float

    @property
    def center(self):
        return (self.box.left + self.box.right) // 2, (
            self.box.top + self.box.bottom
        ) // 2


def unique(lines, text, region):
    # Never change the requested label, silently expand the POI, or pick by proximity.
    hits = [m for m in lines if m.text == text]
    if not hits:
        raise Stop("TEXT_NOT_FOUND", "ESCALATED")
    if len(hits) != 1:
        raise Stop("TEXT_AMBIGUOUS", "ESCALATED")
    hit = hits[0]
    if not (0.55 <= hit.detection <= 1 and 0.85 <= hit.recognition <= 1):
        raise Stop("TEXT_LOW_CONFIDENCE", "ESCALATED")
    if not (
        region.left < hit.box.left < hit.box.right < region.right
        and region.top < hit.box.top < hit.box.bottom < region.bottom
    ):
        raise Stop("TEXT_CLIPPED", "ESCALATED")
    return hit


class PPOCR:
    def __init__(self, run, path):
        self.run, self.path = run, path
        self.sessions = None

    def load(self):
        import onnxruntime as ort

        files = []
        for name, digest in HASHES.items():
            try:
                data = (self.path / name).read_bytes()
            except OSError as error:
                raise Stop("PPOCR_ARTIFACT_UNAVAILABLE") from error
            if hashlib.sha256(data).hexdigest() != digest:
                raise Stop("PPOCR_ARTIFACT_MISMATCH")
            files.append(data)
        self.characters = [""] + json.loads(files[2])
        options = ort.SessionOptions()
        options.intra_op_num_threads = 4
        options.inter_op_num_threads = 1
        options.execution_mode = ort.ExecutionMode.ORT_SEQUENTIAL
        if PROVIDER not in ort.get_available_providers():
            raise Stop("PPOCR_PROVIDER")
        sessions = []
        for data in files[:2]:
            session = ort.InferenceSession(
                data, sess_options=options, providers=[PROVIDER]
            )
            session.disable_fallback()
            if session.get_providers() != [PROVIDER]:
                raise Stop("PPOCR_PROVIDER")
            sessions.append(session)
        self.sessions = sessions
        self.run.event(
            "ocr.loaded",
            model="PP-OCRv6_small",
            provider=PROVIDER,
            version=ort.__version__,
            hashes=HASHES,
        )

    def detect(self, rgb, region):
        import cv2
        import numpy as np

        # Avoid inflating a one-cell target to the size of a full desktop.
        # Small POIs grow at most 2x. Keep native detail up to 1280px.
        width = max(768, min(region.width, 1280))
        factor = min(2.0, width / region.width, 1536 / region.height)
        w, h = (
            max(1, round(region.width * factor)),
            max(1, round(region.height * factor)),
        )
        # Black padding only on bottom/right. Network consumes normalized BGR.
        padded = np.zeros(((h + 31) // 32 * 32, (w + 31) // 32 * 32, 3), np.float32)
        padded[:h, :w] = cv2.resize(rgb, (w, h))[:, :, ::-1]
        padded /= 255
        padded -= np.array([0.485, 0.456, 0.406], np.float32)
        padded /= np.array([0.229, 0.224, 0.225], np.float32)
        tensor = padded.transpose(2, 0, 1)[None].copy()
        out = self.sessions[0].run(["fetch_name_0"], {"x": tensor})[0]
        if out.shape != (1, 1, *padded.shape[:2]) or not np.isfinite(out).all():
            raise Stop("PPOCR_DETECTION_OUTPUT")
        scores = out[0, 0, :h, :w]
        contours, _ = cv2.findContours(
            (scores > 0.2).astype(np.uint8), cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE
        )
        boxes = []
        for contour in contours:
            (cx, cy), (a, b), angle = cv2.minAreaRect(contour)
            if min(a, b) < 3:
                continue
            x, y, cw, ch = cv2.boundingRect(contour)
            mask = np.zeros((ch, cw), np.uint8)
            cv2.drawContours(mask, [contour], -1, 1, cv2.FILLED, offset=(-x, -y))
            score = cv2.mean(scores[y : y + ch, x : x + cw], mask=mask)[0]
            if score < 0.45:
                continue
            margin = a * b * 1.4 / (2 * (a + b))
            corners = cv2.boxPoints(((cx, cy), (a + 2 * margin, b + 2 * margin), angle))
            lo = corners.min(axis=0)
            hi = corners.max(axis=0)
            box = View(
                max(0, math.floor(lo[0] * region.width / w)),
                max(0, math.floor(lo[1] * region.height / h)),
                min(region.width, math.ceil(hi[0] * region.width / w) + 1),
                min(region.height, math.ceil(hi[1] * region.height / h) + 1),
            )
            if box.width < 2 or box.height < 2:
                continue
            boxes.append((box, score))
            if len(boxes) > MAX_REGIONS:
                raise Stop("TEXT_POI_TOO_DENSE", "ESCALATED")
        return boxes

    def recognize(self, line):
        import cv2
        import numpy as np

        w = min(480, math.ceil(48 * line.shape[1] / line.shape[0]))
        buf = np.zeros((48, 480, 3), np.float32)
        buf[:, :w] = cv2.resize(line, (w, 48)).astype(np.float32) / 127.5 - 1
        output = self.sessions[1].run(
            ["fetch_name_0"], {"x": buf.transpose(2, 0, 1)[None].copy()}
        )[0]
        if (
            output.shape != (1, 60, len(self.characters))
            or not np.isfinite(output).all()
        ):
            raise Stop("PPOCR_RECOGNITION_OUTPUT")
        scores = output[0]
        ids = scores.argmax(axis=1)
        keep = (ids != 0) & (ids != np.roll(ids, 1))
        keep[0] = ids[0] != 0
        kept = ids[keep]
        text = "".join(self.characters[i] for i in kept)
        confidence = float(scores[keep, kept].mean()) if len(kept) else 0.0
        return text, confidence

    def read(self, image, region):
        import numpy as np

        if self.sessions is None:
            self.load()
        self.run.check()
        rgb = np.asarray(image.crop(region.bounds()).convert("RGB"))
        lines = []
        for box, score in self.detect(rgb, region):
            self.run.check()
            text, confidence = self.recognize(
                rgb[box.top : box.bottom, box.left : box.right]
            )
            native = View(
                box.left + region.left,
                box.top + region.top,
                box.right + region.left,
                box.bottom + region.top,
            )
            lines.append(Match(text, native, score, confidence))
        return lines

    def resolve(self, frame, candidate, turn, stage):
        start = time.monotonic()
        region = View.region(frame.image.size, candidate["poi"])
        lines = self.read(frame.image, region)
        self.run.check()
        meta = dict(
            view=turn,
            stage=stage,
            capture=frame.id,
            poi=candidate["poi"],
            native=region.bounds(),
            label=candidate["text"],
            count=len(lines),
            ms=round((time.monotonic() - start) * 1000),
        )
        try:
            hit = unique(lines, candidate["text"], region)
        except Stop as reason:
            self.run.event("ocr.rejected", **meta, code=reason.code)
            raise
        self.run.event(
            "ocr.matched",
            **meta,
            box=hit.box.bounds(),
            nativePoint=hit.center,
            detection=round(hit.detection, 5),
            recognition=round(hit.recognition, 5),
        )
        return hit
