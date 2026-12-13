"""Run against a locally built Companion. No GGG access is necessary."""

import io
import json
import os
import socket
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from unittest.mock import patch
from client import Client
from companion_client import commands, run, validate_catalog, validate_review

LINKS = "poe2.skill-links@1.0.0"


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

    def test_select_matching_skill_and_pin_before_dispatch(self):
        self.start()
        client = Client(self.root)
        catalog = client.discover()
        self.assertEqual(
            [s["id"] for s in catalog["skills"]], ["poe2.profile", "poe2.skill-links"]
        )
        self.assertEqual(catalog["accountSkill"], "poe2.profile")
        with patch.object(client, "request", wraps=client.request) as fetch:
            base, bundle = client.load(LINKS)
            self.assertEqual(base, "/v1/skills/poe2.skill-links/versions/1.0.0")
            self.assertEqual(
                [c.args[0] for c in fetch.call_args_list], ["/v1/skills", base]
            )
            self.assertEqual(fetch.call_args_list[0].kwargs["expected"], client.bundle)
            self.assertEqual(
                fetch.call_args_list[1].kwargs["expected"],
                catalog["skills"][1]["bundleSha256"],
            )
            self.assertIn("get-skill-links", bundle["operations"])
            self.assertNotIn("get-profile", bundle["operations"])
        with self.assertRaisesRegex(SystemExit, "Undeclared"):
            client.invoke("get-profile", {}, LINKS)
        with self.assertRaisesRegex(SystemExit, "ACCOUNT_AUTH_REQUIRED"):
            client.invoke("list-characters", {}, LINKS)
        with self.assertRaisesRegex(SystemExit, "CHARACTER_SELECTION_REQUIRED"):
            client.invoke("get-skill-links", {"characterRef": "fixture"}, LINKS)
        with self.assertRaisesRegex(
            SystemExit, "SKILL_VERSION_OR_OPERATION_UNAVAILABLE"
        ):
            client.load("poe2.skill-links@2.0.0")
        with self.assertRaisesRegex(SystemExit, "Unreviewed"):
            client.request(base, expected=catalog["skills"][0]["bundleSha256"])
        reply = run(client, self.root, "status")
        self.assertEqual(reply["skillId"], "poe2.profile")
        self.assertFalse(reply["result"]["accessValid"])

    def test_catalog_cannot_redirect_or_downgrade(self):
        self.start()
        client = Client(self.root)
        doc = client.discover()
        entries = doc["skills"]
        for invalid in [
            doc | {"protocol": True},
            doc | {"accountSkill": "unknown"},
            doc | {"skills": [entries[0]]},
            doc | {"skills": entries * 10},
            doc | {"skills": [entries[0], entries[0] | {"version": "2.0.0"}]},
            *[
                doc | {"skills": [entries[0], entries[1] | overrides]}
                for overrides in [
                    {"id": "some/other"},
                    {"version": "../version"},
                    {"bundleSha256": "not-a-pin"},
                    {"effects": ["account.write"]},
                    {"requiresForeground": True},
                ]
            ],
        ]:
            with self.subTest(doc=invalid), self.assertRaises(SystemExit):
                validate_catalog(invalid, True)
        self.assertRaises(SystemExit, validate_catalog, doc, False)
        self.assertRaises(
            SystemExit,
            validate_review,
            {"catalogSha256": client.bundle, "bundleSha256": client.bundle},
            client.bundle,
        )
        with patch.object(
            client, "_catalog", return_value=doc | {"skills": list(reversed(entries))}
        ):
            self.assertEqual(client.load()[1]["id"], "poe2.profile")
        with patch.object(
            client, "_catalog", return_value=doc | {"accountSkill": "poe2.skill-links"}
        ):
            with self.assertRaisesRegex(SystemExit, "Account Skill mismatch"):
                run(client, self.root, "status")
        _, skill = client.load(LINKS)
        with (
            patch.object(client, "_catalog", return_value=doc),
            patch.object(client, "request", return_value=skill | {"id": "other"}),
        ):
            with self.assertRaisesRegex(SystemExit, "metadata changed"):
                client.load(LINKS)
        with patch.object(
            client,
            "request",
            return_value={
                "requestId": "id",
                "skillId": "poe2.profile",
                "version": "1.0.0",
                "result": {},
            },
        ) as request:
            with self.assertRaisesRegex(SystemExit, "identity changed"):
                client.operation("/fixture", {}, LINKS)
            request.assert_called_once()

    def test_interactive_selector(self):
        self.start()
        client = Client(self.root)
        stream = io.StringIO(
            "guide "
            + LINKS
            + "\ninvoke "
            + LINKS
            + ' get-skill-links {"characterRef": "fixture"}\nquit\n'
        )
        with (
            patch("sys.stdin", stream),
            patch("sys.stdout", new_callable=io.StringIO) as out,
            patch("sys.stderr", new_callable=io.StringIO) as err,
        ):
            commands(client, self.root)
        self.assertEqual(json.loads(out.getvalue())["id"], "poe2.skill-links")
        self.assertIn("CHARACTER_SELECTION_REQUIRED", err.getvalue())
        self.assertNotIn("Undeclared", err.getvalue())

    def test_legacy_catalog_checks_metadata_against_guide(self):
        client = Client.__new__(Client)
        client.multi = False
        client.bundle = "0" * 64
        meta = {
            "id": "poe2.profile",
            "version": "1.0.0",
            "description": "original",
            "requiresForeground": False,
            "effects": ["account.read"],
        }
        legacy = {"protocol": 1, "skills": [meta]}
        skill = meta | {
            "SKILL.md": "fixture",
            "operations": {"read": {"inputSchema": {}, "outputSchema": {}}},
        }
        with patch.object(client, "request", side_effect=[legacy, skill]) as get:
            self.assertEqual(client.discover(), legacy)
            self.assertEqual(get.call_args.kwargs["expected"], client.bundle)
        with patch.object(
            client, "request", side_effect=[legacy, skill | {"description": "changed"}]
        ):
            with self.assertRaisesRegex(SystemExit, "metadata changed"):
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
