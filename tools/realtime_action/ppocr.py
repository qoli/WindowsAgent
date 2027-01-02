"""Explicit Harness CPU path. Resolve activation labels and Harness text steps."""

from dataclasses import dataclass, replace
import hashlib
import json
import math
import re
import time
import unicodedata

from .runtime import Stop
from .view import CELLS, View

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
    region: View | None = None

    @property
    def center(self):
        return (self.box.left + self.box.right) // 2, (
            self.box.top + self.box.bottom
        ) // 2


MIN_SIMILARITY = 0.87
MIN_SCORE = 0.88
MIN_MARGIN = 0.05


def normalized(text):
    return " ".join(unicodedata.normalize("NFC", text).casefold().split())


def edit_distance(a, b):
    """Full-string Levenshtein distance."""
    row = list(range(len(b) + 1))
    for i, ca in enumerate(a, 1):
        prev, row = row, [i]
        for j, cb in enumerate(b, 1):
            row.append(min(prev[j] + 1, row[-1] + 1, prev[j - 1] + (ca != cb)))
    return row[-1]


def similarity(a, b):
    if not a or not b:
        return 0.0
    if a == b:
        return 1.0
    length = max(len(a), len(b))
    if min(len(a), len(b)) < MIN_SIMILARITY * length:
        return 0.0

    # Permit separator variation between words. Keep numbers, signs and
    # short words intact, even when they occur in a much longer label.
    def words(label):
        return re.sub(r"(?<=[^\W\d_])[,，;；:：、](?= )", "", label).split()

    left, right = words(a), words(b)
    if len(left) != len(right):
        return 0.0
    for x, y in zip(left, right):
        if x == y:
            continue
        if (
            max(len(x), len(y)) < 8
            or not x.isalpha()
            or not y.isalpha()
            or x[0] != y[0]
            or edit_distance(x, y) > 1
        ):
            return 0.0
    return 1 - edit_distance(a, b) / length


def best_match(lines, text, evidence):
    target = normalized(text)
    ranked = []
    for line in lines:
        value = normalized(line.text)
        sim = similarity(target, value)
        if sim < MIN_SIMILARITY:
            continue
        if not (0 <= line.detection <= 1 and 0 <= line.recognition <= 1):
            raise Stop("TEXT_LOW_CONFIDENCE", "ESCALATED")
        score = 0.6 * sim + 0.3 * line.recognition + 0.1 * line.detection
        ranked.append((score, sim, line))
    if not ranked:
        raise Stop("TEXT_NOT_FOUND", "ESCALATED")
    ranked.sort(key=lambda item: item[0], reverse=True)
    # Only candidates that could be accepted can make a match ambiguous.
    eligible = [
        item for item in ranked
        if item[2].detection >= 0.55 and item[2].recognition >= 0.85 and item[0] >= MIN_SCORE
    ]
    score, sim, hit = (eligible or ranked)[0]
    margin = score - eligible[1][0] if len(eligible) > 1 else None
    if evidence is not None:
        evidence.update(
            similarity=round(sim, 5),
            score=round(score, 5),
            margin=None if margin is None else round(margin, 5),
            detection=round(hit.detection, 5),
            recognition=round(hit.recognition, 5),
        )
    if not eligible:
        raise Stop("TEXT_LOW_CONFIDENCE", "ESCALATED")
    if margin is not None and (
        margin < MIN_MARGIN
        or any(
            normalized(m.text) in (target, normalized(hit.text))
            for _, _, m in eligible[1:]
        )
    ):
        raise Stop("TEXT_AMBIGUOUS", "ESCALATED")
    return hit


def unique(lines, text, region):
    return check_bounds(best_match(lines, text, None), region)


def check_bounds(hit, region):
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

    def resolve(self, frame, candidate, turn, stage, *, region=None):
        hit, _, _ = self.search(frame, candidate, turn, stage, region=region)
        return hit

    def search(self, frame, candidate, turn, stage, *, region=None, local=False):
        """Return the hit and last crop evidence. Local misses feed the Resolver."""
        start = time.monotonic()
        w, h = frame.image.size
        region = region or View.ocr_region(frame.image.size, candidate["poi"])
        initial = region
        anchor = None
        full = View.full((w, h))
        misses = clips = attempt = 0
        while True:
            attempt += 1
            self.run.check()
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
                attempt=attempt,
                ms=round((time.monotonic() - start) * 1000),
            )
            try:
                hit = best_match(lines, candidate["text"], meta)
                check_bounds(hit, region)
            except Stop as reason:
                expanded = region
                # Jitter the crop once before the usual wider searches.
                # Never discard an anchor established by a partially visible hit.
                if (
                    stage == "locate"
                    and attempt == 1
                    and region != full
                    and reason.code in {"TEXT_NOT_FOUND", "TEXT_LOW_CONFIDENCE"}
                ):
                    dx, dy = max(1, region.width // 4), max(1, region.height // 4)
                    expanded = View(
                        max(0, region.left - dx), max(0, region.top - dy),
                        min(w, region.right + dx), min(h, region.bottom + dy),
                    )
                elif (
                    reason.code == "TEXT_NOT_FOUND"
                    and region != full
                    and stage != "preflight"
                    and (not local or misses == 0)
                ):
                    misses += 1
                    base = region if clips else initial
                    expanded = expand_search(base, w, h) if misses == 1 else full
                elif reason.code == "TEXT_CLIPPED" and clips < 2:
                    clips += 1
                    expanded = expand(region, hit.box, w, h)
                    anchor = anchor or hit.center
                if expanded != region:
                    self.run.event(
                        "ocr.expanded",
                        **meta,
                        code=reason.code,
                        expanded=expanded.bounds(),
                    )
                    region = expanded
                    continue
                if (
                    local
                    and anchor is None
                    and reason.code in {"TEXT_NOT_FOUND", "TEXT_AMBIGUOUS"}
                ):
                    self.run.event("resolver.lookup", **meta, code=reason.code)
                    return None, lines, region
                self.run.event("ocr.rejected", **meta, code=reason.code)
                raise
            if anchor and not (
                hit.box.left <= anchor[0] < hit.box.right
                and hit.box.top <= anchor[1] < hit.box.bottom
            ):
                self.run.event("ocr.rejected", **meta, code="TEXT_MOVED")
                raise Stop("TEXT_MOVED", "ESCALATED")
            self.run.event(
                "ocr.matched",
                **meta,
                box=hit.box.bounds(),
                nativePoint=hit.center,
            )
            return replace(hit, region=region), lines, region


def expand_search(region, width, height):
    """Add two rings on a miss before searching the entire native capture."""
    dx, dy = math.ceil(2 * width / CELLS), math.ceil(2 * height / CELLS)
    return View(
        max(0, region.left - dx),
        max(0, region.top - dy),
        min(width, region.right + dx),
        min(height, region.bottom + dy),
    )


def expand(region, box, width, height):
    """Grow only touched edges by one virtual cell, within the same capture."""
    dx, dy = math.ceil(width / CELLS), math.ceil(height / CELLS)
    return View(
        max(0, region.left - dx) if box.left <= region.left else region.left,
        max(0, region.top - dy) if box.top <= region.top else region.top,
        min(width, region.right + dx) if box.right >= region.right else region.right,
        min(height, region.bottom + dy)
        if box.bottom >= region.bottom
        else region.bottom,
    )
