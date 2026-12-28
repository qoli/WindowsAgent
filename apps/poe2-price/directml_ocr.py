"""Frame-bound client for WindowsAgent capture OCR. No model or pixel upload."""

from dataclasses import dataclass
import hashlib
import http.client
import json
import math
import re
import time
from typing import NamedTuple
from urllib.parse import urlsplit

from history import stamp

DETECTOR = "ppocrv6-small-det-onnx-official"
RECOGNIZER = "ppocrv6-small-rec-onnx-official-w480"
PROFILES = {"detection": "ocr/text-regions", "line": "ocr/w480"}
MAX_RESPONSE = 256 * 1024


class Reject(Exception):
    pass


class View(NamedTuple):
    left: int
    top: int
    right: int
    bottom: int

    def bounds(self):
        return tuple(self)

    def region(self):
        return dict(
            left=self.left,
            top=self.top,
            width=self.right - self.left,
            height=self.bottom - self.top,
        )

    def detector(self, width):
        # The pinned detector resizes to width 1280 with a 2048-row ceiling.
        # Widen in native pixels, preserving the original area for filtering.
        w = max(self.right - self.left, ((self.bottom - self.top) * 5 + 7) // 8)
        left = min(max(0, (self.left + self.right - w) // 2), width - w)
        return View(left, self.top, left + w, self.bottom)


@dataclass(frozen=True)
class Line:
    text: str
    box: View
    detection: float
    recognition: float

    @property
    def center(self):
        x, y, r, b = self.box
        return (x + r) // 2, (y + b) // 2


def require(value):
    if not value:
        raise Reject("OCR_EVIDENCE")


def number(value, high=1):
    require(type(value) in (float, int) and math.isfinite(value) and 0 <= value <= high)
    return value


def text(value):
    require(isinstance(value, str) and len(value) <= 1024)
    return value


def parse_line(row, crop):
    points = row["points"]
    require(isinstance(points, list) and len(points) == 4)
    xs = [number(p["x"], crop.right - crop.left - 1) for p in points]
    ys = [number(p["y"], crop.bottom - crop.top - 1) for p in points]
    require(min(xs) < max(xs) and min(ys) < max(ys))
    box = View(
        crop.left + math.floor(min(xs)),
        crop.top + math.floor(min(ys)),
        crop.left + math.ceil(max(xs)) + 1,
        crop.top + math.ceil(max(ys)) + 1,
    )
    return Line(
        text(row["text"]),
        box,
        number(row["detectionConfidence"]),
        number(row["recognitionConfidence"]),
    )


def response_error(status, body):
    try:
        code = json.loads(body)["error"]["code"]
    except (KeyError, TypeError, ValueError, RecursionError):
        code = None
    if code in ("ocr_foreground_changed", "rule_generation_conflict"):
        return "FOCUS"
    if code in ("capture_timeout", "ocr_stale", "artifact_not_found"):
        return "STALE"
    if code in (
        "ocr_source_mismatch",
        "ocr_evidence_mismatch",
        "artifact_store_corrupt",
        "invalid_request",
    ):
        return "OCR_EVIDENCE"
    if status == 429:
        return "OCR_BUSY"
    return "DIRECTML"


class FrameOCR:
    """One connection, one immutable capture. Discard evidence after this F8 request."""

    def __init__(self, origin, meta, image, deadline):
        url = urlsplit(origin)
        if (
            url.scheme not in ("http", "https")
            or not url.hostname
            or url.username is not None
            or url.password is not None
            or url.path not in ("", "/")
            or url.query
            or url.fragment
        ):
            raise Reject("DIRECTML")
        conn = (
            http.client.HTTPSConnection
            if url.scheme == "https"
            else http.client.HTTPConnection
        )
        self.conn = conn(url.hostname, url.port)
        self.deadline = deadline
        self.image = image
        self.capture = meta["id"]
        self.sha = meta["sha256"]
        self.pid = meta["foreground"]["process_id"]
        self.rule = {k: meta["rule"][k] for k in ("id", "generation")}
        self.captured = stamp(meta["created_at"])
        require(
            re.fullmatch(r"cap_\d{8}T\d{6}\.\d{9}Z_[a-f0-9]{8}", self.capture)
            and re.fullmatch("[0-9a-f]{64}", self.sha)
            and re.fullmatch("[0-9a-f]{64}", self.rule["generation"])
        )
        self.path = f"/v1/captures/{self.capture}/ocr"
        self.detections = self.lines = 0
        self.models = None
        self.line_model = None

    def summary(self):
        if not self.models:
            return ""
        m = self.models
        info = (
            f" capture={self.capture} provider={m['provider']} adapter={m['adapterIndex']}"
            f" det={m['detectionArtifactId']} rec={m['recognitionArtifactId']}"
            f" detections={self.detections} lines={self.lines}"
        )
        if self.line_model:
            info += (
                f" verify={self.line_model['artifactId']}@{self.line_model['provider']}"
            )
        return info

    def _remaining(self):
        left = self.deadline - time.monotonic()
        if left <= 0:
            raise Reject("STALE")
        return left

    def _send(self, request):
        # No system proxies, redirects, retries or alternate providers.
        try:
            self.conn.timeout = self._remaining()
            if self.conn.sock:
                self.conn.sock.settimeout(self.conn.timeout)
            self.conn.request(
                "POST",
                self.path,
                json.dumps(request).encode(),
                {"Content-Type": "application/json"},
            )
            with self.conn.getresponse() as response:
                data = response.read(MAX_RESPONSE + 1)
                self._remaining()
                if response.status != 200:
                    raise Reject(response_error(response.status, data))
                require(len(data) <= MAX_RESPONSE)
                return response.getheader("X-Request-ID"), json.loads(data)
        except TimeoutError as err:
            raise Reject("STALE") from err
        except (http.client.HTTPException, OSError) as err:
            raise Reject("DIRECTML") from err

    def _call(self, kind, crop):
        x, y, r, b = crop
        require(0 <= x < r <= self.image.width and 0 <= y < b <= self.image.height)
        region = crop.region()
        profile = PROFILES[kind]
        rid, reply = self._send(
            dict(
                expectedRule=self.rule,
                expectedProcessId=self.pid,
                sha256=self.sha,
                runtimeProfile=profile,
                region=region,
            )
        )
        require(
            reply["captureId"] == self.capture
            and reply["sha256"] == self.sha
            and reply["rule"] == self.rule
            and reply["processId"] == self.pid
            and reply["runtimeProfile"] == profile
            and reply["region"] == region
            and ("line" in reply) != ("detection" in reply)
        )
        result = reply[kind]
        evidence = result["evidence"]
        require(
            rid
            and rid == result["requestId"]
            and evidence["artifactId"] == f"{self.capture}:{x}:{y}:{r - x}:{b - y}"
            and stamp(evidence["capturedAt"]) == self.captured
            and evidence["width"] == r - x
            and evidence["height"] == b - y
            and evidence.get("preprocessing") is None
            and evidence["rgbSha256"]
            == hashlib.sha256(self.image.crop(crop.bounds()).tobytes()).hexdigest()
        )
        model = result["models" if kind == "detection" else "model"]
        require(
            model["provider"] == "DirectML"
            and type(model["adapterIndex"]) is int
            and model["adapterIndex"] == 0
        )
        return result, model

    def read(self, image, view):
        try:
            require(image is self.image and self.detections < 8)
            crop = view.detector(image.width)
            result, m = self._call("detection", crop)
            require(
                m["detectionArtifactId"] == DETECTOR
                and m["recognitionArtifactId"] == RECOGNIZER
                and m["detectionInputWidth"] == 1280
                and m["recognitionInputWidth"] == 480
                and m["recognitionInputHeight"] == 48
            )
            rows = result["regions"]
            require(isinstance(rows, list) and len(rows) <= 64)
            lines = [parse_line(row, crop) for row in rows]
            self.models = m
            self.detections += 1
            return [line for line in lines if view.left <= line.center[0] < view.right]
        except (KeyError, ValueError, TypeError, OverflowError, RecursionError) as err:
            raise Reject("OCR_EVIDENCE") from err

    def recognize(self, box):
        try:
            require(self.models and self.lines < 64)
            result, m = self._call("line", box)
            require(
                m["artifactId"] == RECOGNIZER
                and m["inputWidth"] == 480
                and m["inputHeight"] == 48
                and result["decoding"]["characterConstraint"] == "none"
            )
            value, score = text(result["text"]), number(result["confidence"])
            self.lines += 1
            self.line_model = m
            return value, score
        except (KeyError, ValueError, TypeError, OverflowError, RecursionError) as err:
            raise Reject("OCR_EVIDENCE") from err
