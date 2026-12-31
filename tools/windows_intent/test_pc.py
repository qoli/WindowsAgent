import json
from pathlib import Path
import tempfile
import time
import unittest
from unittest import mock

import pc


class MigrationTests(unittest.TestCase):
    def test_shutdown_only_uses_legacy_stop_marker(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            self.assertEqual(pc.stop_legacy(root), "absent")
            lock = root / "receiver.lock"
            lock.touch()
            self.assertEqual(pc.stop_legacy(root), "stopped")
            self.assertFalse((root / "stop").exists())
            with mock.patch.object(
                pc.fcntl, "flock", side_effect=[None, BlockingIOError(), None]
            ):
                self.assertEqual(pc.stop_legacy(root), "stopped")
            self.assertTrue((root / "stop").is_file())

    def test_preserve_outstanding_legacy_work(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "receiver.lock").touch()
            router = root / "router.json"
            router.write_text(json.dumps({"at": time.time()}))
            with self.assertRaisesRegex(ValueError, "legacy_router_active"):
                pc.stop_legacy(root)
            router.unlink()
            (root / "receipts").mkdir()
            (root / "receipts" / "test.json").write_text('{"state":"dispatching"}')
            with self.assertRaisesRegex(ValueError, "legacy_unconfirmed_delivery"):
                pc.stop_legacy(root)
            self.assertFalse((root / "stop").exists())

    def test_no_deploy_over_running_listener(self):
        with mock.patch.object(pc, "pc") as client:
            client.return_value = {
                "exitCode": 0,
                "stdout": {"text": '"WINDOWS-INTENT.EXE","42"'},
            }
            with self.assertRaisesRegex(ValueError, "stop_listener_first"):
                pc.require_stopped()
            client.return_value["exitCode"] = 1
            with self.assertRaisesRegex(ValueError, "listener_check_failed"):
                pc.require_stopped()

    def test_policy_change_requires_terminal_markers(self):
        ch = mock.Mock()
        bid = "a" * 32
        ch.directory = "/C:/Users/Player/WindowsIntent"
        ch.get.return_value = json.dumps(
            {"version": 1, "batches": [{"id": bid, "state": "ready"}]}
        ).encode()
        for state in ("done", "cancelled", "answering", "waiting", "dispatching", ""):
            ch._send.side_effect = [
                b"profile.json\nindex.json",
                (bid + "." + state).encode(),
            ]
            if state in ("done", "cancelled"):
                pc.SFTP.require_inactive(ch)
            else:
                with self.assertRaisesRegex(ValueError, "active_batches"):
                    pc.SFTP.require_inactive(ch)


class LaunchTests(unittest.TestCase):
    def setUp(self):
        self.clock = 1000.0
        timer = mock.patch.object(pc, "time")
        time = timer.start()
        self.addCleanup(timer.stop)
        time.monotonic.side_effect = time.time.side_effect = lambda: self.clock
        time.sleep.side_effect = self.advance
        transport = mock.patch.object(pc, "SFTP")
        self.get = transport.start().return_value.__enter__.return_value.get
        self.addCleanup(transport.stop)

    def advance(self, seconds):
        self.clock += seconds

    @staticmethod
    def heartbeat(seconds, pid=12, registration="inactive"):
        return json.dumps(
            dict(
                pid=pid,
                registration=registration,
                version=1,
                updatedMs=seconds * 1000,
                remote={"state": "idle"},
            )
        ).encode()

    def test_wait_for_new_listener_and_later_heartbeat(self):
        self.get.side_effect = [
            pc.TransportError("sftp_disconnected"),
            self.heartbeat(1001, pid=456),
            self.heartbeat(950),
            *[self.heartbeat(1003)] * 6,
            *[self.heartbeat(1009)] * 4,
            self.heartbeat(1013, registration="armed"),
        ]
        self.assertEqual(pc.confirm_listener("folder", 12), "armed")
        self.assertEqual(self.get.call_count, 14)
        self.assertEqual(self.clock, 1013)

    def test_new_process_that_exits_early_is_not_relaunched(self):
        self.get.return_value = self.heartbeat(1000)
        with mock.patch.object(
            pc, "pc", return_value={"pid": 12, "sessionId": 1}
        ) as start:
            with self.assertRaisesRegex(ValueError, "listener_heartbeat_unconfirmed"):
                pc.run("/C:/Private/WindowsIntent")
            start.assert_called_once()

    def test_different_live_pid_cannot_confirm_this_start(self):
        self.get.side_effect = lambda *_: self.heartbeat(int(self.clock), pid=14)
        with self.assertRaisesRegex(ValueError, "listener_heartbeat_unconfirmed"):
            pc.confirm_listener("folder", 12)

    def test_running_does_not_mean_usable(self):
        for state in ("unavailable", "invalid_profile", "stopped", "disabled"):
            self.get.return_value = self.heartbeat(1000, registration=state)
            with self.assertRaisesRegex(ValueError, "listener_not_ready"):
                pc.confirm_listener("folder", 12)


class PrivateBindingTests(unittest.TestCase):
    def test_policy_has_no_target(self):
        exe = "PathOfExileSteam.exe"
        rule = pc.intent_rule(exe)
        self.assertNotIn("codexThreadId", rule)
        primary = pc.binding(exe, "C:\\Game\\" + exe)
        self.assertNotIn("defaultPrompt", rule)
        self.assertEqual(primary["prompt"], "F9")
        self.assertEqual(primary["osd"], rule["osd"])
        self.assertNotIn("threadId", primary)
        self.assertNotIn("host", primary)
        with self.assertRaisesRegex(ValueError, "invalid_profile"):
            pc.policy_bytes([dict(primary, threadId="unverified")])
        with self.assertRaisesRegex(ValueError, "invalid_profile"):
            pc.policy_bytes([primary, primary])
        with self.assertRaisesRegex(ValueError, "wrong_foreground"):
            pc.binding(exe, "C:\\Game\\Other.exe")

    def test_migration_preserves_paths_but_rotates_routes(self):
        old = dict(
            version=1,
            enabled=False,
            route="a" * 32,
            executable="PathOfExileSteam.exe",
            path=r"C:\Game\PathOfExileSteam.exe",
        )
        cfg = json.loads(pc.migrate_profile(old))
        self.assertNotEqual(cfg["route"], old["route"])
        self.assertEqual(cfg["path"], old["path"])
        self.assertFalse(cfg["enabled"])
        self.assertTrue(cfg["visualLog"])
        with self.assertRaisesRegex(ValueError, "invalid_profile"):
            pc.migrate_profile(dict(old, threadId="not-allowed"))

    def test_sftp_framing(self):
        fake = mock.Mock()
        fake.master = 0
        with (
            mock.patch(
                "windows_companion.connection.select.select", return_value=([0], [], [])
            ),
            mock.patch(
                "windows_companion.connection.os.read",
                side_effect=[b"data\nRemote working dir", b"ectory: /C:/some folder\n"],
            ),
        ):
            self.assertEqual(pc.SFTP._send(fake, "@pwd"), b"data")
