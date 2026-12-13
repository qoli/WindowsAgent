"""The trusted LAN client never starts, wakes or authenticates a Windows task."""

import socket
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch
from urllib.parse import urlencode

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
                    "id": "notes.read",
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
            self.assertNotIn("harnessCompositions", value)
            self.assertFalse(state.exists())

    def test_catalog_owner_drives_selection_and_operation_identity(self):
        def entry(name, version):
            return {
                "id": name,
                "version": version,
                "description": "fixture",
                "effects": ["account.read"],
                "requiresForeground": False,
                "bundleSha256": "a" * 64,
            }

        other = entry("files.list", "1.2.0")
        owner = entry("notes.read", "2.3.0")
        catalog = {
            "protocol": 1,
            "skills": [other, owner],
            "accountSkill": owner["id"],
        }
        op = {"inputSchema": {}, "outputSchema": {}}
        response = {
            "requestId": "test",
            "skillId": owner["id"],
            "version": owner["version"],
            "result": {},
        }

        def request(path, payload=None, *, expected=None):
            if path == "/v1/skills":
                self.assertEqual(expected, client.REVIEWED_CATALOG)
                return catalog
            for item in catalog["skills"]:
                if path == "/v1/skills/{id}/versions/{version}".format(**item):
                    self.assertEqual(expected, item["bundleSha256"])
                    return item | {"SKILL.md": "guide", "operations": {"read": op}}
            self.assertIn(
                path,
                {
                    "/v1/account/status",
                    "/v1/skills/notes.read/versions/2.3.0/operations/read",
                },
            )
            self.assertEqual(payload, {})
            return response

        with (
            tempfile.TemporaryDirectory() as d,
            patch.object(client.Client, "request", side_effect=request),
        ):

            def execute(*args, **kwargs):
                return resident.execute(
                    Path(d), "http://127.0.0.1:8787", Path(d), *args, **kwargs
                )

            discovered = execute("discover")
            self.assertEqual(client.selection(discovered), "notes.read@2.3.0")
            self.assertEqual(discovered["operations"], ["read"])
            self.assertNotIn("harnessCompositions", discovered)
            self.assertEqual(
                execute("guide", selector="files.list@1.2.0")["id"], "files.list"
            )
            self.assertEqual(execute("status"), response)
            self.assertEqual(execute("invoke", "read", {}), response)
            for bad in ("", "notes.read@2.0.0"):
                with self.assertRaisesRegex(SystemExit, "UNAVAILABLE"):
                    execute("guide", selector=bad)
            response["skillId"] = other["id"]
            with self.assertRaisesRegex(SystemExit, "identity changed"):
                execute("status")
            with self.assertRaisesRegex(SystemExit, "identity changed"):
                execute("invoke", "read", {})

    def test_consent_is_bound_to_reviewed_release_data(self):
        owner = "notes.read@2.3.0"
        endpoint = "https://login.example.test/consent"
        scope = "notes.read"
        config = {"clientId": "example", "port": 8888}
        query = urlencode(
            {
                "client_id": config["clientId"],
                "response_type": "code",
                "scope": scope,
                "redirect_uri": "http://127.0.0.1:8888/callback",
                "code_challenge_method": "S256",
                "code_challenge": "a" * 43,
                "state": "test",
            }
        )
        url = endpoint + "?" + query
        with self.assertRaisesRegex(SystemExit, "OAuth"):
            client.validate_authorization(url, config, owner)
        pin = client.authorization_digest(owner, endpoint, scope)
        with patch.object(client, "REVIEWED_AUTHORIZATION", pin):
            self.assertEqual(client.validate_authorization(url, config, owner), "test")
            with self.assertRaisesRegex(SystemExit, "OAuth"):
                client.validate_authorization(url, config, "notes.read@2.4.0")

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
