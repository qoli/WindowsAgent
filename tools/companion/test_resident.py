"""Offline checks for the portable receiver and its local pairing boundary."""

import hashlib
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import pair

sys.path.insert(0, str(pair.SCRIPTS))
import companion_resident as resident  # noqa: E402


class ResidentTests(unittest.TestCase):
    def setUp(self):
        house = tempfile.TemporaryDirectory()
        self.addCleanup(house.cleanup)
        self.home = Path(house.name)
        self.origin = "http://example.invalid"
        self.exe = r"C:\Example\windows-companion.exe"
        self.pin = "0" * 64
        self.metadata = {
            "resident": True,
            "reverse": True,
            "address": "127.0.0.1:12345",
            "certificateSha256": self.pin,
            "bundleSha256": "1" * 64,
        }
        (self.home / "reviewed.sha256").write_text("1" * 64)
        (self.home / "pair.json").write_text(
            json.dumps(
                {
                    "originSha256": hashlib.sha256(self.origin.encode()).hexdigest(),
                    "executable": self.exe,
                }
            )
        )

    def test_fail_closed_before_signal(self):
        with patch.object(resident, "signal") as sender:
            for change, origin in [
                ({}, "other"),
                ({"resident": False}, self.origin),
                ({"reverse": False}, self.origin),
                ({"bundleSha256": "2" * 64}, self.origin),
                ({"address": "0.0.0.0:9001"}, self.origin),
            ]:
                (self.home / "ready.json").write_text(
                    json.dumps(self.metadata | change)
                )
                with self.assertRaises(SystemExit):
                    resident.paired(self.home, origin, "discover")
            sender.assert_not_called()

    def test_signal_never_supplies_account_data(self):
        with patch.object(subprocess, "run") as call:
            call.return_value = subprocess.CompletedProcess(
                [],
                0,
                json.dumps(
                    {
                        "state": "COMPLETED",
                        "output": {"exitCode": 0},
                        "invocationId": "ex",
                    }
                ),
            )
            self.assertEqual(
                resident.signal(self.origin, self.exe, self.pin, "wake"), "ex"
            )
            argv = call.call_args.args[0]
            self.assertEqual(
                [x for x in argv if x.startswith("--arg")], ["--arg=--wake=" + self.pin]
            )
            for exe in [
                r"C:\Example\other.exe",
                r"\\server\share\windows-companion.exe",
                "windows-companion.exe",
            ]:
                with self.assertRaises(SystemExit):
                    resident.signal(self.origin, exe, self.pin, "wake")
            call.assert_called_once()

    def test_wait_only_for_missing_file(self):
        for err, success in [
            ("No such file or directory", True),
            ("Permission denied", False),
            ("Connection closed", False),
        ]:
            with patch.object(
                subprocess,
                "run",
                side_effect=[
                    subprocess.CompletedProcess([], 1, "", err),
                    subprocess.CompletedProcess([], 0),
                ],
            ) as call:
                if success:
                    pair.fetch(
                        Path("ready.json"), self.home / "ready", await_creation=True
                    )
                    self.assertEqual(call.call_count, 2)
                else:
                    with self.assertRaises(SystemExit):
                        pair.fetch(
                            Path("ready.json"), self.home / "ready", await_creation=True
                        )
                    call.assert_called_once()


if __name__ == "__main__":
    unittest.main()
