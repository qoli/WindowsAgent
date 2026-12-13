"""The trusted LAN client never starts, wakes or authenticates a Windows task."""

import socket
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

sys.path.insert(
    0,
    str(Path(__file__).resolve().parents[2] / ".agents/skills/use-windows-pc/scripts"),
)
import companion_client as client  # noqa: E402
import companion_resident as resident  # noqa: E402


class ResidentTests(unittest.TestCase):
    def test_reject_public_or_redirected_pc(self):
        with tempfile.TemporaryDirectory() as tmp:
            for origin in (
                "https://example.test:8787",
                "http://user@example.test:8787",
                "http://example.test:8787/alternate",
            ):
                with self.assertRaisesRegex(SystemExit, "Invalid configured"):
                    client.Client(origin, Path(tmp))
            with patch.object(socket, "socket") as dial:
                with self.assertRaisesRegex(SystemExit, "trusted LAN"):
                    client._dial("203.0.113.1", 8787)
                dial.assert_not_called()

    def test_upgrade_is_fixed_and_bodyless(self):
        for response in (
            b"HTTP/1.1 302 Found\r\nLocation: https://other.invalid\r\n\r\n",
            b"HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: other\r\n\r\n",
            b"HTTP/1.1 503 Service Unavailable\r\nContent-Length: 0\r\n\r\n",
        ):
            outgoing, peer = socket.socketpair()
            with outgoing, peer:
                peer.sendall(response)
                with self.assertRaises(SystemExit):
                    client._upgrade(outgoing)
                sent = peer.recv(4096)
                self.assertTrue(sent.startswith(b"GET /v1/companion HTTP/1.1\r\n"))
                self.assertTrue(sent.endswith(b"\r\n\r\n"))
                self.assertNotIn(b"Authorization", sent)
                self.assertNotIn(b"account", sent)

    def test_discovery_requires_no_private_directory(self):
        with (
            tempfile.TemporaryDirectory() as d,
            patch.object(resident, "Client") as factory,
        ):
            state = Path(d) / "state"
            origin = "http://127.0.0.1:8787"
            factory.return_value.select.return_value = (
                {"skills": []},
                "/unused",
                {
                    "id": "poe2.profile",
                    "version": "1.0.0",
                    "description": "fixture",
                    "operations": {},
                    "SKILL.md": "fixture",
                },
            )
            value = resident.execute(Path(d) / "missing", origin, state, "discover")
            factory.assert_called_once_with(origin, state)
            self.assertEqual(value["guide"], "fixture")
            self.assertNotIn("wakeInvocation", value)
            self.assertFalse(state.exists())

    def test_corrupt_local_identity_does_not_connect(self):
        with (
            tempfile.TemporaryDirectory() as tmp,
            patch.object(client, "_dial") as dial,
        ):
            origin = "http://127.0.0.1:8787"
            saved = client.Client(origin, Path(tmp)).known
            saved.write_text("changed")
            with self.assertRaisesRegex(SystemExit, "saved Companion identity"):
                client.Client(origin, Path(tmp))
            dial.assert_not_called()
