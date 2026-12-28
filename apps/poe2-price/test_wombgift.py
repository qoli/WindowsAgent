"""Individual Wombgifts are priced by exact identity, level and Hiveblood."""

import json
import subprocess
import time
import unittest
from types import SimpleNamespace
from unittest.mock import patch

import market_bridge as bridge
import tooltip_reader as ocr


class Wombgift(unittest.TestCase):
    def setUp(self):
        self.base = "Lavish Wombgift"
        self.req = dict(
            id="a" * 32,
            at=int(time.time()),
            league="Test",
            base=self.base,
            rarity="currency",
            unidentified=False,
            corrupted=False,
            filters=None,
            wombgift=dict(level=78, hiveblood=327),
        )

    def build(self, **changes):
        return bridge.build(
            dict(self.req, **changes), "Test", {self.base, "Djinn Barya", "Gold Ring"}
        )

    def test_exact_level_and_pinned_type(self):
        payload = self.build()
        self.assertEqual(
            payload["query"],
            dict(
                type=self.base,
                status=dict(option="securable"),
                filters=dict(
                    type_filters=dict(filters=dict(ilvl=dict(min=78, max=78)))
                ),
            ),
        )
        self.assertEqual(payload["limit"], 10)
        self.assertNotIn("hiveblood", json.dumps(payload))
        for changes in [
            dict(base="Gold Ring"),
            dict(base="Other Wombgift"),
            dict(rarity="normal"),
            dict(name="any"),
            dict(trial=dict(areaLevel=1, count=1)),
            dict(identified=True),
            dict(corrupted=True),
            dict(unidentified=True),
            dict(filters=[]),
            dict(wombgift=None),
            dict(wombgift=dict(level=78, hiveblood=0)),
            dict(wombgift=dict(level=True, hiveblood=327)),
            dict(wombgift=dict(level=78, hiveblood="327")),
            dict(wombgift=dict(level=78, hiveblood=327, note="any")),
        ]:
            with self.assertRaises(ValueError):
                self.build(**changes)
        self.req.pop("wombgift")
        with self.assertRaises(ValueError):
            self.build(rarity="normal")

    def listing(self, amount, blood="327", **changes):
        item = dict(
            typeLine=self.base,
            baseType=self.base,
            ilvl=78,
            frameType=5,
            identified=True,
            properties=[
                dict(name="Item Level", values=["78"]),
                dict(name="Requires {0} [Hiveblood]", values=[blood]),
            ],
            explicitMods=[
                dict(description="Can grow into a Currency item on the Genesis Tree")
            ],
        )
        item.update(changes)
        return dict(item=item, price=dict(amount=amount, currency="chaos"))

    def quote(self, rows):
        data = dict(
            searchedAt="2026-12-27T17:39:07Z",
            league="Test",
            listings=rows,
            coverage="complete",
            total=len(rows),
            returned=len(rows),
        )
        with patch.object(
            bridge.subprocess,
            "run",
            return_value=subprocess.CompletedProcess(
                [], 0, stdout=json.dumps(data).encode()
            ),
        ):
            return bridge.market(self.build(), wombgift=self.req["wombgift"])

    def test_wrong_cost_excluded_but_missing_evidence_marks_partial(self):
        reply = self.quote(
            [self.listing(1, "558")] + [self.listing(i) for i in range(2, 11)]
        )
        self.assertEqual(
            (reply["examined"], reply["total"], reply["partial"]), (10, 10, False)
        )
        self.assertEqual([o["amount"] for o in reply["offers"]], [2, 3, 4, 5, 6])
        self.assertGreater(reply["sampledAt"], 0)
        self.assertFalse(self.quote([self.listing(1, "558")])["offers"])
        for row in [
            self.listing(1, ilvl=79),
            self.listing(1, properties=[]),
            self.listing(1, properties=self.listing(1)["item"]["properties"] * 2),
            self.listing(1, baseType="Banded Wombgift"),
            self.listing(1, "32O"),
            self.listing(1, explicitMods=[]),
            self.listing(1, explicitMods=[dict(description=None)]),
            self.listing(1, identified=False),
            self.listing(1, corrupted=True),
        ]:
            reply = self.quote([row, self.listing(2)])
            self.assertTrue(reply["partial"])
            self.assertEqual([o["amount"] for o in reply["offers"]], [2])

    def test_ocr_needs_a_repeated_read_of_both_fields(self):
        reader = ocr.Reader()

        def line(text, y):
            return SimpleNamespace(
                text=text, center=(500, y), recognition=0.99, detection=0.95
            )

        title, level, cost, action = (
            line("奢華之胎贈", 126),
            line("物品等級：78", 178),
            line("需要 327 巢裔之血", 206),
            line("從倉庫中取出", 395),
        )
        reader.confirm = lambda _, row, *a, **kw: ocr.norm(row.text)

        def read(*lines):
            return reader.currency(None, None, [title, *lines], 500, 100, 440)

        self.assertEqual(
            read(level, cost, action)["stats"], ["物品等級:78", "需要327巢裔之血"]
        )
        for bad in [
            (level, cost),
            (level, action),
            (level, cost, cost, action),
            (level, line("需要 32O 巢裔之血", 206), action),
        ]:
            with self.assertRaises(ocr.Reject):
                read(*bad)
        reader.confirm = (
            lambda _, row, *a, **kw: "" if row == cost else ocr.norm(row.text)
        )
        with self.assertRaises(ocr.Reject):
            read(level, cost, action)
