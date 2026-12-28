"""Bounded local controller. No planner callback, scripted navigation or queued inputs."""

from __future__ import annotations

import hashlib
import json
import math
import traceback
from dataclasses import asdict, dataclass
from datetime import datetime, timezone
from pathlib import Path

from .actor import Actor, Vision
from .feed import Feed, Frame, Halt, Point, Rect, Superseded, Surface, drift, dump, ms


@dataclass(frozen=True)
class Limits:
    decisions: int = 18
    actions: int = 8
    seconds: float = 100
    repeat: int = 2
    max_age_ms: float = 1700

    def __post_init__(self):
        if not all(type(n) is int for n in (self.decisions, self.actions, self.repeat)):
            raise ValueError("integer counts required")
        if self.actions < 0 or min(self.decisions, self.repeat) < 1:
            raise ValueError("invalid episode limits")
        for value in (self.seconds, self.max_age_ms):
            if not math.isfinite(value) or value <= 0:
                raise ValueError("invalid time limit")


def _hash(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def _nearby(last, frame, op, point):
    if not last or last[0] != op or last[1] != frame.identity:
        return False
    return max(abs(x - y) for x, y in zip(point, last[2])) <= max(
        10, frame.image.width * 0.009
    )


class _Episode:
    def __init__(
        self, root, source, vision, guide, limits, verify_after_done, motion_region
    ):
        self.root = root
        self.source = source
        self.feed = Feed(root, source)
        self.actor = Actor(vision)
        self.guide = guide
        self.limits = limits
        self.start = self.barrier = ms()
        self.deadline = self.start + limits.seconds * 1000
        self.seen = self.attempts = self.inputs = self.blocked = 0
        self.previous = None
        self.verify_after_done = verify_after_done
        self.motion_region = motion_region
        self.terminal_frame = None
        self.active_identity = None
        self.history_start = 0
        self.trace = []
        self.history = []

    def check(self):
        if (self.root / "STOP").exists():
            raise Halt("CANCELLED")
        if ms() >= self.deadline:
            raise Halt("DEADLINE")

    def latest(self, after=0, seq=0) -> Frame:
        self.check()
        f = self.feed.latest(
            after, seq, timeout=min(6, max(0, (self.deadline - ms()) / 1000))
        )
        self.check()
        if ms() - f.start > self.limits.max_age_ms:
            raise Halt("STALE_CAPTURE")
        return f

    def save(self):
        dump(self.root / "trace.json", self.trace)

    def change(
        self, point: Point | None, current: Frame, *earlier: Frame
    ) -> str | None:
        for frame in earlier:
            if (
                frame.identity != current.identity
                or frame.image.size != current.image.size
            ):
                return "BINDING_CHANGED"
            if drift(frame, current, point, motion_region=self.motion_region):
                return "SCENE_CHANGED"
        return None

    def propose(self, turn):
        f = self.latest(self.barrier, self.seen)
        if self.active_identity != f.identity:
            # Keep the complete audit trail, but a repeated reading on a different
            # foreground says nothing about the effect of the last click here.
            self.active_identity = f.identity
            self.history_start = len(self.history)
        history = self.history[self.history_start :]
        row = dict(
            turn=turn,
            seq=f.seq,
            skipped=f.seq - self.seen - 1,
            frame=f.stamp,
            started=ms(),
            barrier=self.barrier,
            history=history,
            status="thinking",
        )
        self.trace.append(row)
        self.seen = f.seq
        a = self.actor.decide(f, self.guide, history, row)
        row.update(action=a, policy_end=ms())
        self.check()
        if not a:
            return "invalid_output"
        op = a["op"]
        if op == "WAIT":
            self.history.append(dict(op=op, observed=a["verdict"]))
            self.barrier = row["policy_end"]
            return "wait"
        point = None
        if op in ("CLICK", "RIGHT"):
            # A last action must still leave room for a post-receipt observation.
            if turn == self.limits.decisions or self.inputs >= self.limits.actions:
                return "input_budget"
            point = self.actor.locate(f, a["target"], row)
            row["point"] = point
            if point is None:
                return "invalid_point"
        row["inference_end"] = ms()
        guard = self.latest(seq=f.seq)
        row.update(guard=guard.seq, guard_frame=guard.stamp)
        if change := self.change(point, guard, f):
            if op != "DONE" or not self.verify_after_done or change != "SCENE_CHANGED":
                row["discard"] = change
                return "superseded"
            # This stops input only. The Windows caller requires a fresh,
            # independent postcondition read even when pixels are changing.
            row["changed_before_verification"] = True
        if op == "DONE":
            self.terminal_frame = guard
            return "model_done"
        if op == "HANDOFF":
            return "handoff"
        return self.issue(f, guard, a, point, row)

    def issue(self, f: Frame, guard: Frame, a: dict, point: Point, row: dict):
        op = a["op"]
        allowed = self.source.permit(guard, op, point)
        if type(allowed) is not bool:
            raise Halt("INVALID_GUARD")
        row["allowed"] = allowed
        if not allowed:
            self.blocked += 1
            self.history.append(
                dict(op="VETO", target=a["target"], observed=a["verdict"])
            )
            self.barrier = ms()
            return "guard_stop" if self.blocked >= 2 else "veto"
        current = self.latest()
        row["dispatch_frame"] = current.seq
        if change := self.change(point, current, f, guard):
            row["discard"] = change
            return "superseded"
        again = _nearby(self.previous, f, op, point)
        attempts = self.attempts + 1 if again else 1
        if attempts > self.limits.repeat:
            return "repeat_limit"
        # Persist the exact proposal first. A partial send must never be automatically retried.
        row["status"] = "prepared"
        self.save()
        final = self.latest()
        if final.seq != current.seq and (
            change := self.change(point, final, current, f, guard)
        ):
            row["discard"] = change
            return "superseded"
        self.check()
        row.update(status="sending", dispatch_frame=final.seq, sent=ms())
        self.inputs += 1
        receipt = self.source.dispatch(final, op, point, row["turn"])
        self.barrier = ms()
        if isinstance(receipt, Superseded):
            self.inputs -= 1
            row["preflight_started"] = row.pop("sent")
            row["discard"] = receipt.reason
            return "superseded"
        self.previous = (op, f.identity, point)
        self.attempts = attempts
        row.update(receipt=receipt, finished=self.barrier)
        if not isinstance(receipt, dict) or not receipt:
            raise Halt("MISSING_RECEIPT")
        self.history.append(
            dict(
                op=op,
                target=a["target"],
                xy=row["position"]["raw"],
                attempt=attempts,
                observed=a["verdict"],
            )
        )
        return "issued"

    def execute(self, provenance):
        digest = _hash(self.guide.encode())
        manifest = dict(
            guide=self.guide,
            sha256=digest,
            source=self.source.name,
            start=self.start,
            limits=asdict(self.limits),
            motion_region=self.motion_region,
            verify_after_done=self.verify_after_done,
            model_size=self.actor.size,
            time=datetime.now(timezone.utc).isoformat(),
            provenance=provenance,
            sources={
                p.name: _hash(p.read_bytes())
                for p in Path(__file__).parent.glob("*.py")
            },
        )
        dump(self.root / "manifest.json", manifest)
        end = "budget"
        reason = None
        try:
            with self.feed:
                for turn in range(1, self.limits.decisions + 1):
                    status = self.propose(turn)
                    row = self.trace[-1]
                    row["status"] = status
                    row.setdefault("finished", ms())
                    self.save()
                    if status not in ("issued", "superseded", "veto", "wait"):
                        end = status
                        break
        except (Exception, KeyboardInterrupt) as exc:
            reason = str(exc) or type(exc).__name__
            end = "halt" if isinstance(exc, (Halt, KeyboardInterrupt)) else "error"
            (self.root / "exception.log").write_text(
                traceback.format_exc(), encoding="utf-8"
            )
            self.save()
        finished = ms()
        summary = dict(
            end=end,
            reason=reason,
            elapsed_ms=round(finished - self.start, 2),
            finished=finished,
            decisions=len(self.trace),
            inputs=self.inputs,
            frames=self.feed.last,
            blocked=self.blocked,
            sha256=digest,
            history=self.history,
        )
        if end == "model_done" and self.verify_after_done:
            summary["terminal_frame"] = self.terminal_frame.note()
        dump(self.root / "end.json", summary)
        if end != "model_done":
            dump(
                self.root / "handoff.json",
                dict(
                    **summary,
                    last=self.trace[-1] if self.trace else None,
                    latest=self.feed.newest.note() if self.feed.newest else None,
                ),
            )
        return summary


def run(
    root: Path,
    source: Surface,
    vision: Vision,
    guide: str,
    limits: Limits = Limits(),
    *,
    provenance: dict | None = None,
    verify_after_done: bool = False,
    motion_region: Rect | None = None,
) -> dict:
    """Run one immutable guide. model_done is a claim awaiting separate verification."""
    question, sep, instructions = guide.partition("\n")
    if not sep or not question.strip() or not instructions.strip():
        raise ValueError("expected a visual question followed by a guide")
    root = Path(root).resolve()
    if root.is_relative_to(Path(__file__).resolve().parents[3]):
        raise ValueError("store private session evidence outside the checkout")
    root.mkdir(mode=0o700, parents=True, exist_ok=False)
    return _Episode(
        root, source, vision, guide, limits, verify_after_done, motion_region
    ).execute(provenance or {})


def assess(root: Path, *, observed_at: float, matched: bool, evidence: dict) -> dict:
    """Record an independent post-run observation. This has no path back to the actor."""
    root = Path(root)
    end = json.loads((root / "end.json").read_text(encoding="utf-8"))
    if (
        not end["finished"] < observed_at <= ms()
        or type(matched) is not bool
        or not evidence
    ):
        raise ValueError("expected new post-episode evidence")
    result = dict(
        observed_at=observed_at,
        matched=matched,
        end=end["end"],
        accepted=end["end"] == "model_done" and matched,
        evidence=evidence,
    )
    with (root / "assessment.json").open("x", encoding="utf-8") as file:
        json.dump(result, file, ensure_ascii=False, indent=2)
    if end["end"] == "model_done" and not matched:
        dump(root / "handoff.json", dict(reason="POSTCONDITION_MISMATCH", **result))
    return result
