import copy
import json
import os
import subprocess
import sys
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import Mock, call, patch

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

    def test_missing_reader_does_not_block_next_clipboard_lookup(self):
        # Real dispatcher and market worker with an isolated channel and no
        # vision imports, agent connection, market access or clipboard I/O.
        frame = dict(
            id="a" * 32,
            mode="tooltip",
            trigger="F8-double",
            pid=42,
            at=self.req["at"],
            atMs=1000 * self.req["at"],
            league="Test",
        )
        quote = {"offers": [{"amount": 2, "currency": "chaos"}], "total": 1}
        channel = Mock()
        channel.read.side_effect = [frame, frame, self.req, self.req, self.req]
        hidden = dict.fromkeys(
            ("directml_ocr", "tooltip_reader", "cv2", "numpy", "onnxruntime")
        )
        with (
            tempfile.TemporaryDirectory() as work,
            patch.dict(sys.modules, hidden),
            patch.object(bridge, "Channel", return_value=channel),
            patch.object(bridge, "market", return_value=quote) as market,
            patch.object(bridge, "log"),
        ):
            state = Path(work)
            for file, data in {
                "connection": dict(league="Test", folder="test", directOCR=True),
                "bases": [dict(EN=self.req["base"], Group="armour")],
                "jewels": {"test": dict(key="j1", id="explicit.stat_1")},
                "variants": [],
            }.items():
                (state / (file + ".json")).write_text(json.dumps(data))
            mask = os.umask(0o077)
            try:
                with self.assertRaises(StopIteration):
                    bridge.serve(state)
            finally:
                os.umask(mask)
        market.assert_called_once_with(self.payload, None)
        self.assertEqual(
            channel.reply.call_args_list,
            [call(frame, {"error": "READER"}), call(self.req, quote)],
        )
        channel.close.assert_called_once()

    def test_recipe_gem_is_exact_and_bounded(self):
        base = "Powered by Verisium"
        variants = {("gem", "", base)}
        req = dict(self.req, rarity="gem", base=base, filters=None, gemLevel=18)
        p = bridge.build(req, "Test", self.known, variants)
        self.assertEqual(
            p["query"]["filters"]["misc_filters"]["filters"],
            {"corrupted": {"option": "false"}, "gem_level": {"min": 18, "max": 18}},
        )
        for change in [{"gemLevel": v} for v in (0, 21, -1, "18", 18.0, True, None)] + [
            dict(base="Ornate Plate", rarity="normal"),
            dict(corrupted=True),
            dict(unidentified=True),
            dict(filters=[{"key": "ilvl", "min": 18}]),
            dict(base="unknown"),
        ]:
            with self.subTest(change=change), self.assertRaises(ValueError):
                bridge.build({**req, **change}, "Test", self.known, variants)
        del req["gemLevel"]
        support = bridge.build(req, "Test", self.known, variants)
        self.assertNotIn(
            "gem_level", support["query"]["filters"]["misc_filters"]["filters"]
        )

    @patch.object(bridge.subprocess, "run")
    def test_filter_other_levels_and_incomplete_gems(self, run):
        base = "Powered by Verisium"
        req = dict(self.req, rarity="gem", base=base, filters=None, gemLevel=18)
        p = bridge.build(req, "Test", self.known, {("gem", "", base)})
        level = dict(name="Level", values=["18"])
        full = dict(name="Level", values=["20 (Max)"])
        item = dict(baseType=base, typeLine=base, frameType=4, properties=[level])
        other = dict(item, properties=[full])
        self.assertTrue(bridge.gem_matches(other, base, 20))
        self.assertFalse(bridge.gem_matches(other, base, 18))
        self.assertFalse(
            bridge.gem_matches(dict(item, properties=[level, level]), base, 18)
        )
        samples = [
            other,
            dict(item, baseType="Other"),
            dict(item, properties=[], requirements=[level], ilvl=18),
            dict(item, corrupted=True),
            item,
        ]
        data = dict(
            league="Test",
            coverage="complete",
            returned=5,
            total=153,
            listings=[
                dict(item=s, price={"amount": i, "currency": "chaos"})
                for i, s in enumerate(samples, 1)
            ],
        )
        run.return_value = subprocess.CompletedProcess([], 0, stdout=json.dumps(data))
        self.assertEqual(
            bridge.market(p),
            dict(offers=[{"amount": 5, "currency": "chaos"}], total=153, partial=True),
        )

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
        channel.published = {}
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

    def test_handoff_never_reopens_an_outstanding_request_or_blocks_a_lane(self):
        c = object.__new__(bridge.Channel)
        c.root = "/C:/example/PoE2Price"
        c.published = {}
        c.send = Mock(return_value="-rw- 1 0 0 48 Feb 1 10:00 reply.json")
        new = dict(self.req, id="2" * 32)
        c._read = Mock(return_value=new)
        with (
            tempfile.TemporaryDirectory() as tmp,
            patch.object(bridge.time, "monotonic", return_value=30) as tick,
        ):
            c.scratch = Path(tmp)
            c.reply(self.req, {"error": "NO_MATCH"})
            c.send.reset_mock()
            self.assertIsNone(c.read())
            c._read.assert_not_called()
            c.send.assert_called_once_with(
                f'-@ls -ln "{c.root}/offer-{self.req["id"]}.json"'
            )
            self.assertEqual(c.read(way=True), new)
            c._read.assert_called_once_with(True)
            tick.return_value = 30.36
            self.assertEqual(c.read(), new)
            self.assertFalse(c.published)
            c.reply(new, {"error": "NO_MATCH"})
            c.send.return_value = "No such file"
            c._read.return_value = None
            self.assertIsNone(c.read())
            self.assertFalse(c.published)

    @patch.object(bridge.time, "monotonic", return_value=1)
    def test_late_offer_cleanup_is_bound_to_the_published_lane_and_id(self, tick):
        c = object.__new__(bridge.Channel)
        c.root = "/C:/example/PoE2Price"
        c.published = {}
        c.send = Mock()
        cache = dict(self.req, mode="cache")
        ref = dict(self.req, mode="poe2way", id="a" * 32)
        with tempfile.TemporaryDirectory() as tmp:
            c.scratch = Path(tmp)
            c.reply(cache, {"cache": {"hit": False}})
            c.reply(ref, {"error": "NO_MATCH"})
            self.assertIn("/way-offer-" + ref["id"], c.send.call_args.args[0])
            c.send.reset_mock()
            tick.return_value = 2
            c._read = Mock(side_effect=[ref, cache, None, ref, cache])
            c.read(way=True)
            c.read()
            c.send.assert_not_called()
            c.read()
            c.read(way=True)
            c.send.assert_called_once_with(f'-@rm "{c.root}/offer-{cache["id"]}.json"')
            c.read(way=True)
            self.assertEqual(
                c.send.call_args.args[0], f'-@rm "{c.root}/way-offer-{ref["id"]}.json"'
            )
            self.assertFalse(c.published)


if __name__ == "__main__":
    unittest.main()
