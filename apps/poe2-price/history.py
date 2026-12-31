"""Private PoE 2 copy & price journals. No network or game input when reading."""

from pathlib import Path
import argparse
from ledger import Ledger, stamp, open_readonly
import json
import os
import re
import time

STATE = Path.home() / ".local/state/poe2-price"
HEADER = re.compile(
    r"^\ufeff?(?:物品種類|物品類別|Item Class)[:：][^\r\n]{1,120}\r?\n(?:稀有度|Rarity)[:：][^\r\n]{1,60}\r?\n[^\r\n]{1,180}\r?\n(?:[^\r\n]{1,180}\r?\n)?--------(?:\r?\n|$)"
)
FILE = re.compile(r"\d{8}T\d{6}\.\d{9}Z-([0-9a-f]{32})\.json")
EVENTS = {
    "query",
    "response",
    "interim",
    "display",
    "cancelled",
    "unsupported",
    "received",
    "ocrMiss",
    "memoryRequested",
    "memoryMiss",
    "ocrRequested",
    "copyTimeout",
    "failure",
    "cache",
    "refreshFailed",
}


def records(path):
    if not path.is_file():
        return
    with path.open("rb") as fp:
        for line in fp:
            if not line.endswith(b"\n"):
                break
            if line.strip():
                yield json.loads(line)


class Journals:
    def __init__(self, root, league):
        self.root = root
        self.league = league
        self.store = Ledger(root)
        for name in ("items.jsonl", "quotes.jsonl"):
            path = root / name
            path.touch(mode=0o600, exist_ok=True)
            path.chmod(0o600)
            # A process killed during append may leave one incomplete row.
            # Keep a private copy, then rely on the unacknowledged queue entry.
            with path.open("r+b") as fp:
                fp.seek(0, 2)
                size = fp.tell()
                if size:
                    fp.seek(max(0, size - 524288))
                    tail = fp.read()
                    if not tail.endswith(b"\n"):
                        unfinished = tail.rsplit(b"\n", 1)[-1]
                        with (root / (name + ".incomplete")).open("ab") as damaged:
                            damaged.write(unfinished + b"\n")
                        fp.truncate(size - len(unfinished))
            self.reconcile(path)
        for (payload,) in self.store.db.execute(
            "SELECT payload FROM records WHERE mirrored=0 ORDER BY at_us"
        ).fetchall():
            row = json.loads(payload)
            self.append(row, row["id"])

    def reconcile(self, path):
        # A completed line after the cursor can be from an older client or
        # a crash between the file fsync and advancing the SQLite cursor.
        db = self.store.db
        current = path.stat()
        last = db.execute(
            "SELECT inode,offset FROM mirror_cursors WHERE name=?", (path.name,)
        ).fetchone()
        offset = (
            last[1]
            if last and current.st_ino == last[0] and last[1] <= current.st_size
            else 0
        )
        if last and offset == current.st_size and last[0] == current.st_ino:
            return
        with path.open("rb") as f, db:
            f.seek(offset)
            while f.tell() < current.st_size:
                line = f.readline(524289)
                if not line.endswith(b"\n"):
                    raise ValueError("partial journal line")
                if line.strip():
                    row = json.loads(line)
                    if self.validate(row, row["id"], existing=True) != path.name:
                        raise ValueError("wrong journal")
                    self.store.ingest(row, True)
            db.execute(
                "INSERT OR REPLACE INTO mirror_cursors VALUES(?,?,?)",
                (path.name, current.st_ino, f.tell()),
            )

    def _identity(self, row, expected, existing=False):
        if (
            not isinstance(row, dict)
            or row.get("id") != expected
            or not re.fullmatch("[a-f0-9]{32}", expected)
            or not isinstance(row.get("league"), str)
            or not row.get("league")
            or (not existing and row.get("league") != self.league)
        ):
            raise ValueError("history identity")

    @staticmethod
    def _item(row):
        if (
            not isinstance(row["raw"], str)
            or len(row["raw"].encode()) > 65536
            or "\0" in row["raw"]
            or not HEADER.match(row["raw"])
        ):
            raise ValueError("not an item copy")
        stamp(row["copiedAt"])

    def validate(self, row, expected, existing=False):
        self._identity(row, expected, existing)
        if "raw" in row:
            if (
                set(row) != {"raw", "id", "source", "copiedAt", "league"}
                or row["source"] != "clipboard"
            ):
                raise ValueError("not an item copy")
            self._item(row)
            name = "items.jsonl"
        else:
            if (
                set(row)
                != {"id", "checkId", "at", "source", "league", "event", "details"}
                or not re.fullmatch(r"[a-f0-9]{32}", row["checkId"])
                or row["event"] not in EVENTS
                or row["source"] not in {"clipboard", "ocr", "relay", "memory"}
                or row["event"] in ("memoryRequested", "memoryMiss")
                and row["source"] != "memory"
                or row["source"] == "memory"
                and row["event"] in ("ocrRequested", "ocrMiss", "copyTimeout")
                or not isinstance(row["details"], dict)
            ):
                raise ValueError("unknown price event")
            stamp(row["at"])
            name = "quotes.jsonl"
        return name

    def append(self, row, expected):
        name = self.validate(row, expected)
        db = self.store.db
        path = self.root / name
        self.reconcile(path)
        # The database is authoritative. Only acknowledge the transfer after
        # the transaction and the user's separate JSONL copy are durable.
        with db:
            pending = self.store.ingest(row)
        if not pending:
            return
        data = (
            json.dumps(
                row, ensure_ascii=False, separators=(",", ":"), allow_nan=False
            ).encode()
            + b"\n"
        )
        with path.open("ab") as f:
            f.write(data)
            f.flush()
            os.fsync(f.fileno())
            position = f.tell()
            inode = os.fstat(f.fileno()).st_ino
        with db:
            db.execute("UPDATE records SET mirrored=1 WHERE event_id=?", (expected,))
            db.execute(
                "INSERT OR REPLACE INTO mirror_cursors VALUES(?,?,?)",
                (name, inode, position),
            )

    def append_scan(self, row, expected):
        self._identity(row, expected)
        if (
            set(row)
            != {"id", "copiedAt", "source", "league", "raw", "invocationId", "outcome"}
            or row["source"] != "poe2/snapshot"
            or row["outcome"] != "copy_only"
            or not isinstance(row["invocationId"], str)
            or not re.fullmatch("act_[a-f0-9]{32}", row["invocationId"])
        ):
            raise ValueError("invalid snapshot copy")
        self._item(row)
        self.store.scan_copy(row)

    def drain(self, channel, *, scans=True):
        # Manual lookups always have priority over archival backlog.
        done = self._drain(
            channel, "pending", self.append, 12, deadline=time.monotonic() + 0.16
        )
        if done or not scans:
            return done
        return self._drain(
            channel,
            "scan-pending",
            self.append_scan,
            8,
            deadline=time.monotonic() + 0.16,
        )

    def _drain(self, channel, directory, append, limit, deadline=None):
        folder = channel.root + "/" + directory + "/"
        listing = channel.send(f'-@ls -ln "{folder}"')
        candidates = []
        for line in listing.splitlines():
            if not line.startswith("-"):
                continue
            parts = line.split()
            name = line.rsplit("/", 1)[-1].split()[-1]
            match = FILE.fullmatch(name)
            if (
                match
                and len(parts) > 5
                and parts[4].isdigit()
                and 0 < int(parts[4]) <= 400000
            ):
                candidates.append((name, match[1], int(parts[4])))
        done = 0
        for name, token, length in sorted(candidates)[:limit]:
            if done and deadline is not None and time.monotonic() >= deadline:
                break
            tmp = channel.scratch / "event"
            tmp.unlink(missing_ok=True)
            channel.send(f'-@get "{folder}{name}" event')
            if not tmp.exists():
                continue
            try:
                with tmp.open("rb") as f:
                    data = f.read(length + 1)
                if len(data) != length:
                    continue
                append(json.loads(data), token)
            except (ValueError, TypeError, RecursionError):
                print("Invalid history record, left pending", flush=True)
                continue
            finally:
                tmp.unlink(missing_ok=True)
            channel.send(f'@rm "{folder}{name}"')
            done += 1
        return done


def _events(db, check):
    return [
        json.loads(payload)
        for (payload,) in db.execute(
            "SELECT payload FROM records WHERE check_id=? AND kind<>'copy' ORDER BY at_us,rowid",
            (check,),
        )
    ]


def recent(state, count, repeat=False):
    db = open_readonly(state)
    try:
        with db:
            rows = db.execute(
                """WITH ranked AS (
                SELECT s.check_id,s.league,s.observed_us,c.raw_text,c.copied_at,s.item_key,
                lag(s.item_key) OVER (PARTITION BY s.league ORDER BY s.observed_us DESC,s.check_id DESC) AS newer
                FROM snapshots s JOIN copies c ON c.check_id=s.check_id)
                SELECT * FROM ranked WHERE ? OR newer IS NOT item_key
                ORDER BY observed_us DESC,check_id DESC LIMIT ?""",
                (int(repeat), count),
            ).fetchall()
            return [
                dict(
                    id=r["check_id"],
                    league=r["league"],
                    source="clipboard",
                    copiedAt=r["copied_at"],
                    raw=r["raw_text"],
                    events=_events(db, r["check_id"]),
                )
                for r in rows
            ]
    finally:
        db.close()


def recent_quotes(state, count, include_misses=False):
    db = open_readonly(state)
    try:
        rows = db.execute(
            """SELECT check_id,display_at,source,league FROM snapshots
                       WHERE display_at IS NOT NULL AND (? OR outcome IN ('priced','cached','reference'))
                       ORDER BY display_us DESC,check_id DESC LIMIT ?""",
            (int(include_misses), count),
        ).fetchall()
        return [
            dict(
                id=r["check_id"],
                at=r["display_at"],
                source=r["source"],
                league=r["league"],
                events=_events(db, r["check_id"]),
            )
            for r in rows
        ]
    finally:
        db.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--last", type=int, default=5)
    parser.add_argument("--repeats", action="store_true")
    parser.add_argument("--summary", action="store_true")
    parser.add_argument(
        "--quotes", action="store_true", help="show displayed quotes, including OCR"
    )
    parser.add_argument(
        "--misses",
        action="store_true",
        help="include displayed lookup errors in --quotes",
    )
    parser.add_argument(
        "--ocr-failures",
        action="store_true",
        help="show only OCR misses, verifying archived originals when available",
    )
    args = parser.parse_args()
    if not 1 <= args.last <= 100:
        parser.error("specify a count between 1 and 100")
    if args.ocr_failures:
        if args.quotes or args.misses or args.repeats:
            parser.error("--ocr-failures takes only --last and --summary")
        from ocr_failures import recent_failures

        failures = recent_failures(STATE, args.last)
        if args.summary:
            for r in failures:
                print(
                    r["at"],
                    r["trigger"],
                    r["reason"],
                    r["checkId"],
                    r["status"],
                    r.get("image", ""),
                )
        else:
            print(json.dumps(failures, ensure_ascii=False, indent=2))
        raise SystemExit
    rows = (
        recent_quotes(STATE, args.last, args.misses)
        if args.quotes
        else recent(STATE, args.last, args.repeats)
    )
    if args.summary:
        for r in rows:
            display = next(
                (
                    e["details"]
                    for e in reversed(r["events"])
                    if e["event"] == "display"
                ),
                {},
            )
            if args.quotes:
                print(
                    r["at"],
                    r["source"],
                    display.get("title", "—"),
                    display.get("price", "—").replace("\n", "  "),
                )
            else:
                parts = r["raw"].replace("\r", "").split("\n")
                print(
                    r["copiedAt"],
                    parts[2],
                    display.get("price", "—").replace("\n", "  "),
                )
    else:
        print(json.dumps(rows, ensure_ascii=False, indent=2))
