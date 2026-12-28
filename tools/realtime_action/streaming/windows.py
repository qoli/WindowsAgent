"""Foreground-scoped native Windows streaming with per-proposal identity checks."""

from __future__ import annotations

import hashlib
import json
import os
import re
from dataclasses import dataclass
from pathlib import Path
from threading import Event, Lock

from ..runtime import Budget
from .feed import Frame, Halt, Point, Rect, Superseded, drift, ms, overlaps
from .loop import Limits

_OPERATIONS = {"CLICK": "click", "RIGHT": "right-click"}


@dataclass(frozen=True)
class WindowsScope:
    exe: str
    generation: str | None = None
    operations: tuple[str, ...] = ()
    region: Rect | None = None
    pid: int | None = None
    additional_foregrounds: tuple[str, ...] = ()
    motion_region: Rect | None = None

    def __post_init__(self):
        if not isinstance(self.additional_foregrounds, tuple):
            raise ValueError("expected a tuple of additional foreground executables")
        names = (self.exe, *self.additional_foregrounds)
        for name in names:
            if not isinstance(name, str) or not re.fullmatch(
                r'[^/\\:*?"<>|\x00-\x1f]+\.exe', name, re.IGNORECASE
            ):
                raise ValueError("expected a foreground executable name")
        if len(set(map(str.casefold, names))) != len(names):
            raise ValueError("duplicate foreground executable")
        if self.pid is not None and (
            type(self.pid) is not int or not 0 < self.pid <= 0xFFFFFFFF
        ):
            raise ValueError("invalid foreground process ID")
        if self.generation is not None and not re.fullmatch(
            "[a-f0-9]{64}", self.generation
        ):
            raise ValueError("invalid Rule generation")
        if not isinstance(self.operations, tuple) or any(
            op not in _OPERATIONS for op in self.operations
        ):
            raise ValueError("expected a tuple of permitted pointer operations")
        for rect in (self.region, self.motion_region):
            if rect is None:
                continue
            if (
                not self.operations
                or not isinstance(rect, tuple)
                or len(rect) != 4
                or any(type(n) is not int for n in rect)
                or not (0 <= rect[0] < rect[2] and 0 <= rect[1] < rect[3])
            ):
                raise ValueError("expected a nonempty native rectangle in input mode")
        if self.motion_region and (
            not self.region or overlaps(self.region, self.motion_region)
        ):
            raise ValueError("motion region requires a separate, disjoint input region")


class _Session(Budget):
    """Serialized by WindowsSurface. Preserve invocation IDs even on uncertain sends."""

    def event(self, kind, **data):
        with (self.path / "windows.jsonl").open("a", encoding="utf-8") as log:
            print(json.dumps(dict(at=ms(), event=kind, **data)), file=log, flush=True)
            if kind.startswith("input."):
                os.fsync(log.fileno())


class WindowsSurface:
    """Only the producer, dispatch preflight and post-stop reader can capture."""

    name = "windows-native-png"

    def __init__(self, root: Path, helper: Path, scope: WindowsScope, limits: Limits):
        from ..windows import Windows

        if bool(scope.operations) != bool(limits.actions):
            raise ValueError(
                "input needs both explicit operations and a positive action budget"
            )
        self.scope = scope
        self.limits = limits
        self.session = _Session(Path(root).resolve(), limits.seconds)
        self.client = Windows(
            self.session, scope.exe, scope.generation, Path(helper).resolve(strict=True)
        )
        self.lock = Lock()
        self.pending = Event()
        self.failed = False
        self.completed = 0
        self.allowed = {
            name.casefold() for name in (scope.exe, *scope.additional_foregrounds)
        }
        self.bindings = {}
        self.monitor = None
        self.epoch = 0
        self.identity = None

    def _check_binding(self, target):
        name = target.exe.casefold()
        if name not in self.allowed:
            raise Halt("FOREGROUND_NOT_ALLOWED")
        if (
            name == self.scope.exe.casefold()
            and self.scope.pid is not None
            and target.pid != self.scope.pid
        ):
            raise Halt("FOREGROUND_CHANGED")
        if name in self.bindings and target.identity != self.bindings[name].identity:
            raise Halt("FOREGROUND_CHANGED")

    def _capture(self, *, proof=False):
        start = ms()
        previous = self.client.binding
        frame = self.client.capture(
            native_png=True,
            next_turn=bool(self.scope.additional_foregrounds) and not proof,
            check_binding=self._check_binding,
        )
        d = self.client.last_capture
        monitor = d["monitor"]
        b = frame.binding
        device = monitor["device_name"]
        if (
            not device
            or (monitor["width"], monitor["height"]) != frame.image.size
            or (self.monitor is not None and device != self.monitor)
        ):
            raise Halt("DISPLAY_CHANGED")
        self.monitor = device
        if previous is not b:
            # A -> B -> A invalidates proposals from the first A even when
            # the consumer never saw B and the two A frames are identical.
            self.epoch += 1
            self.bindings[b.exe.casefold()] = b
            self.identity = (
                b.pid,
                b.exe,
                b.path,
                b.rule_id,
                b.generation,
                device,
                self.epoch,
            )
            self.session.event(
                "foreground",
                epoch=self.epoch,
                source_id=frame.id,
                foreground=b.identity,
                generation=b.generation,
            )
        for rect in (self.scope.region, self.scope.motion_region):
            if rect and (rect[2] > frame.image.width or rect[3] > frame.image.height):
                raise Halt("REGION_OUTSIDE_DISPLAY")
        # The helper owns a unique private download. Retain only RGB evidence.
        download = Path(d["image_path"])
        if not download.match("go-capture-*.png"):
            raise Halt("CAPTURE_STORAGE")
        download.unlink()
        meta = dict(
            source_id=frame.id,
            foreground_epoch=self.epoch,
            source_sha=d["sha256"],
            captured=d["created_at"],
            profile=d["profile"],
            foreground=b.identity,
            monitor=monitor,
            rule=dict(
                status=d["rule"]["status"], id=b.rule_id, generation=b.generation
            ),
        )
        self.session.check()
        if ms() - start > self.limits.max_age_ms:
            raise Halt("STALE_CAPTURE")
        return start, frame.image, self.identity, meta

    def receive(self, seq, stop):
        if self.pending.is_set():
            stop.wait(0.01)
            return None
        with self.lock:
            if stop.is_set() or self.pending.is_set():
                return None
            try:
                sample = self._capture()
                if seq == 1 and self.scope.operations:
                    self.client.idle()
                return sample
            except BaseException:
                self.failed = True
                raise

    @staticmethod
    def retain(path, image, meta):
        with path.open("xb") as f:
            image.save(f, format="PNG", compress_level=1)

    def permit(self, frame: Frame, operation: str, point: Point) -> bool:
        if (
            operation not in self.scope.operations
            or not self.identity
            or frame.meta.get("foreground", {}).get("executableName", "").casefold()
            not in self.allowed
            or frame.image.size != self.client.size
            or not isinstance(point, tuple)
            or len(point) != 2
            or any(type(n) is not int for n in point)
        ):
            return False
        left, top, right, bottom = self.scope.region or (0, 0, *frame.image.size)
        return left <= point[0] < right and top <= point[1] < bottom

    def _evidence(self, filename, *, proof=False):
        start, image, identity, meta = self._capture(proof=proof)
        stamp = hashlib.sha256(image.tobytes()).hexdigest()
        self.retain(self.session.path / filename, image, meta)
        return Frame(0, start, ms(), image, identity, stamp, dict(meta, file=filename))

    def dispatch(self, frame, operation, point, turn):
        self.pending.set()
        try:
            with self.lock:
                if (
                    self.failed
                    or self.completed >= self.limits.actions
                    or not self.permit(frame, operation, point)
                ):
                    raise Halt("INPUT_NOT_PERMITTED")
                self.session.check(1)
                if frame.identity != self.identity:
                    return Superseded("FOREGROUND_CHANGED")
                fresh = self._evidence(f"preflight-{turn}.png")
                self.session.event("preflight", turn=turn, **fresh.note())
                if frame.identity != fresh.identity:
                    return Superseded("FOREGROUND_CHANGED")
                if drift(frame, fresh, point, motion_region=self.scope.motion_region):
                    return Superseded("SCENE_CHANGED")
                if not self.permit(fresh, operation, point):
                    raise Halt("INPUT_NOT_PERMITTED")
                self.client.installation()
                self.client.idle()
                if ms() - fresh.start > self.limits.max_age_ms:
                    raise Halt("STALE_CAPTURE")
                self.session.event(
                    "input.proposed", turn=turn, operation=operation, point=point
                )
                result = self.client.invoke_result(_OPERATIONS[operation], point)
                out = result["output"]
                if (
                    out.get("backend") != "sendinput-pointer"
                    or out.get("button")
                    != ("LEFT" if operation == "CLICK" else "RIGHT")
                    or out.get("holdMs") != 60
                ):
                    raise Halt("INPUT_RECEIPT")
                if operation == "RIGHT" or "observed" in out:
                    self.client.check_observed(out)
                self.client.cursor = point
                self.completed += 1
                return result
        except BaseException:
            self.failed = True
            raise
        finally:
            self.pending.clear()

    def proof(self, finished: float, expected_epoch: int) -> Frame:
        """Used only after Feed.__exit__ has joined the producer."""
        with self.lock:
            if self.failed or not self.identity:
                raise Halt("NO_BOUND_FOREGROUND")
            self.session.check()
            if expected_epoch != self.epoch:
                raise Halt("FOREGROUND_CHANGED")
            frame = self._evidence("proof.png", proof=True)
            if not finished < frame.start <= ms():
                raise Halt("INVALID_PROOF_TIME")
            self.client.installation()
            if ms() - frame.start > self.limits.max_age_ms:
                raise Halt("STALE_CAPTURE")
            return frame
