"""Local regression tests. No Windows session, original game data or network."""

import hashlib
import json
from pathlib import Path
from types import SimpleNamespace
import tempfile
import unittest
from unittest.mock import Mock, patch

from history import Journals
from ocr_failures import FailureArchive, FOLDER, MAX_PENDING, MAX_WAIT, recent_failures
from ledger import micros
from test_ledger import event, timestamp, uid


class Failures(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        self.j = Journals(self.root, "Test")
        self.addCleanup(self.j.store.close)
        self.archive = FailureArchive(self.root, Mock())
        self.body = b"synthetic verified image"
        self.folder = self.root / FOLDER

    def remember(self, number=10, trigger="timeout", error="MISSING"):
        req = dict(id=uid(number), trigger=trigger, atMs=micros(timestamp(100)) // 1000)
        meta = dict(sha256=hashlib.sha256(self.body).hexdigest(), captureId="test")
        reader = SimpleNamespace(frame=(self.body, meta), header_count=0)
        self.archive.remember(
            req, reader, {"error": error} if error else {"tooltip": {}}
        )

    def record(self, number, kind, **details):
        row = event(
            100 + self.j.store.db.execute("SELECT count(*) FROM records").fetchone()[0],
            number,
            kind,
            source="ocr",
            **details,
        )
        if kind in ("copyTimeout", "ocrRequested"):
            row["at"] = timestamp(100)
        self.j.append(row, row["id"])
        self.archive.reconcile(self.j.store.db)

    def miss(self, number=10, reason="MISSING"):
        self.record(number, "copyTimeout", ocr=True)
        self.record(number, "ocrMiss", reason=reason)
        self.record(number, "display", price="missing", notice=True)

    def test_identity_durable_display_permissions_and_read_back(self):
        self.remember()
        self.miss(11)
        self.record(10, "copyTimeout", ocr=True)
        self.record(10, "ocrMiss", reason="MISSING")
        self.assertFalse(self.folder.exists())
        self.record(10, "display", price="missing", notice=True)
        self.assertFalse(self.archive.pending)
        self.assertEqual([p.name for p in self.folder.iterdir()], [uid(10)])
        folder = self.folder / uid(10)
        image = folder / "original.png"
        self.assertEqual(image.read_bytes(), self.body)
        for path in (self.folder, folder, image, folder / "failure.json"):
            self.assertEqual(path.stat().st_mode & 0o077, 0)
        newest, other = recent_failures(self.root, 5)
        self.assertEqual(newest["status"], "verified")
        self.assertEqual(other["status"], "not_saved")
        self.assertEqual(newest["metadata"]["reason"], "MISSING")
        self.assertEqual(newest["metadata"]["checkId"], uid(10))
        self.assertEqual(newest["metadata"]["trigger"], "timeout")
        self.assertNotIn("original.png", (self.root / "quotes.jsonl").read_text())
        self.assertNotIn(self.body, (self.root / "quotes.jsonl").read_bytes())
        self.remember()
        self.archive.reconcile(self.j.store.db)
        self.assertEqual(image.read_bytes(), self.body)
        image.write_bytes(b"other")
        self.assertEqual(recent_failures(self.root, 1)[0]["status"], "invalid")

    def test_mac_success_rejected_by_windows_and_changed_identity(self):
        self.remember(trigger="F8-double", error=None)
        self.record(10, "ocrRequested", trigger="F8-double")
        self.record(10, "ocrMiss", reason="RECIPE_INDEX")
        self.record(10, "display", notice=True)
        (result,) = recent_failures(self.root, 1)
        self.assertEqual(result["reason"], "RECIPE_INDEX")
        self.assertEqual(result["metadata"]["readerResult"], "confirmed")
        meta = self.folder / uid(10) / "failure.json"
        obj = json.loads(meta.read_bytes())
        obj["checkId"] = uid(11)
        meta.write_text(json.dumps(obj))
        self.assertEqual(recent_failures(self.root, 1)[0]["status"], "invalid")

    def test_success_cancel_stale_unrelated_and_wrong_trigger_never_save(self):
        for n, (reason, kind) in enumerate(
            [(None, "received"), ("MISSING", "cancelled")]
        ):
            self.remember(n, error=reason)
            self.record(n, "copyTimeout", ocr=True)
            self.record(n, kind)
        for reason in ["FOCUS", "CAPTURE", "PROFILE", "STALE", "OCR_EVIDENCE"]:
            self.remember(error=reason)
            self.assertFalse(self.archive.pending)
        self.remember(11, trigger="F8-double")
        self.miss(11)
        self.remember(12)
        self.record(12, "copyTimeout", ocr=True)
        self.record(12, "ocrMiss", reason="MISSING")
        self.record(12, "cancelled", reason="superseded")
        self.remember(13)
        self.miss(13, "DIRECTML")
        self.assertFalse(self.archive.pending)
        self.assertFalse(self.folder.exists())

    def test_reused_request_id_cannot_attach_to_old_miss(self):
        self.miss(10)
        self.remember()
        self.archive.pending[uid(10)][1]["requestedAtMs"] += 60000
        self.archive.reconcile(self.j.store.db)
        self.assertFalse(self.folder.exists())

    def test_expiration_and_capacity_do_not_guess_a_nearby_frame(self):
        with patch("ocr_failures.time.monotonic", return_value=0):
            for n in range(MAX_PENDING + 1):
                self.remember(n)
        self.assertNotIn(uid(0), self.archive.pending)
        self.assertEqual(len(self.archive.pending), MAX_PENDING)
        with patch("ocr_failures.time.monotonic", return_value=MAX_WAIT):
            self.archive.expire()
        self.assertFalse(self.archive.pending)
        self.miss(1)
        self.assertFalse(self.folder.exists())

    def test_archive_error_never_blocks_the_price_journal(self):
        self.remember()
        self.record(10, "copyTimeout", ocr=True)
        self.record(10, "ocrMiss", reason="MISSING")
        row = event(102, 10, "display", source="ocr", notice=True)
        self.j.append(row, row["id"])
        with patch("ocr_failures.os.fsync", side_effect=OSError("disk full")):
            self.archive.reconcile(self.j.store.db)
        self.assertFalse(list(self.folder.iterdir()))
        self.assertTrue(self.archive.log.called)
        self.assertEqual(recent_failures(self.root, 1)[0]["status"], "not_saved")
        self.remember(11)
        self.miss(11)
        self.assertEqual(recent_failures(self.root, 1)[0]["status"], "verified")

    def test_archive_rejects_nonprivate_directory_or_link(self):
        other = self.root / "elsewhere"
        other.mkdir()
        self.folder.symlink_to(other)
        self.remember()
        self.miss()
        self.assertFalse(list(other.iterdir()))
        self.folder.unlink()
        self.folder.mkdir()
        self.folder.chmod(0o755)
        self.remember(11)
        self.miss(11)
        self.assertFalse(list(self.folder.iterdir()))
