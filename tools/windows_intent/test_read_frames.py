import hashlib
import io
import json
import os
from pathlib import Path
from tempfile import TemporaryDirectory
import time
import unittest
from unittest import mock

from PIL import Image

import channel
import observe
import preferences
import read_frames
from windows_companion.frame import observation_ms

THREAD = "12345678-1234-1234-1234-123456789abc"
CLIENT = "02468135-1234-1234-1234-123456789abc"
BATCH = "a" * 32
FOLDER = r"C:\Users\Test User\AppData\Local\WindowsIntent\F9\frames"
REMOTE = "/C:/Users/Test User/AppData/Local/WindowsIntent"


def fixture_frame(n):
    buf = io.BytesIO()
    Image.new("RGB", (16, 12), (n * 60, 40, 8)).save(buf, "JPEG")
    data = buf.getvalue()
    return (
        dict(
            id=f"{n:032x}",
            width=16,
            height=12,
            bytes=len(data),
            sha256=hashlib.sha256(data).hexdigest(),
        ),
        data,
    )


class FrameTests(unittest.TestCase):
    def setUp(self):
        self.temp = TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        frames, self.images = zip(fixture_frame(1), fixture_frame(2))
        self.files = {}
        self.gets = []
        self.puts = {}
        self.requested = []
        self.batch = dict(
            id=BATCH,
            route="b" * 32,
            binding="c" * 32,
            state="ready",
            rule={"id": "Game.exe", "generation": "e" * 64},
            frames=list(frames),
        )
        self.record = dict(
            batch=BATCH,
            binding="c" * 32,
            route="b" * 32,
            clientId=CLIENT,
            threadHash=hashlib.sha256(THREAD.encode()).hexdigest(),
            sentMs=int(time.time() * 1000),
            state="answering",
            visualLog=True,
        )
        self.receipt = "F9/receipts/" + BATCH + ".json"
        self.files[self.receipt] = self.record
        self.files["F9/index.json"] = dict(
            version=1, revision="d" * 32, batches=[self.batch]
        )
        self.files["F9/queue.json"] = dict(
            version=1, index="d" * 32, states={BATCH: "answering"}
        )
        self.files["F9/status.json"] = dict(
            version=1,
            registration="inactive",
            updatedMs=int(time.time() * 1000),
            remote={"state": "answering"},
            last={"batch": BATCH, "state": "ready"},
        )
        for f, data in zip(frames, self.images):
            self.files[f"F9/frames/{f['id']}.jpg"] = data
            self.requested.append((FOLDER + "\\" + f["id"] + ".jpg", f["sha256"]))

        class Fake:
            def __init__(link, folder, root):
                self.assertEqual(folder, REMOTE)

            def __enter__(link):
                return link

            def __exit__(link, *args):
                pass

            def get(link, name, limit):
                self.assertRegex(name, channel.SFTP.files)
                self.gets.append(name)
                v = self.files[name]
                if not isinstance(v, bytes):
                    v = json.dumps(v).encode()
                self.assertLessEqual(len(v), limit)
                return v

            def watch_file(link, name, data):
                self.puts[name] = data

        for patch in (
            mock.patch.object(read_frames, "SFTP", Fake),
            mock.patch.object(observe, "SFTP", Fake),
            mock.patch.dict(
                os.environ,
                CODEX_THREAD_ID=THREAD,
                XDG_STATE_HOME=str(self.root.resolve() / "state"),
            ),
        ):
            patch.start()
            self.addCleanup(patch.stop)

    def read(self):
        return read_frames.read_frames(BATCH, self.requested, self.root)

    def test_reads_exact_paths_and_digests_in_order(self):
        data = self.read()
        self.assertEqual(data["batch"], BATCH)
        paths = [Path(s) for s in data["image_paths"]]
        self.assertEqual([p.read_bytes() for p in paths], list(self.images))
        self.assertEqual(
            [p.stem for p in paths], [f["id"] for f in self.batch["frames"]]
        )
        self.assertEqual(len([p for p in self.gets if p.endswith(".jpg")]), 2)
        self.assertEqual(self.puts, {})

    def test_preferences_follow_verified_rule_and_refresh(self):
        self.assertEqual(self.read()["preferences"]["revision"], 0)
        path = preferences.location("Game.exe", create=True)
        path.write_text("---\nversion: 1\nenabled: true\nrevision: 1\n---\n先看抗性")
        path.chmod(0o600)
        result = self.read()
        self.assertEqual(result["exe"], "Game.exe")
        self.assertTrue(result["preferences"]["active"])
        self.assertNotIn("先看抗性", json.dumps(result, ensure_ascii=False))
        self.batch["rule"]["id"] = "Other.exe"
        self.assertFalse(self.read()["preferences"]["active"])
        self.batch["rule"]["id"] = "Game.exe"
        path.write_text("corrupt")
        with self.assertRaisesRegex(ValueError, "invalid_f9_preferences"):
            self.read()
        self.assertEqual(self.puts, {})

    def test_go_frame_digest(self):
        # Shared with TestHarnessFrameDigest, including reversed cursor fields.
        frame = dict(
            id="a" * 32,
            pressedMs=12,
            observedMs=13,
            cursor=dict(y=7, x=4),
            width=16,
            height=10,
            bytes=123,
            sha256="b" * 64,
        )
        self.assertEqual(
            channel.frame_digest(dict(rule=dict(id="Game.exe"), frames=[frame])),
            "46d958362f4fbfbeb5035e5d71ecf9328a0a82d3e060c85f69702a50c0b75193",
        )

    @mock.patch.object(read_frames, "directory", return_value=REMOTE)
    def test_compact_trigger(self, _):
        def fetch():
            return read_frames.read_frames(BATCH, scratch=self.root)

        with self.assertRaisesRegex(ValueError, "missing_frame_manifest"):
            fetch()
        for frame in self.batch["frames"]:
            frame.update(pressedMs=1234, observedMs=1235, cursor=dict(x=4, y=8))
        self.record.update(
            framesHash=channel.frame_digest(self.batch),
            osd=dict(preferredPosition=[12, 82], maxTags=2),
        )
        result = fetch()
        self.assertEqual(result["osd"]["maxTags"], 2)
        self.assertEqual(result["frames"][0]["cursor"]["x"], 4)
        self.assertEqual(
            [Path(p).read_bytes() for p in result["image_paths"]], list(self.images)
        )
        self.batch["frames"].reverse()
        with self.assertRaisesRegex(ValueError, "changed_frame_manifest"):
            fetch()

    def test_reject_wrong_destination_or_closed_turn(self):
        with mock.patch.dict(os.environ, CODEX_THREAD_ID=CLIENT):
            with self.assertRaisesRegex(ValueError, "wrong_or_closed_answer"):
                self.read()
        self.record["state"] = "done"
        with self.assertRaisesRegex(ValueError, "wrong_or_closed_answer"):
            self.read()
        self.assertFalse(any(p.endswith(".jpg") for p in self.gets))

    def test_mixed_paths_order_and_digest(self):
        self.requested.reverse()
        with self.assertRaisesRegex(ValueError, "wrong_frame_order"):
            self.read()
        self.requested.reverse()
        self.requested[1] = (self.requested[1][0], "9" * 64)
        with self.assertRaisesRegex(ValueError, "invalid_frame_metadata"):
            self.read()
        self.assertEqual(list(self.root.iterdir()), [])
        self.requested[1] = (
            self.requested[1][0].replace("Test User", "Other"),
            "9" * 64,
        )
        with self.assertRaisesRegex(ValueError, "invalid_frame_request"):
            self.read()

    def test_corrupt_image_removes_partial_output(self):
        f = self.batch["frames"][1]
        self.files["F9/frames/" + f["id"] + ".jpg"] = b"bad"
        with self.assertRaisesRegex(ValueError, "digest_mismatch"):
            self.read()
        self.assertEqual(list(self.root.iterdir()), [])

    def test_exact_paths_only(self):
        good = self.requested[0][0]
        for bad in (
            good.replace("AppData", ".."),
            good.replace("F9", "../F9"),
            good.replace("Test User", 'Test"\n@put file'),
            good.replace("Test User", "*"),
            good.replace("frames", "watch"),
            good + ".part",
            good.replace("C:", ""),
        ):
            with self.assertRaisesRegex(ValueError, "invalid_pc_frame_path"):
                channel.pc_path(bad)
        for name in (
            "../controller.dpapi",
            "F9/controller.dpapi",
            "F9/profile.json",
            "F9/frames/x.jpg",
        ):
            self.assertIsNone(channel.SFTP.files.fullmatch(name))

    def test_watch_bound_to_latest_answer_and_one_start(self):
        start = observe.now_ms()
        data = dict(
            runId="evr_" + "1" * 32,
            sessionId="vlogsession_" + "2" * 32,
            fromMs=start,
            untilMs=start + 100000,
            cursor=31,
            state="recording",
            created=False,
            events=[],
        )

        def run(**kwargs):
            return observe.observe(self.root, REMOTE, BATCH, **kwargs)

        with mock.patch.object(observe, "timeline", return_value=data) as rpc:
            self.record["visualLog"] = False
            with self.assertRaisesRegex(ValueError, "inactive_followup"):
                run(seconds=100, mode="start")
            self.record["visualLog"] = True
            run(seconds=100, mode="start")
            with self.assertRaisesRegex(ValueError, "already_requested"):
                run(seconds=100, mode="start")
            rpc.assert_called_once()
            f, raw = fixture_frame(3)
            f["observedMs"] = start + 300
            with mock.patch.object(
                observe,
                "current_frame",
                return_value=(f, raw, {"foreground": "Other.exe"}),
            ):
                result = run(mode="frame")
            self.assertEqual(result["foreground"], "Other.exe")
            self.assertEqual(self.puts[BATCH + "-" + f["id"] + ".jpg"], raw)
            self.assertEqual(json.loads(self.puts[BATCH + ".json"])["frames"], [f])
            self.files["F9/status.json"]["last"]["batch"] = "b" * 32
            with self.assertRaisesRegex(ValueError, "inactive_followup"):
                run(mode="frame")

    def test_time_supports_windows_100ns(self):
        for stamp in (
            "2026-12-27T16:17:09.2155661Z",
            "2026-12-28T00:17:09.215566100+08:00",
            "2026-12-27T16:17:09.215Z",
        ):
            self.assertEqual(observation_ms(stamp), 1798388229215)
        with self.assertRaises(ValueError):
            observation_ms("2026-12-27T16:17:09")
