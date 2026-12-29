"""Private local evidence for a failed, displayed manual OCR check."""

import hashlib
import json
import os
from pathlib import Path
import tempfile
import time

from ledger import ID, open_readonly

# A successful Mac read can still fail Windows catalog checks. Keep the
# verified bytes in memory only until the Windows event stream resolves it.
MAX_WAIT = 90
MAX_PENDING = 8
MAX_FRAME = 16 * 1024 * 1024
SKIP = {"FOCUS", "STALE", "CAPTURE", "PROFILE", "OCR_EVIDENCE"}
FOLDER = "ocr-failures"


class FailureArchive:
    def __init__(self, state, log):
        self.root = state / FOLDER
        self.pending = {}
        self.log = log

    def expire(self):
        now = time.monotonic()
        for check, (until, _, _) in list(self.pending.items()):
            if now >= until:
                del self.pending[check]
                self.log(f"OCR evidence expired id={check}")

    def remember(self, req, reader, result):
        code = result.get("error", "confirmed")
        if reader.frame is None or code in SKIP:
            return
        check = req["id"]
        data, meta = reader.frame
        if not ID.fullmatch(check) or len(data) > MAX_FRAME:
            self.log("OCR evidence outside bounds")
            return
        if len(self.pending) >= MAX_PENDING:
            oldest = next(iter(self.pending))
            del self.pending[oldest]
            self.log(f"OCR evidence queue full, dropped id={oldest}")
        info = dict(
            meta,
            checkId=check,
            trigger=req["trigger"],
            requestedAtMs=req["atMs"],
            readerResult=code,
            headerCount=reader.header_count,
        )
        self.pending[check] = (time.monotonic() + MAX_WAIT, info, data)

    def reconcile(self, db):
        """Only commit after both the Windows miss and display are durable."""
        self.expire()
        for check, (_, info, data) in list(self.pending.items()):
            row = db.execute(
                """SELECT s.source,s.trigger,s.outcome,s.reason,s.observed_us,s.display_at,
                          r.at,r.at_us,r.event_id,EXISTS(SELECT 1 FROM records x
                            WHERE x.check_id=s.check_id AND x.kind IN ('cancelled','received')) discarded
                   FROM snapshots s LEFT JOIN records r
                   ON r.check_id=s.check_id AND r.kind='ocrMiss'
                   WHERE s.check_id=?""",
                (check,),
            ).fetchone()
            if not row:
                continue
            if row["discarded"] or row["source"] != "ocr":
                del self.pending[check]
                continue
            if not row["display_at"] or not row["event_id"] or not row["trigger"]:
                continue
            del self.pending[check]
            reason = row["reason"]
            # Both timestamps and the request are from the Windows clock.
            # A repeated ID cannot authorize attaching a new frame to an old miss.
            allowed = {"BRIDGE"}
            if info["readerResult"] == "confirmed":
                allowed.update(("UNSURE", "RECIPE_INDEX"))
            else:
                allowed.add(info["readerResult"])
            if (
                row["outcome"] != "ocr_miss"
                or row["trigger"] != info["trigger"]
                or reason not in allowed
                or not row["observed_us"] // 1000
                <= info["requestedAtMs"]
                <= row["at_us"] // 1000
            ):
                self.log(f"OCR evidence mismatch id={check}")
                continue
            meta = dict(
                info, reason=reason, eventId=row["event_id"], failedAt=row["at"]
            )
            try:
                self._save(meta, data)
            except (OSError, ValueError) as err:
                # Archive I/O never invalidates a quote or blocks queue ACKs.
                self.log(
                    f"OCR evidence unavailable id={check} cause={type(err).__name__}"
                )
            else:
                self.log(f"OCR evidence saved id={check} reason={reason}")

    def _save(self, meta, data):
        self.root.mkdir(mode=0o700, exist_ok=True)
        if self.root.is_symlink() or self.root.stat().st_mode & 0o077:
            raise PermissionError("private directory required")
        dest = self.root / meta["checkId"]
        if dest.exists() or dest.is_symlink():
            raise FileExistsError
        if hashlib.sha256(data).hexdigest() != meta["sha256"]:
            raise ValueError("capture mismatch")
        with tempfile.TemporaryDirectory(dir=self.root, prefix=".writing-") as staging:
            tmp = Path(staging)
            for name, body in (
                ("original.png", data),
                ("failure.json", json.dumps(meta, indent=2).encode()),
            ):
                with (tmp / name).open("xb") as fp:
                    os.fchmod(fp.fileno(), 0o600)
                    fp.write(body)
                    fp.flush()
                    os.fsync(fp.fileno())
            tmp.rename(dest)


def evidence_for(root, row):
    """Return a file only if both its event identity and PNG digest verify."""
    check = row["check_id"]
    if not ID.fullmatch(check):
        return {"status": "invalid"}
    folder = root / check
    try:
        if root.is_symlink() or folder.is_symlink():
            return {"status": "invalid"}
        if not folder.exists():
            return {"status": "not_saved"}
        desc = folder / "failure.json"
        image = folder / "original.png"
        if (
            desc.is_symlink()
            or image.is_symlink()
            or not desc.is_file()
            or not image.is_file()
            or desc.stat().st_size > 4096
            or image.stat().st_size > MAX_FRAME
        ):
            return {"status": "invalid"}
        meta = json.loads(desc.read_bytes())
        if (
            meta["checkId"] != check
            or meta["eventId"] != row["event_id"]
            or meta["trigger"] != row["trigger"]
            or meta["failedAt"] != row["at"]
            or meta["reason"] != row["reason"]
            or hashlib.sha256(image.read_bytes()).hexdigest() != meta["sha256"]
        ):
            return {"status": "invalid"}
        return dict(status="verified", image=str(image), metadata=meta)
    except (OSError, ValueError, KeyError, TypeError, RecursionError):
        return {"status": "invalid"}


def recent_failures(state, count):
    db = open_readonly(state)
    try:
        rows = db.execute(
            """SELECT s.check_id,s.trigger,s.reason,r.at,r.event_id
               FROM snapshots s JOIN records r ON r.check_id=s.check_id
               WHERE s.source='ocr' AND s.outcome='ocr_miss' AND r.kind='ocrMiss'
               ORDER BY r.at_us DESC,r.event_id LIMIT ?""",
            (count,),
        ).fetchall()
    finally:
        db.close()
    return [
        dict(
            checkId=row["check_id"],
            at=row["at"],
            trigger=row["trigger"],
            reason=row["reason"],
            **evidence_for(state / FOLDER, row),
        )
        for row in rows
    ]
