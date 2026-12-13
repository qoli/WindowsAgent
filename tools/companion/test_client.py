"""Exercise the real Companion through the same HTTP Upgrade as the Agent."""

import json
import os
import socket
import signal
import subprocess
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import patch
from urllib.parse import parse_qs, urlencode, urlsplit
from urllib.request import urlopen

from client import Client
from companion_client import (
    REVIEWED_CATALOG,
    run,
    selection,
    validate_authorization,
    validate_catalog,
)

LINKS = "poe2.skill-links@1.0.0"
MARKET = "poe2.market@1.0.0"


class CompanionTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        cls.root = Path(tmp.name)
        cls.binary = os.environ.get("COMPANION_BIN", ".build/companion")
        cls.base = [cls.binary, "--data-dir", tmp.name]
        subprocess.run([*cls.base, "--initialize-identity"], check=True)
        fixture = cls.root / "fixture"
        subprocess.run(
            ["go", "test", "-c", "-o", str(fixture), "./internal/companionlink"],
            check=True,
        )
        proc = subprocess.Popen(
            [str(fixture), "-test.run=^TestClientFixture$"],
            text=True,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            env={**os.environ, "WINDOWSAGENT_COMPANION_TEST_DATA": tmp.name},
        )
        cls.addClassCleanup(proc.stdout.close)
        cls.addClassCleanup(proc.wait, timeout=5)
        cls.addClassCleanup(proc.stdin.close)
        cls.origin = proc.stdout.readline().strip()
        if not cls.origin.startswith("http://127.0.0.1:"):
            raise AssertionError("invalid test entry point")

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.state = Path(tmp.name)

    def start(self):
        with socket.socket() as selected:
            selected.bind(("127.0.0.1", 0))
            address = "127.0.0.1:" + str(selected.getsockname()[1])
        proc = subprocess.Popen([*self.base, "--health-listen", address])

        def stop():
            if proc.poll() is None:
                proc.send_signal(signal.SIGINT)
                proc.wait(timeout=5)

        self.addCleanup(stop)
        for _ in range(80):
            if proc.poll() is not None:
                self.fail("Companion failed to start")
            try:
                with urlopen("http://" + address + "/healthz", timeout=1) as response:
                    self.assertEqual(json.load(response), {"status": "ok"})
                return stop
            except OSError:
                time.sleep(0.05)
        self.fail("Companion health timeout")

    def test_new_client_across_restarts(self):
        self.assertEqual(
            subprocess.check_output([self.binary, "--digest"], text=True).strip(),
            REVIEWED_CATALOG,
        )
        stop = self.start()
        client = Client(self.origin, self.state)
        self.assertIsNone(client.pin)
        before = client.discover()
        self.assertEqual([client.known], list(self.state.iterdir()))
        stop()
        self.start()
        after = Client(self.origin, self.state)
        self.assertEqual(client.pin, after.pin)
        self.assertEqual(after.discover(), before)
        with tempfile.TemporaryDirectory() as blank:
            self.assertEqual(Client(self.origin, Path(blank)).discover(), before)
        client.known.write_text("a" * 64)
        with self.assertRaisesRegex(SystemExit, "certificate mismatch"):
            Client(self.origin, self.state).discover()

    def test_direct(self):
        self.start()
        client = Client(self.origin, self.state)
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

    def test_release_authorization_pin_matches_provider(self):
        # Begin only creates a challenge in this isolated process. No browser,
        # real account, token exchange or request to the provider is involved.
        self.start()
        client = Client(self.origin, self.state)
        _, _, skill = client.select(account=True)
        owner = selection(skill)
        config = {"clientId": "test", "contact": "test@example.org", "port": 8888}
        url = client.operation("/v1/account/begin", config, owner)["result"]["url"]
        endpoint, _, query = url.partition("?")
        params = parse_qs(query)
        self.assertEqual(owner, "poe2.profile@1.0.0")
        self.assertEqual(endpoint, "https://www.pathofexile.com/oauth/authorize")
        self.assertEqual(params["scope"], ["account:characters"])
        self.assertEqual(validate_authorization(url, config, owner), params["state"][0])
        for field, values in {
            "client_id": ["other"],
            "scope": ["account:characters account:other"],
            "redirect_uri": ["http://127.0.0.1:8889/callback"],
            "response_type": ["token"],
            "code_challenge_method": ["plain"],
            "code_challenge": ["bad"],
            "state": [""],
            "extra": ["1"],
        }.items():
            with self.subTest(field=field), self.assertRaisesRegex(SystemExit, "OAuth"):
                changed = urlencode(params | {field: values}, doseq=True)
                validate_authorization(endpoint + "?" + changed, config, owner)
        for bad in (
            url.replace(urlsplit(url).netloc, "other.invalid"),
            url.replace("https://", "http://"),
            url + "&state=other",
            url + "&scope=extra",
            url + "#fragment",
            url + "\n",
        ):
            with self.assertRaisesRegex(SystemExit, "OAuth"):
                validate_authorization(bad, config, owner)
        with self.assertRaisesRegex(SystemExit, "OAuth"):
            validate_authorization(url, config, LINKS)

    def test_select_matching_skill_and_pin_before_dispatch(self):
        self.start()
        client = Client(self.origin, self.state)
        catalog = client.discover()
        self.assertEqual(
            [s["id"] for s in catalog["skills"]],
            ["poe2.market", "poe2.profile", "poe2.skill-links"],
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
                next(
                    s["bundleSha256"]
                    for s in catalog["skills"]
                    if selection(s) == LINKS
                ),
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

    def test_public_read_without_account(self):
        self.start()
        client = Client(self.origin, self.state)
        _, bundle = client.load(MARKET)
        self.assertEqual(bundle["effects"], ["public.read"])
        self.assertFalse(bundle["requiresForeground"])
        self.assertEqual(
            set(bundle["operations"]),
            {"list-leagues", "get-filters", "find-items", "find-stats", "search"},
        )
        self.assertIn("search", bundle["SKILL.md"])
        with self.assertRaisesRegex(SystemExit, "Account Skill mismatch"):
            client.select(MARKET, account=True)
        with self.assertRaisesRegex(SystemExit, "Undeclared"):
            client.invoke("list-characters", {}, MARKET)
        with self.assertRaisesRegex(SystemExit, "INVALID_INPUT"):
            client.invoke("search", {"league": "fixture", "url": "invalid"}, MARKET)
        self.assertFalse(run(client, self.root, "status")["result"]["accessValid"])

    def test_catalog_cannot_redirect_or_downgrade(self):
        self.start()
        client = Client(self.origin, self.state)
        doc = client.discover()
        entries = doc["skills"]
        for invalid in [
            doc | {"protocol": True},
            doc | {"accountSkill": "unknown"},
            doc | {"accountSkill": "poe2.market"},
            doc
            | {
                "skills": [
                    entries[0] | {"effects": ["public.read", "account.read"]},
                    entries[1],
                ]
            },
            doc | {"skills": [entries[0]]},
            doc | {"skills": entries * 10},
            doc | {"skills": [entries[1], entries[1] | {"version": "2.0.0"}]},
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
                validate_catalog(invalid)
        with patch.object(
            client, "_catalog", return_value=doc | {"skills": list(reversed(entries))}
        ):
            self.assertEqual(client.load()[1]["id"], "poe2.profile")
        with patch.object(client, "_fetch") as fetch:
            with self.assertRaisesRegex(SystemExit, "Account Skill mismatch"):
                client.select(LINKS, account=True)
            fetch.assert_not_called()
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
