"""Read-only Dexter visual anchors for Rule authors. No desktop input or capture."""

import argparse
import io
import json
import os
import secrets
import threading
import time
from importlib.metadata import version

from PIL import Image, ImageDraw
from vla_client.config import JPEG_QUALITY
from vla_client.screen import ScreenPoint
from vla_client.session import EndRule, Play, PointerHow, open_once
from vla_protocol import PROTOCOL_VERSION, Platform, Rect

MODEL = "dexter-1-0.8b"
SIZE = (1366, 768)
VIEW = Rect(0, 0, *SIZE)


class _Preview:
    """One independent Play session on a shared immutable ROI."""

    def __init__(self, frame, cursor):
        self.frame, self.pos = frame, cursor
        self.commands = []
        self.frames = 0

    def position(self):
        return self.pos

    def apply(self, command):
        self.pos = command.position
        self.commands.append(command)

    def restarts(self):
        return ()

    def release_all(self):
        # This virtual device owns no OS resources.
        pass

    def newest(self, rect):
        if rect != VIEW:
            raise ValueError("unexpected capture view")
        image = self.frame.copy()
        x, y = self.pos.x, self.pos.y
        ImageDraw.Draw(image).polygon(
            [
                (x, y),
                (x + 27, y + 13),
                (x + 22, y + 18),
                (x + 22, y + 34),
                (x + 10, y + 30),
                (x, y + 30),
            ],
            fill="#e332ce",
            outline="white",
            width=2,
        )
        buf = io.BytesIO()
        image.save(buf, "JPEG", quality=JPEG_QUALITY)
        self.frames += 1
        return buf.getvalue()


def _anchor(item, commands, roi):
    downs = [c.position for c in commands if c.left_down]
    if (
        len(downs) != 1
        or commands[-1].left_down
        or any(c.right_down or c.scroll_ticks for c in commands)
    ):
        raise ValueError(f"{item}: expected one short left click and release")
    start, end = downs[0], commands[-1].position
    if abs(start.x - end.x) > 5 or abs(start.y - end.y) > 5:
        raise ValueError(f"{item}: gesture moved during press")
    left, top, right, bottom = roi
    if not (0 <= start.x < SIZE[0] and 0 <= start.y < SIZE[1]):
        raise ValueError(f"{item}: outside view")
    return {
        "item": item,
        "x": left + round(start.x * (right - left - 1) / (SIZE[0] - 1)),
        "y": top + round(start.y * (bottom - top - 1) / (SIZE[1] - 1)),
    }


def locate_many(image, *, roi, cursor, targets):
    """One source frame, one local connection and warmup, no partial results.

    roi is (left, top, right, bottom), exclusive at right/bottom.
    targets maps caller-owned labels to short visual instructions.
    """
    start = time.monotonic()
    left, top, right, bottom = roi
    x, y = cursor
    if not (
        all(type(n) is int for n in (*roi, *cursor))
        and 0 <= left <= x < right <= image.width
        and 0 <= top <= y < bottom <= image.height
        and (right - left) * 9 == (bottom - top) * 16
    ):
        raise ValueError("expected a 16:9 ROI containing the virtual cursor")
    if not (
        isinstance(targets, dict)
        and 1 <= len(targets) <= 12
        and all(
            isinstance(k, str)
            and 0 < len(k.strip()) <= 64
            and isinstance(v, str)
            and 0 < len(v.strip()) <= 256
            for k, v in targets.items()
        )
    ):
        raise ValueError("expected 1–12 labelled visual instructions")
    if PROTOCOL_VERSION != 106:
        raise RuntimeError("expected Dexter protocol 106")
    frame = image.crop(roi).convert("RGB").resize(SIZE, Image.Resampling.LANCZOS)
    point = ScreenPoint(
        round((x - left) * (SIZE[0] - 1) / (right - left - 1)),
        round((y - top) * (SIZE[1] - 1) / (bottom - top - 1)),
    )
    stopped = threading.Event()
    conn = open_once(
        "ws://127.0.0.1:18765/ws",
        os.environ.get("DEXTER_SERVER_KEY"),
        lambda *_: None,
        stopped,
        version("dexter-interfaces"),
        Platform.MACOS,
    )
    anchors, samples = [], []
    try:
        if (
            conn.config.model != MODEL
            or conn.config.control_hz != 30
            or conn.set_view(VIEW, VIEW) != VIEW
        ):
            raise RuntimeError("unexpected Dexter model, cadence or capture view")
        conn.warm_up(_Preview(frame, point).newest(VIEW))
        for item, prompt in targets.items():
            desk = _Preview(frame, point)
            begin = time.monotonic()
            play = Play(
                conn,
                conn.config,
                desk,
                desk,
                VIEW,
                prompt,
                secrets.token_hex(8),
                lambda c: c.end_session(),
                6.0,
                EndRule.RELEASE,
            )
            play.begin()
            play.run(stopped, begin + 6)
            if play.outcome.error:
                raise play.outcome.error
            conn.settle_session_replies()
            if play.outcome.end.how != PointerHow.RELEASED or not play.player.released:
                raise ValueError(f"{item}: {play.outcome.end.how.value}")
            anchors.append(_anchor(item, desk.commands, roi))
            samples.append(
                {
                    "item": item,
                    "frames": desk.frames,
                    "elapsedMs": round((time.monotonic() - begin) * 1000),
                }
            )
    finally:
        conn.close()
    return {
        "schemaVersion": 1,
        "model": MODEL,
        "protocol": PROTOCOL_VERSION,
        "anchors": anchors,
        "samples": samples,
        "elapsedMs": round((time.monotonic() - start) * 1000),
    }


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("image")
    parser.add_argument("--roi", type=int, nargs=4, required=True)
    parser.add_argument("--cursor", type=int, nargs=2, required=True)
    parser.add_argument("--targets", type=json.loads, required=True)
    args = parser.parse_args()
    with Image.open(args.image) as source:
        print(
            json.dumps(
                locate_many(
                    source, roi=args.roi, cursor=args.cursor, targets=args.targets
                )
            )
        )
