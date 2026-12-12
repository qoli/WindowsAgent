"""Run against a locally built Companion. No GGG access is necessary."""

import json
import os
import socket
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from client import Client


class PairingTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.binary = os.environ.get("COMPANION_BIN", ".build/companion")
        self.token_hash = subprocess.check_output(
            [
                sys.executable,
                str(Path(__file__).with_name("client.py")),
                tmp.name,
                "init",
            ],
            text=True,
        ).strip()
        (self.root / "reviewed.sha256").write_bytes(
            subprocess.check_output([self.binary, "--digest"])
        )

    def start(self, *args):
        p = subprocess.Popen(
            [self.binary, "--token-sha256", self.token_hash, *args],
            text=True,
            stdout=subprocess.PIPE,
        )
        self.addCleanup(p.stdout.close)
        self.addCleanup(p.wait, timeout=5)
        self.addCleanup(p.terminate)
        metadata = json.loads(p.stdout.readline())
        (self.root / "ready.json").write_text(json.dumps(metadata))
        return p

    def test_direct(self):
        self.start()
        client = Client(self.root)
        _, bundle = client.load()
        self.assertIn("SKILL.md", bundle)
        with self.assertRaisesRegex(SystemExit, "Undeclared"):
            client.invoke("unknown", {})
        with self.assertRaisesRegex(SystemExit, "ACCOUNT_AUTH_REQUIRED"):
            client.invoke("list-characters", {})
        client.bundle = "0" * 64
        with self.assertRaisesRegex(SystemExit, "Unreviewed"):
            client.load()
        client.pin = "0" * 64
        with self.assertRaisesRegex(SystemExit, "certificate mismatch"):
            client.discover()

    def test_reverse_lifetime(self):
        with socket.create_server(("127.0.0.1", 0)) as listener:
            listener.settimeout(5)
            p = self.start("--connect", "127.0.0.1:%d" % listener.getsockname()[1])
            accepted, _ = listener.accept()
        with accepted:
            client = Client(self.root, accepted)
            try:
                client.load()
                with self.assertRaisesRegex(SystemExit, "ACCOUNT_AUTH_REQUIRED"):
                    client.invoke("list-characters", {})
            finally:
                client.connection.close()
        self.assertEqual(p.wait(timeout=3), 0)


if __name__ == "__main__":
    unittest.main()
