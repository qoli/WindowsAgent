"""Bind one ScreenParser box to a virtual cell of the proposed frame."""

import json
import math
from pathlib import Path

from .runtime import Stop
from .view import CELLS, check_poi, difference

MODEL = json.loads(
    (
        Path(__file__).resolve().parents[2] / "internal/screenparser/profile.json"
    ).read_text()
)["model"]
LABELS = MODEL["labels"]


def resolve(frame, candidate, report):
    w, h = frame.image.size
    col, row = check_poi(candidate["poi"])
    hits = []
    try:
        source = report["frame"]
        if (
            report["status"] != "ok"
            or report["provider"] != "DirectML"
            or report["runtime"] != "screenparser-onnx-dml-v1"
            or report["model"]["sha256"] != MODEL["sha256"]
            or report["targetExecutable"] != frame.binding.exe
            or (source["artifactId"], source["width"], source["height"])
            != (frame.id, w, h)
        ):
            raise Stop("ELEMENT_SOURCE_MISMATCH")
        for detection in report["detections"]:
            if detection["label"] != candidate["type"]:
                continue
            score = detection["confidence"]
            left, top, right, bottom = (
                detection["bboxPixels"][key]
                for key in ("left", "top", "right", "bottom")
            )
            if not (
                0 <= left < right <= w and 0 <= top < bottom <= h and 0 <= score <= 1
            ):
                raise Stop("INVALID_ELEMENT_BOX")
            x, y = (left + right) / 2, (top + bottom) / 2
            if (int(x * CELLS / w) + 1, int(y * CELLS / h) + 1) == (col, row):
                hits.append(
                    (
                        (int(x), int(y)),
                        (int(left), int(top), math.ceil(right), math.ceil(bottom)),
                        score,
                    )
                )
    except (KeyError, TypeError, ValueError) as error:
        raise Stop("INVALID_ELEMENT_REPORT") from error
    if not hits:
        raise Stop("ELEMENT_NOT_FOUND", "ESCALATED")
    if len(hits) != 1:
        raise Stop("ELEMENT_AMBIGUOUS", "ESCALATED")
    point, box, score = hits[0]
    if score < 0.5 or min(box[2] - box[0], box[3] - box[1]) < 4:
        raise Stop("ELEMENT_UNCERTAIN", "ESCALATED")

    def preflight(fresh):
        if (
            fresh.binding is not frame.binding
            or fresh.image.size != frame.image.size
            or difference(frame.image.crop(box), fresh.image.crop(box)) > 5
            or difference(frame.image, fresh.image, point) > 5
        ):
            raise Stop("ELEMENT_CHANGED", "ESCALATED")

    return point, box, score, preflight
