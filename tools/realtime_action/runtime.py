import datetime
import json
import os
import time
import uuid
from pathlib import Path


class Stop(Exception):
    def __init__(self, code, state="FAILED"):
        super().__init__(code)
        self.code, self.state = code, state


class Budget:
    """Cooperative deadline and STOP sentinel shared by the Windows transports."""

    def __init__(self, path, seconds):
        self.path = path
        self.start = time.monotonic()
        self.end = self.start + seconds
        self.cancelled = False

    def check(self, minimum=0):
        if self.cancelled or (self.path / "STOP").exists():
            raise Stop("STOP_REQUESTED", "CANCELLED")
        remaining = self.end - time.monotonic()
        if remaining <= minimum:
            raise Stop("DEADLINE")
        return remaining

    def pause(self, seconds):
        end = time.monotonic() + seconds
        while time.monotonic() < end:
            self.check()
            time.sleep(min(0.1, max(0, end - time.monotonic())))


class Run(Budget):
    """Private append-only per-run evidence. Only one producer, no replay of input."""

    def __init__(self, seconds):
        self.id = uuid.uuid4().hex
        super().__init__(
            Path.home() / ".local/state/windowsagent/realtime" / self.id, seconds
        )
        self.path.mkdir(mode=0o700, parents=True)
        self.path = self.path.resolve(strict=True)
        self.seq = 0

    def event(self, kind, **data):
        self.seq += 1
        row = dict(
            run=self.id,
            seq=self.seq,
            at=datetime.datetime.now(datetime.timezone.utc).isoformat(),
            elapsedMs=round((time.monotonic() - self.start) * 1000),
            event=kind,
            **data,
        )
        line = json.dumps(row, ensure_ascii=False, allow_nan=False)
        with (self.path / "events.jsonl").open("a", encoding="utf-8") as f:
            f.write(line + "\n")
            f.flush()
            os.fsync(f.fileno())
        print(line, flush=True)
