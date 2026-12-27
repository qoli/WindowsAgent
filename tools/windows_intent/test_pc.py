import json
import unittest
from unittest import mock

import pc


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
                pid=pid, registration=registration, version=1, updatedMs=seconds * 1000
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
    def test_destination_is_local_and_required(self):
        import tempfile
        from pathlib import Path

        exe = "PathOfExileSteam.exe"
        self.assertNotIn("codexThreadId", pc.intent_rule(exe))
        with (
            tempfile.TemporaryDirectory() as tmp,
            mock.patch.object(pc, "STATE", Path(tmp)),
        ):
            dest = pc.STATE / "threads" / (exe + ".txt")
            with self.assertRaisesRegex(ValueError, "missing_private_thread"):
                pc.binding(exe)
            dest.parent.mkdir()
            dest.write_text("invalid")
            with self.assertRaisesRegex(ValueError, "invalid_route"):
                pc.binding(exe)
            thread = "12345678-1234-1234-1234-123456789abc"
            dest.write_text(thread + "\n")
            self.assertEqual(pc.binding(exe)["threadId"], thread)
