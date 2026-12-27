import copy
import json
import subprocess
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import patch

import market_bridge as bridge


class Market(unittest.TestCase):
    def setUp(self):
        self.req = {
            "id": "1" * 32,
            "at": int(time.time()),
            "league": "Test",
            "base": "Ornate Plate",
            "rarity": "rare",
            "corrupted": False,
            "unidentified": False,
            "filters": [
                {"key": "res", "min": 38},
                {"key": "life", "min": 56},
                {"key": "ar", "min": 290},
            ],
        }
        self.known = {"Ornate Plate", "Razor Quarterstaff"}
        self.payload = bridge.build(self.req, "Test", self.known)

    def test_projection(self):
        p = self.payload
        self.assertEqual((p["limit"], p["sort"]), (5, {"price": "asc"}))
        self.assertEqual(p["query"]["status"], {"option": "securable"})
        self.assertEqual(
            p["query"]["filters"]["equipment_filters"]["filters"], {"ar": {"min": 290}}
        )
        self.assertEqual(
            p["query"]["stats"][0]["filters"][0],
            {"id": bridge.STATS["res"], "value": {"min": 38}},
        )
        for k in ["seller", "id", "at", "token", "rarity_name"]:
            self.assertNotIn(k, p)

    def test_reject_invalid_requests(self):
        for change in [
            {"id": "../bad"},
            {"at": int(time.time()) - 20},
            {"at": int(time.time()) + 9},
            {"path": "/tmp/anything"},
            {"base": "anything"},
            {"rarity": "unique"},
            {"corrupted": 1},
            {"unidentified": ""},
            {"league": "elsewhere"},
            {"filters": [{"key": "res", "min": True}]},
            {"filters": [{"key": "res", "min": 50001}]},
            {"filters": [{"key": "pseudo.test", "min": 1}]},
            {"filters": [{"key": "ar", "min": 122}] * 2},
            {"filters": [{"key": [], "min": 5}]},
        ]:
            with self.subTest(change=change), self.assertRaises(ValueError):
                bridge.build({**self.req, **change}, "Test", self.known)

    @patch.object(bridge.subprocess, "run")
    def test_sample_only(self, run):
        full = {
            "league": "Test",
            "coverage": "complete",
            "returned": 2,
            "total": 42,
            "listings": [
                {
                    "price": {"amount": 1, "currency": "exalted"},
                    "seller": "x",
                    "travelRef": "sensitive",
                },
                {"price": {"amount": 7, "currency": "bad!"}, "id": "unnecessary"},
            ],
        }
        run.return_value = subprocess.CompletedProcess([], 0, stdout=json.dumps(full))
        self.assertEqual(
            bridge.market(self.payload),
            {
                "total": 42,
                "partial": True,
                "offers": [{"amount": 1, "currency": "exalted"}],
            },
        )
        self.assertEqual(run.call_args.args[0], [str(bridge.HARNESS), "market"])
        for change in [
            {"league": "other"},
            {"listings": [{"gone": True}]},
            {"total": -1},
            {"listings": [{}] * 6},
        ]:
            run.return_value.stdout = json.dumps({**full, **change})
            with self.assertRaises(ValueError):
                bridge.market(self.payload)

    @patch.object(bridge.subprocess, "run")
    def test_service_errors(self, run):
        for code, kind in [
            ("TRADE_LOGIN_REQUIRED", "LOGIN"),
            ("MARKET_RATE_LIMIT", "LIMIT"),
            ("MARKET_CHALLENGE", "CHALLENGE"),
            ("MARKET_TLS_ERROR", "MARKET"),
        ]:
            run.return_value = subprocess.CompletedProcess(
                [],
                1,
                stderr=json.dumps({"error": {"code": code, "retryAfterSeconds": 2.1}}),
            )
            self.assertEqual(bridge.market(self.payload), {"error": kind, "wait": 3})

    def test_channel_allows_missing_and_racing_queries(self):
        channel = object.__new__(bridge.Channel)
        channel.root = "/C:/example/PoE2Price"
        with tempfile.TemporaryDirectory() as tmp:
            channel.scratch = Path(tmp)
            data = copy.deepcopy(self.req)
            contents = [b'{"malformed":', json.dumps(data).encode()]

            def send(command):
                if "ls" in command:
                    return "-rw-        1 0 0 25 Feb 1 10:00 query.json"
                (channel.scratch / "in").write_bytes(contents.pop(0))
                return ""

            channel.send = send
            self.assertIsNone(channel.read())
            self.assertEqual(channel.read(), data)
            channel.send = lambda command: "No such file"
            self.assertIsNone(channel.read())
            self.assertFalse((channel.scratch / "in").exists())


if __name__ == "__main__":
    unittest.main()
