"""Offline batch identity, agreement freshness and single-use handoff."""

import os
import unittest
from unittest import mock

import preferences
import read_frames
import claim_batch
import test_read_frames as frames


class ClaimBatchTests(unittest.TestCase):
    exe = "PathOfExileSteam.exe"

    def setUp(self):
        fixture = self.fixture = frames.FrameTests()
        fixture.setUp()
        self.addCleanup(fixture.doCleanups)
        fixture.batch["rule"]["id"] = self.exe
        self.channel = read_frames.SFTP(frames.REMOTE, fixture.root)
        self.last = fixture.batch["frames"][-1]
        preferences.manage(self.exe, "set", 0, "僅適用本批畫面")

    def claim(self, revision=1):
        return claim_batch.claim(
            self.channel,
            frames.BATCH,
            self.exe,
            self.last["id"],
            revision,
        )

    def test_edit_on_same_route_invalidates_decision(self):
        initial = self.fixture.read()
        self.assertNotIn("taskPrompt", initial)
        changed = preferences.manage(self.exe, "set", 1, "新約定：僅回答，不操作")
        with self.assertRaisesRegex(ValueError, "changed_f9_agreement"):
            self.claim(initial["preferences"]["revision"])
        self.assertEqual(
            self.fixture.read()["preferences"]["revision"], changed["revision"]
        )
        self.assertEqual(self.fixture.puts, {})

    def test_pause_and_reset(self):
        for revision, action in enumerate(("pause", "resume", "reset"), 1):
            preferences.manage(self.exe, action, revision)
            result = self.fixture.read()["preferences"]
            if action == "resume":
                self.assertTrue(result["active"])
            else:
                self.assertFalse(result["active"])
                with self.assertRaisesRegex(ValueError, "inactive_f9_agreement"):
                    self.claim(result["revision"])

    def test_only_latest_batch_in_destination_thread_once_without_video(self):
        self.fixture.record["visualLog"] = False
        self.assertEqual(self.fixture.read()["preferences"]["revision"], 1)
        with mock.patch.dict(os.environ, CODEX_THREAD_ID=frames.CLIENT):
            with self.assertRaisesRegex(ValueError, "wrong_or_closed_answer"):
                self.claim()
        last = self.fixture.files["F9/status.json"]["last"]
        with mock.patch.dict(last, batch="f" * 32):
            with self.assertRaisesRegex(ValueError, "inactive_task"):
                self.claim()
        with mock.patch.dict(self.fixture.record, state="dispatching"):
            with self.assertRaisesRegex(ValueError, "inactive_task"):
                self.claim()
        with self.assertRaisesRegex(ValueError, "changed_task_frame"):
            claim_batch.claim(self.channel, frames.BATCH, self.exe, "c" * 32, 1)
        self.assertEqual(
            self.claim(), dict(batch=frames.BATCH, exe=self.exe, claimed=True)
        )
        with self.assertRaisesRegex(ValueError, "task_already_claimed"):
            self.claim()
        self.assertEqual(self.fixture.puts, {})
