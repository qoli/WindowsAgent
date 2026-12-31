"""Local rolling journal. Keep no more than 72 hours when updating or reading the journal."""

import json
import os
import re
import subprocess
import tempfile
import time
import uuid
from datetime import datetime, timedelta, timezone
from pathlib import Path

from market import require
from policy import FLOOR, HIGHLIGHT

LOG = "Update-log.jsonl"
HTML = "Update-history.html"
KEEP = 72 * 60 * 60
ZONE = timezone(timedelta(hours=8))


def iso(t):
    return datetime.fromtimestamp(t, ZONE).isoformat(timespec="seconds")


def compact(p, body):
    require(not p.is_symlink(), "journal path is a link")
    fd, tmp = tempfile.mkstemp(dir=p.parent, prefix=".ange-log-", suffix=".tmp")
    try:
        with os.fdopen(fd, "wb") as f:
            f.write(body)
            f.flush()
            os.fsync(f.fileno())
        os.replace(tmp, p)
    finally:
        Path(tmp).unlink(missing_ok=True)


def jsonline(record):
    return (
        json.dumps(record, ensure_ascii=False, allow_nan=False, separators=(",", ":")) + "\n"
    ).encode("utf-8")


def retain(records, now):
    return [r for r in records if 0 <= now - r["time"] < KEEP]


def read_log(folder, now):
    p = folder / LOG
    require(not p.is_symlink(), "journal path is a link")
    rows = []
    if p.exists():
        for i, raw in enumerate(p.read_bytes().splitlines(), 1):
            if not raw.strip():
                continue
            try:
                r = json.loads(raw)
                require(
                    r["v"] == 1 and type(r["time"]) is int and r["time"] <= now, "journal timestamp"
                )
            except (ValueError, TypeError, KeyError) as e:
                raise ValueError("journal unreadable at line " + str(i)) from e
            rows.append(r)
    return retain(rows, now)


def publish(folder, rows, now):
    rows = retain(rows, now)
    compact(folder / LOG, b"".join(jsonline(r) for r in rows))
    compact(folder / HTML, history_page(rows).encode("utf8"))
    return rows


def inspect_log(folder, now=None):
    t = int(time.time()) if now is None else now
    return publish(folder, read_log(folder, t), t)


def category(exc):
    s = str(exc)
    # No paths, hostnames, URLs, response text, account or machine identifiers in persisted logs.
    if isinstance(exc, KeyboardInterrupt):
        return "INTERRUPTED"
    if isinstance(exc, subprocess.TimeoutExpired):
        return "PC_TIMEOUT"
    if isinstance(exc, json.JSONDecodeError):
        return "INVALID_JSON"
    if isinstance(exc, PermissionError):
        return "PERMISSION"
    if isinstance(exc, OSError):
        return "LOCAL_IO"
    match = re.search(r"curl: \((\d{1,3})\)", s)
    if match:
        return "CURL_" + match[1]
    for txt, code in [
        ("league", "WRONG_LEAGUE"),
        ("manually", "MANUAL_EDIT"),
        ("changed during", "CONCURRENT_EDIT"),
        ("rolled back", "OLD_SOURCE"),
        ("truncated", "INCOMPLETE_SOURCE"),
        ("stale", "STALE_SOURCE"),
        ("older report", "STALE_SOURCE"),
        ("unreachable", "RULE_SHADOW"),
        ("shadowed", "RULE_SHADOW"),
        ("SFTP", "PC_SFTP"),
        ("Windows NS4.5 differs", "PC_EDITED"),
        ("read-back", "READBACK"),
        ("no previous", "NO_BACKUP"),
        ("clock", "CLOCK"),
        ("link", "PATH_LINK"),
    ]:
        if txt.lower() in s.lower():
            return code
    if isinstance(exc, (KeyError, IndexError, AttributeError, TypeError)):
        return "DATA_SCHEMA"
    return "REJECTED"


class Journal:
    def __init__(self, folder, mode, pc, clock=time.time):
        self.folder = folder
        self.clock = clock
        self.run = uuid.uuid4().hex[:12]
        self.started = time.monotonic()
        self.stage = "check"
        t = int(clock())
        self.rows = inspect_log(folder, t)
        self.event("begin", mode=mode, pc=bool(pc))

    def event(self, kind, **fields):
        now = int(self.clock())
        if kind in ("stage", "source"):
            self.stage = fields["name"]
        row = {
            "v": 1,
            "time": now,
            "at": iso(now),
            "run": self.run,
            "event": kind,
            "stage": self.stage,
            **fields,
        }
        newer = retain(self.rows, now)
        if len(newer) != len(self.rows):
            self.rows = publish(self.folder, newer, now)
        p = self.folder / LOG
        require(not p.is_symlink(), "journal path is a link")
        with p.open("ab") as f:
            f.write(jsonline(row))
            f.flush()
            os.fsync(f.fileno())
        self.rows.append(row)

    def finish(self, status, error=None):
        fields = dict(status=status, seconds=round(time.monotonic() - self.started, 2))
        if error is not None:
            fields["code"] = category(error)
        self.event("finish", **fields)
        self.rows = publish(self.folder, self.rows, int(self.clock()))


def history_page(rows):
    safe = (
        json.dumps(rows, ensure_ascii=False, separators=(",", ":"))
        .replace("<", "\\u003c")
        .replace(">", "\\u003e")
        .replace("&", "\\u0026")
    )
    return (
        Path(__file__)
        .with_name("history-template.html")
        .read_text(encoding="utf8")
        .replace("__FLOOR__", str(FLOOR))
        .replace("__HIGHLIGHT__", str(HIGHLIGHT))
        .replace("__EVENTS__", safe)
    )
