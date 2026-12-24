"""Replay a fixed view and an optional check for obsolete work after reading.

The model sees only the current image. Later frames can cancel a proposal,
never provide a target, rewrite history or confirm an operation.
"""

import hashlib
import math
from dataclasses import replace

from ..streaming.actor import Actor, Vision
from ..streaming.feed import Frame, _fraction, ms


def _validate(frame):
    if (
        type(frame.seq) is not int
        or not frame.identity
        or frame.image.mode != "RGB"
        or not math.isfinite(frame.start)
        or not math.isfinite(frame.ready)
        or frame.start > frame.ready
        or hashlib.sha256(frame.image.tobytes()).hexdigest() != frame.stamp
    ):
        raise ValueError("invalid recorded RGB frame")


def _view(frame, box):
    if box is None:
        return frame
    left, top, right, bottom = box
    w, h = frame.image.size
    if not (0 <= left < right <= w and 0 <= top < bottom <= h):
        raise ValueError("replay region outside the source frame")
    image = frame.image.crop(box)
    return replace(
        frame, image=image, stamp=hashlib.sha256(image.tobytes()).hexdigest()
    )


def _changed(a, b):
    # Only the broad scene-change test from feed.drift. Small local changes
    # still require final validation at dispatch in a live controller.
    if a.identity != b.identity or a.image.size != b.image.size:
        return True
    if a.stamp == b.stamp:
        return False
    return _fraction(a.image.resize((320, 180)), b.image.resize((320, 180))) > 0.008


class _Superseded(Exception):
    pass


class _BeforePolicy:
    """Intercept the second request after Actor has validated the observation."""

    def __init__(self, source, check):
        self.source = source
        self.size = source.size
        self.check = check
        self.calls = 0

    def ask(self, image, prompt, maxout):
        if self.calls == 1:
            self.check()
        self.calls += 1
        return self.source.ask(image, prompt, maxout)


class ObservationReplay:
    """One recording, one guide and an optional fixed, half-open source box."""

    def __init__(self, source: Vision, guide: str, *, box=None, early_check=False):
        question, _, steps = guide.partition("\n")
        if not question.strip() or not steps.strip():
            raise ValueError("expected a visual question followed by a guide")
        if box is not None and (len(box) != 4 or any(type(v) is not int for v in box)):
            raise ValueError("expected four integer crop boundaries")
        self._source = source
        self._guide = guide
        self._box = tuple(box) if box is not None else None
        self._early = early_check
        self._seq = -1
        self._binding = None

    def propose(self, frame: Frame, history: list, *, started: float, arrivals=()):
        """Replay in milliseconds on the recording's clock.

        Supply only subsequent frames recorded before the next real input.
        The caller owns loading and validating the recording. A replay never
        dispatches inputs or treats a proposal as a verified completion.
        """
        _validate(frame)
        if (
            frame.seq <= self._seq
            or not math.isfinite(started)
            or started < frame.ready
        ):
            raise ValueError("out-of-order frame or invalid decision start")
        binding = frame.identity, frame.image.size
        if self._box and self._binding not in (None, binding):
            raise ValueError("replay region lost its binding")
        if arrivals and not self._early:
            raise ValueError("arrivals require an explicit early check")
        self._binding, self._seq = binding, frame.seq
        row = dict(seq=frame.seq, frame=frame.stamp, box=self._box, checked=None)
        begin = ms()
        view = _view(frame, self._box)
        row["view"] = view.stamp

        def check():
            cutoff = started + (ms() - begin)
            row["cutoff"] = cutoff
            latest = frame
            for candidate in arrivals:
                if not math.isfinite(candidate.ready):
                    raise ValueError("invalid publication time")
                if candidate.ready > cutoff:
                    break
                if candidate.seq <= latest.seq or candidate.ready < latest.ready:
                    raise ValueError("out-of-order publication")
                latest = candidate
            if latest is frame:
                return
            _validate(latest)
            row["checked"] = latest.seq
            if _changed(frame, latest):
                raise _Superseded

        source = _BeforePolicy(self._source, check) if self._early else self._source
        actor = Actor(source)
        try:
            action = actor.decide(view, self._guide, history, row)
        except _Superseded:
            row.update(
                status="superseded", action=None, point=None, total_ms=ms() - begin
            )
            return row
        point = None
        status = "proposed" if action else "invalid_output"
        if action and action["target"]:
            point = actor.locate(view, action["target"], row)
            if point is None:
                status = "invalid_point"
            elif self._box:
                point = point[0] + self._box[0], point[1] + self._box[1]
        row.update(status=status, action=action, point=point, total_ms=ms() - begin)
        return row
