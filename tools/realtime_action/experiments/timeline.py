"""Measure retries between recorded inputs, without inventing an input receipt."""

import math
from bisect import bisect_right

from ..streaming.feed import drift, ms
from .observation import ObservationReplay, _validate


class TimelineReplay:
    """One clip. Reset the clock and history only at real receipt boundaries."""

    def __init__(self, source, guide, *, early_check=False):
        self._trial = ObservationReplay(source, guide, early_check=early_check)
        self._early = early_check
        self._until = None

    def interval(
        self, frames, history, *, barrier, started, until, max_age_ms, attempts
    ):
        """Stop at the first drift-checked proposal or the end of usable evidence.

        Times are in ms on the recording clock. Feed only frames acquired
        after the previous receipt and published by the next historical input.
        No permission check, dispatch, execution or completion is simulated.
        """
        if (
            not all(math.isfinite(t) for t in (barrier, started, until, max_age_ms))
            or not barrier <= started <= until
            or (self._until is not None and barrier < self._until)
            or max_age_ms <= 0
            or type(attempts) is not int
            or attempts < 1
        ):
            raise ValueError("invalid replay interval or limits")
        frames = tuple(frames)
        ready = []
        last_start, last_seq = barrier, -1
        for f in frames:
            if (
                type(f.seq) is not int
                or not last_start < f.start <= f.ready <= until
                or f.seq <= last_seq
                or (ready and f.ready < ready[-1])
            ):
                raise ValueError("invalid frame order or input boundary")
            last_start, last_seq = f.start, f.seq
            ready.append(f.ready)
        self._until = until
        now = started
        log = []

        def finish(status):
            return dict(status=status, total_ms=now - started, attempts=log)

        for _ in range(attempts):
            index = bisect_right(ready, now) - 1
            if index < 0:
                return finish("no_frame")
            f = frames[index]
            if now - f.start > max_age_ms:
                return finish("aged")
            row = self._trial.propose(
                f,
                history,
                started=now,
                arrivals=frames[index + 1 :] if self._early else (),
            )
            log.append(row)
            row["started"] = now
            now += row["total_ms"]
            row["end"] = now
            if now > until:
                return finish("past_interval")
            if row["status"] == "superseded":
                continue
            if row["status"] != "proposed":
                return finish(row["status"])
            if row["action"]["op"] == "WAIT":
                return finish("wait")

            # Like the controller, require a newer publication even for DONE.
            if index + 1 == len(ready) or ready[index + 1] > now + 6000:
                return finish("no_guard")
            row["wait_ms"] = max(0, ready[index + 1] - now)
            now = max(now, ready[index + 1])
            guard = frames[bisect_right(ready, now) - 1]
            if now - guard.start > max_age_ms:
                return finish("aged_guard")
            _validate(guard)
            begin = ms()
            changed = drift(f, guard, row["point"])
            cost = ms() - begin
            now += cost
            row.update(guard=guard.seq, guard_frame=guard.stamp, guard_ms=cost, end=now)
            if now > until:
                return finish("past_guard")
            if not changed:
                return finish("candidate")
            row["status"] = "guard_rejected"
        return finish("budget")
