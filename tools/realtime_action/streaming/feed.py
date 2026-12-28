"""Latest-only RGB stream. Acquisition time, publication time and dispatch time are distinct."""

from __future__ import annotations

import hashlib
import json
import math
import time
from dataclasses import dataclass
from pathlib import Path
from threading import Condition, Event, Thread
from typing import Protocol

from PIL import Image, ImageChops


class Halt(Exception):
    """Stop the current episode without dispatching any more proposals."""


def ms() -> float:
    return time.monotonic_ns() / 1_000_000


def dump(path: Path, data) -> None:
    tmp = path.with_suffix(path.suffix + ".writing")
    tmp.write_text(json.dumps(data, ensure_ascii=False, indent=2), encoding="utf-8")
    tmp.replace(path)


@dataclass(frozen=True)
class Frame:
    seq: int
    start: float
    ready: float
    image: Image.Image
    identity: tuple
    stamp: str
    meta: dict

    def note(self) -> dict:
        return dict(
            self.meta,
            seq=self.seq,
            start=self.start,
            ready=self.ready,
            frame=self.stamp,
        )


Point = tuple[int, int]
Rect = tuple[int, int, int, int]


def overlaps(a: Rect, b: Rect) -> bool:
    """Native pixel rectangles have exclusive right and bottom edges."""
    return a[0] < b[2] and b[0] < a[2] and a[1] < b[3] and b[1] < a[3]


@dataclass(frozen=True)
class Superseded:
    """The adapter discarded this proposal before attempting any input."""

    reason: str


class Surface(Protocol):
    """The Harness supplies one bounded, foreground-bound adapter per episode."""

    name: str

    def receive(
        self, seq: int, stop: Event
    ) -> tuple[float, Image.Image, tuple, dict] | None:
        """Return monotonic acquisition start in ms, immutable RGB, identity and metadata.
        Respect stop and bound I/O. Return None only for an idle interval.
        """
        ...

    def retain(self, path: Path, image: Image.Image, meta: dict) -> None:
        """Save the corresponding lossless frame in the private evidence directory."""
        ...

    def permit(self, frame: Frame, operation: str, point: Point) -> bool:
        """Deny-only policy. Never suggest or substitute an input."""
        ...

    def dispatch(
        self, frame: Frame, operation: str, point: Point, turn: int
    ) -> dict | Superseded:
        """Return Superseded only for known pre-send drift. Raise on uncertain sends."""
        ...


class Feed:
    """One writer. The consumer cannot accidentally replay a queue of pre-input frames."""

    def __init__(self, root: Path, source: Surface):
        self.root = root
        self.source = source
        self.cv = Condition()
        self.stop = Event()
        self.error = None
        self.newest = None
        self.last = 0
        self.worker = Thread(target=self._produce, name="realtime-capture", daemon=True)

    def _produce(self):
        try:
            with (self.root / "stream.jsonl").open("x", encoding="utf-8") as log:
                while not self.stop.is_set():
                    sample = self.source.receive(self.last + 1, self.stop)
                    if sample is None:
                        continue
                    start, image, identity, meta = sample
                    if (
                        not math.isfinite(start)
                        or start > ms()
                        or (self.newest and self.newest.start >= start)
                    ):
                        raise Halt("INVALID_CAPTURE_CLOCK")
                    if image.mode != "RGB" or min(image.size) < 1 or not identity:
                        raise Halt("INVALID_FRAME")
                    stamp = hashlib.sha256(image.tobytes()).hexdigest()
                    path = self.root / "pixels" / (stamp + ".png")
                    if not path.exists():
                        self.source.retain(path, image, meta)
                    with self.cv:
                        frame = Frame(
                            self.last + 1, start, ms(), image, identity, stamp, meta
                        )
                        print(
                            json.dumps(frame.note(), ensure_ascii=False),
                            file=log,
                            flush=True,
                        )
                        self.last = frame.seq
                        self.newest = frame
                        self.cv.notify_all()
        except BaseException as exc:
            with self.cv:
                self.error = exc
                self.cv.notify_all()

    def latest(self, after=0, seq=0, timeout=6) -> Frame:
        with self.cv:
            ready = self.cv.wait_for(
                lambda: self.error
                or self.stop.is_set()
                or (
                    self.newest and self.newest.seq > seq and self.newest.start > after
                ),
                timeout,
            )
            if self.error:
                raise self.error
            if not ready or self.stop.is_set():
                raise Halt("CAPTURE_INTERRUPTED")
            return self.newest

    def __enter__(self):
        (self.root / "pixels").mkdir()
        self.worker.start()
        return self

    def __exit__(self, exc_type, *_):
        self.stop.set()
        self.worker.join(19)
        if self.worker.is_alive():
            raise Halt("CAPTURE_STOP_TIMEOUT")
        if self.error and exc_type is None:
            raise self.error


def _changes(a, b):
    r, g, b = ImageChops.difference(a, b).split()
    return ImageChops.lighter(ImageChops.lighter(r, g), b)


def _fraction(a, b):
    diff = _changes(a, b)
    return 1 - sum(diff.histogram()[:19]) / (diff.width * diff.height)


def drift(
    a: Frame, b: Frame, point: Point | None, *, motion_region: Rect | None = None
) -> bool:
    """Reject superseded proposals, including when only a small visible label changed."""
    if a.identity != b.identity or a.image.size != b.image.size:
        return True
    if a.stamp == b.stamp:
        return False
    if _fraction(a.image.resize((320, 180)), b.image.resize((320, 180))) > 0.008:
        return True
    if point is not None:
        x, y = point
        rect = (x - 36, y - 18, x + 36, y + 18)
        if _fraction(a.image.crop(rect), b.image.crop(rect)) > 0.038:
            return True
    changes = _changes(a.image, b.image)
    if point is not None and motion_region and not overlaps(rect, motion_region):
        # Only exempt small, isolated motion. The whole scene and pointer
        # checks above always see the original images, as does the model.
        box = changes.getbbox()
        left, top, right, bottom = motion_region
        if (
            box
            and left <= box[0]
            and top <= box[1]
            and box[2] <= right
            and box[3] <= bottom
        ):
            return False
    # Overlap tiles so a glyph on a boundary is not split into four sub-threshold
    # pieces. Antialiased strokes can move by far less than half the channel range.
    mask = changes.point([0] * 61 + [1] * 195)
    box = mask.getbbox()
    if not box:
        return False
    for y in range(box[1] // 16 * 16, box[3], 16):
        for x in range(box[0] // 16 * 16, box[2], 16):
            if mask.crop((x, y, x + 32, y + 32)).histogram()[1] >= 9:
                return True
    return False
