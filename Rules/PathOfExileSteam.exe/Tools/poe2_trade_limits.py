"""Private, cross-process limits for a single Harness trade profile."""

import contextlib
import math
import os
import re
import sqlite3
import time
from email.utils import parsedate_to_datetime
from pathlib import Path

from poe2_evidence import StateError, require

CHECKOUT = Path(__file__).resolve().parents[3]
BUCKETS = ("search", "fetch", "travel")
TRIPLE = re.compile(r"^([0-9]{1,10}):([0-9]{1,10}):([0-9]{1,10})$")


def private_home():
    configured = os.getenv("POE2_TRADE_HOME")
    folder = (
        Path(configured)
        if configured
        else Path.home() / ".config/windowsagent/poe2-trade"
    )
    require(folder.exists(), "TRADE_HOME_NOT_CONFIGURED")
    require(
        os.name == "posix"
        and folder.is_absolute()
        and not folder.is_symlink()
        and folder.is_dir()
        and not folder.resolve().is_relative_to(CHECKOUT),
        "PRIVATE_TRADE_HOME_REQUIRED",
    )
    folder = folder.resolve()
    mode = folder.stat()
    require(
        mode.st_uid == os.getuid() and not mode.st_mode & 0o077,
        "PRIVATE_TRADE_HOME_REQUIRED",
    )
    return folder


def private_file(path):
    require(not path.is_symlink(), "PRIVATE_TRADE_FILE_REQUIRED")
    if path.exists():
        meta = path.stat()
        require(
            path.is_file()
            and meta.st_uid == os.getuid()
            and meta.st_nlink == 1
            and not meta.st_mode & 0o077,
            "PRIVATE_TRADE_FILE_REQUIRED",
        )
        return True
    return False


def retry_after(raw, now):
    if re.fullmatch("[0-9]{1,10}", raw):
        return max(1, int(raw))
    try:
        date = parsedate_to_datetime(raw)
        if date.tzinfo:
            return max(1, math.ceil(date.timestamp() - now))
    except (TypeError, ValueError, OverflowError, OSError):
        pass
    return 60


def windows(headers):
    # Match by period. The server may reorder the state and limit arrays.
    for rule in headers.get("X-Rate-Limit-Rules", "").split(","):
        rule = rule.strip()
        if not re.fullmatch("[a-zA-Z0-9_-]{1,40}", rule):
            continue
        prefix = "X-Rate-Limit-" + rule
        limits = {}
        for raw in headers.get(prefix, "").split(","):
            match = TRIPLE.fullmatch(raw.strip())
            if match:
                maximum, period, _ = map(int, match.groups())
                if period > 0 and maximum > 0:
                    limits[period] = maximum
        for raw in headers.get(prefix + "-State", "").split(","):
            match = TRIPLE.fullmatch(raw.strip())
            if match:
                used, period, penalty = map(int, match.groups())
                yield (rule.lower(), limits.get(period), used, period, penalty)


class Ledger:
    """A lock spans the command. Each response and travel claim commits immediately."""

    def __init__(self, db):
        self.db = db
        db.executescript("""
            CREATE TABLE IF NOT EXISTS policies (bucket TEXT PRIMARY KEY, policy TEXT);
            CREATE TABLE IF NOT EXISTS cooldown (policy TEXT PRIMARY KEY, deadline REAL);
            CREATE TABLE IF NOT EXISTS attempts (approval TEXT PRIMARY KEY, created REAL);
            CREATE TABLE IF NOT EXISTS profile (id INTEGER PRIMARY KEY, revision TEXT, binding TEXT);
            CREATE TABLE IF NOT EXISTS rejected (id INTEGER PRIMARY KEY, revision TEXT);
        """)

    def bind(self, revision, binding):
        # Opaque identity for one authorized session. No account or cookie in the ledger.
        row = self.db.execute(
            "SELECT revision, binding FROM profile WHERE id=1"
        ).fetchone()
        if row and row[0] == revision:
            return row[1]
        self.db.execute(
            "INSERT OR REPLACE INTO profile VALUES (1,?,?)", (revision, binding)
        )
        return binding

    def require_active(self, revision):
        blocked = self.db.execute(
            "SELECT 1 FROM rejected WHERE revision=?", (revision,)
        ).fetchone()
        require(not blocked, "MARKET_AUTH_REQUIRED")

    def reject(self, revision):
        self.db.execute("INSERT OR REPLACE INTO rejected VALUES (1,?)", (revision,))

    def policy(self, bucket):
        row = self.db.execute(
            "SELECT policy FROM policies WHERE bucket=?", (bucket,)
        ).fetchone()
        return row[0] if row else "local/" + bucket

    def remaining(self, bucket):
        row = self.db.execute(
            "SELECT max(deadline) FROM cooldown WHERE policy IN (?, '*')",
            (self.policy(bucket),),
        ).fetchone()
        return max(0, math.ceil((row[0] or 0) - time.time()))

    def check(self, *buckets):
        for bucket in buckets:
            wait = self.remaining(bucket)
            if wait:
                failure = StateError("TRADE_COOLDOWN")
                failure.detail.update(bucket=bucket, retryAfterSeconds=wait)
                raise failure

    def observe(self, bucket, status, headers):
        now = time.time()
        policy = headers.get("X-Rate-Limit-Policy", "")
        if re.fullmatch("[a-zA-Z0-9_.-]{1,100}", policy):
            self.db.execute(
                "INSERT OR REPLACE INTO policies VALUES (?,?)", (bucket, policy)
            )
        else:
            policy = self.policy(bucket)
        duration = 0
        for _, maximum, used, period, penalty in windows(headers):
            duration = max(duration, penalty)
            if maximum is not None and used >= maximum:
                duration = max(duration, period)
        if status == 429:
            duration = max(duration, retry_after(headers.get("Retry-After", ""), now))
            # Without a policy, the affected scope is unknown.
            if policy.startswith("local/"):
                policy = "*"
        if duration:
            self.db.execute(
                "INSERT INTO cooldown VALUES (?,?) ON CONFLICT(policy) DO UPDATE "
                "SET deadline=max(deadline,excluded.deadline)",
                (policy, now + duration),
            )
        return duration

    def consumed(self, approval):
        return (
            self.db.execute(
                "SELECT 1 FROM attempts WHERE approval=?", (approval,)
            ).fetchone()
            is not None
        )

    def consume(self, approval):
        try:
            self.db.execute(
                "INSERT INTO attempts VALUES (?,?)", (approval, time.time())
            )
        except sqlite3.IntegrityError as error:
            raise StateError("APPROVAL_CONSUMED") from error


@contextlib.contextmanager
def locked_ledger(home):
    import fcntl

    path = home / "trade.sqlite3"
    guard = home / "trade.lock"
    try:
        # On macOS a BSD lock on the database itself blocks SQLite's locks.
        private_file(guard)
        fd = os.open(guard, os.O_RDWR | os.O_NOFOLLOW | os.O_CREAT, 0o600)
        with os.fdopen(fd, "r+b") as lock:
            try:
                fcntl.flock(lock.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError as exc:
                raise StateError("TRADE_BUSY") from exc
            if not private_file(path):
                os.close(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600))
            with contextlib.closing(
                sqlite3.connect(path, isolation_level=None, timeout=0)
            ) as db:
                db.execute("PRAGMA synchronous=FULL")
                yield Ledger(db)
    except (OSError, sqlite3.Error) as exc:
        raise StateError("TRADE_STORE_UNAVAILABLE") from exc
