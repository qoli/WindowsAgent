import json
import subprocess
import time
import unittest
from types import SimpleNamespace
from unittest.mock import patch

import market_bridge as bridge
import tooltip_reader as ocr


class Trial(unittest.TestCase):
    def setUp(self):
        self.known = {"Djinn Barya", "Inscribed Ultimatum", "Emerald"}
        self.req = dict(
            id="a" * 32,
            at=int(time.time()),
            league="Test",
            base="Inscribed Ultimatum",
            rarity="currency",
            unidentified=False,
            corrupted=False,
            filters=None,
            trial=dict(areaLevel=54, count=4),
        )

    def build(self, **overrides):
        return bridge.build(dict(self.req, **overrides), "Test", self.known)

    def test_exact_area_independent_of_item_level(self):
        for base, area, count in [
            ("Djinn Barya", 28, 1),
            ("Inscribed Ultimatum", 54, 4),
        ]:
            p = self.build(base=base, trial=dict(areaLevel=area, count=count))
            self.assertEqual(
                p["query"],
                dict(
                    status={"option": "securable"},
                    type=base,
                    filters={
                        "misc_filters": {
                            "filters": {"area_level": {"min": area, "max": area}}
                        }
                    },
                ),
            )
            self.assertEqual(p["limit"], 5)
        self.assertEqual(
            self.build(trial=dict(areaLevel=80, count=10, hint="Deadly"))["limit"], 10
        )

    def test_only_allow_typed_tickets(self):
        for change in [
            dict(base="Emerald"),
            dict(base="Missing"),
            dict(name="other"),
            dict(corrupted=True),
            dict(unidentified=True),
            dict(anyCorruption=False),
            dict(rarity="normal"),
            dict(filters=[]),
            dict(filters=[dict(key="ilvl", min=54)]),
            dict(trial=None),
            dict(trial=dict(areaLevel=54)),
            dict(trial=dict(areaLevel=True, count=4)),
            dict(trial=dict(areaLevel=54, count="4")),
            dict(trial=dict(areaLevel=101, count=4)),
            dict(trial=dict(areaLevel=54, count=0)),
            dict(trial=dict(areaLevel=54, count=4, hint="Unknown")),
            dict(trial=dict(areaLevel=54, count=4, raw="note")),
            dict(base="Djinn Barya", trial=dict(areaLevel=80, count=4, hint="Deadly")),
        ]:
            with self.subTest(change=change), self.assertRaises(ValueError):
                self.build(**change)
        for rarity in ("normal", "currency"):
            req = dict(self.req, rarity=rarity)
            del req["trial"]
            with self.assertRaises(ValueError):
                bridge.build(req, "Test", self.known)

    @staticmethod
    def listing(amount, level=54, count=4, hint=None):
        item = dict(
            baseType="Inscribed Ultimatum",
            typeLine="Inscribed Ultimatum",
            ilvl=level + 2,
            properties=[
                dict(name="Area Level", values=[str(level)]),
                dict(name="Number of Trials", values=[str(count)]),
            ],
        )
        if hint:
            item["properties"].append(dict(name="", values=[hint]))
        return dict(
            price=dict(amount=amount, currency="exalted"), item=item, seller="private"
        )

    def quote(self, listings, **overrides):
        data = dict(
            searchedAt="2026-12-27T17:39:07.467Z",
            league="Test",
            listings=listings,
            coverage="complete",
            total=len(listings),
            returned=len(listings),
        )
        data.update(overrides)
        proc = subprocess.CompletedProcess([], 0, stdout=json.dumps(data).encode())
        with patch.object(bridge.subprocess, "run", return_value=proc):
            return bridge.market(self.build(), trial=self.req["trial"])

    def test_count_verified_and_other_trials_excluded(self):
        r = self.quote([self.listing(1, count=7), self.listing(2), self.listing(3)])
        self.assertEqual([v["amount"] for v in r["offers"]], [2, 3])
        self.assertEqual((r["total"], r["examined"], r["partial"]), (3, 3, False))
        self.assertGreater(r["sampledAt"], 0)
        self.assertNotIn("private", json.dumps(r))
        self.assertEqual(self.quote([])["offers"], [])
        self.assertFalse(self.quote([])["partial"])

    def test_fate_hints(self):
        self.req["trial"] = dict(areaLevel=80, count=10, hint="Victorious")
        rows = [self.listing(1, 80, 10, "Deadly"), self.listing(2, 80, 10, "Cowardly")]
        rows += [self.listing(n, 80, 10, "Victorious") for n in range(3, 11)]
        r = self.quote(rows, total=500)
        self.assertEqual([v["amount"] for v in r["offers"]], [3, 4, 5, 6, 7])
        self.assertEqual((r["examined"], r["partial"]), (10, False))
        self.assertEqual(self.quote(rows[:2])["offers"], [])
        self.req["trial"].pop("hint")
        self.assertEqual(self.quote(rows[:2])["offers"], [])

    def test_incomplete_listings(self):
        for prop in [
            {"baseType": "other"},
            {"properties": []},
            {"corrupted": True},
            {"properties": self.listing(1)["item"]["properties"] * 2},
            {"properties": [None]},
        ]:
            wrong = self.listing(1)
            wrong["item"].update(prop)
            r = self.quote([wrong, self.listing(2)])
            self.assertTrue(r["partial"])
            self.assertEqual([v["amount"] for v in r["offers"]], [2])
        self.assertTrue(self.quote([self.listing(1, 80)])["partial"])
        self.assertTrue(self.quote([self.listing(1)], total=10)["partial"])
        self.assertTrue(self.quote([self.listing(1)], goneIds=["gone"])["partial"])

    def test_confirm_both_fields_and_action(self):
        def line(text, y):
            return SimpleNamespace(
                text=text, center=(500, y), recognition=0.99, detection=0.95
            )

        reader = ocr.Reader()
        reader.confirm = lambda _, row, *a, **kw: ocr.norm(row.text)
        title = line("最後通牒雕刻", 126)
        area, count, hint, action = (
            line("區域等級：80", 178),
            line("試煉數量：10", 206),
            line("致命", 234),
            line("從倉庫中取出", 395),
        )

        def read(lines):
            return reader.currency(None, None, [title] + lines, 500, 100, 440)

        self.assertEqual(
            read([area, count, hint, action])["stats"],
            ["區域等級:80", "試煉數量:10", "致命"],
        )
        for bad in (
            [area, action],
            [area, count],
            [count, area, area, action],
            [line("物品等級:80", 178), count, action],
            [area, line("試煉數量:1O", 206), action],
        ):
            with self.assertRaises(ocr.Reject):
                read(bad)
        reader.confirm = (
            lambda _, row, *a, **kw: "" if row == count else ocr.norm(row.text)
        )
        with self.assertRaises(ocr.Reject):
            read([area, count, action])
