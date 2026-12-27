"""Regression tests with synthetic, private, per-test ledgers."""

import datetime as dt
import json
from pathlib import Path
import sqlite3
import tempfile
import time
import unittest

from history import Journals, recent, records
from ledger import FILE, clipboard_key, micros, open_readonly
from market_bridge import build, cached_price
from portfolio import inspect, position, totals

RAW = "物品種類: 珠寶\r\n稀有度: 稀有\r\n測試樣本\r\n綠寶石\r\n--------\r\n物品等級: 72\r\n--------\r\n{ 前綴 (階層: 2) }\r\n增加 12(8-12)% 閃電傷害\r\n"
CASH = (
    "物品種類: 可堆疊通貨\r\n稀有度: 通貨\r\n神聖石\r\n--------\r\n堆疊數量: 13/10\r\n"
)


def uid(i):
    return f"{i:032x}"


def timestamp(offset=0):
    return (START + dt.timedelta(seconds=offset)).isoformat()


START = dt.datetime.now(dt.timezone.utc) - dt.timedelta(seconds=120)


def copy(i, raw=RAW):
    return dict(
        id=uid(i), source="clipboard", league="Test", raw=raw, copiedAt=timestamp(i)
    )


def event(i, check, kind, source="clipboard", **details):
    return dict(
        id=uid(i),
        checkId=uid(check),
        league="Test",
        at=timestamp(i),
        source=source,
        event=kind,
        details=details,
    )


class LedgerTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.j = None
        self.reopen()
        self.addCleanup(lambda: self.j.store.close())

    def reopen(self):
        if self.j:
            self.j.store.close()
        self.j = Journals(self.root, "Test")
        self.db = self.j.store.db

    def add(self, *entries):
        for r in entries:
            self.j.append(r, r["id"])

    def one(self, sql, params=()):
        return tuple(self.db.execute(sql, params).fetchone())

    def priced(self, i, *, amounts=(1, 2, 3, 4), partial=False):
        req = uid(i + 1000)
        offers = [
            dict(Amount=a, Currency="alch" if k % 2 else "exalted")
            for k, a in enumerate(amounts)
        ]
        self.add(
            copy(i),
            event(
                i + 1,
                i,
                "received",
                itemKey=clipboard_key(RAW),
                name="測試樣本",
                base="綠寶石",
                quantity=1,
                rarity="rare",
                location="",
                advanced=True,
            ),
            event(
                i + 2,
                i,
                "query",
                provider="official",
                attempt=1,
                request={"id": req},
                conditions="閃電傷害 ≥ 10%",
            ),
            event(
                i + 3,
                i,
                "response",
                provider="official",
                attempt=1,
                requestId=req,
                total=42,
                offers=offers,
                partial=partial,
            ),
            event(
                i + 4,
                i,
                "display",
                title="測試樣本",
                price="測試價格",
                provider="同類掛價  ·  進階",
                notice=False,
            ),
        )

    def test_rebuild_and_durable_retry(self):
        self.priced(1)
        self.add(copy(1))
        with self.assertRaisesRegex(ValueError, "collision"):
            self.add(copy(1, RAW.replace("12(", "10(")))
        self.assertEqual(self.one("select count(*),sum(mirrored) from records"), (5, 5))
        self.assertEqual(
            self.one("select item_level,location from snapshots"), (72, None)
        )
        self.assertEqual(
            self.one("select kind,text from modifiers"),
            ("前綴", "增加 12(8-12)% 閃電傷害"),
        )
        self.assertEqual(self.one("select raw_text from copies"), (RAW,))
        self.assertEqual(self.one("select request_id from price_queries"), (uid(1001),))
        self.assertEqual((self.root / FILE).stat().st_mode & 0o777, 0o600)
        # Simulate the two possible interruption windows and a retried transfer.
        with self.db:
            self.j.store.ingest(copy(11))
            self.j.store.ingest(copy(12))
        with (self.root / "items.jsonl").open("ab") as f:
            f.write((json.dumps(copy(11)) + "\n").encode())
            f.write(b'{"incomplete"')
        self.reopen()
        self.add(copy(12))
        self.assertEqual(len(list(records(self.root / "items.jsonl"))), 3)
        self.assertEqual(self.one("select count(*),sum(mirrored) from records"), (7, 7))
        self.assertEqual(len(recent(self.root, 5)), 1)
        self.assertEqual(len(recent(self.root, 5, True)), 3)
        self.j.store.close()
        (self.root / FILE).unlink()
        self.reopen()
        self.assertEqual(self.one("select count(*) from records"), (7,))
        self.assertEqual(self.one("select count(*) from offers"), (4,))
        self.assertEqual(self.one("pragma integrity_check"), ("ok",))
        self.assertEqual(self.db.execute("pragma foreign_key_check").fetchall(), [])
        ro = open_readonly(self.root)
        try:
            with self.assertRaises(sqlite3.OperationalError):
                ro.execute("DELETE FROM records")
        finally:
            ro.close()

    def test_quote_first_copy_later_and_cancelled_precedence(self):
        self.add(
            event(
                2,
                1,
                "received",
                itemKey=clipboard_key(RAW),
                name="測試樣本",
                base="綠寶石",
                quantity=1,
                rarity="rare",
            )
        )
        with self.assertRaisesRegex(ValueError, "fingerprint"):
            self.add(copy(1, CASH))
        self.add(
            copy(1),
            event(3, 1, "cancelled", reason="exit"),
            event(4, 1, "failure", reason="unavailable"),
        )
        self.assertEqual(
            self.one("select outcome,reason from snapshots"), ("cancelled", "exit")
        )
        self.assertEqual(self.one("select count(*) from records"), (4,))
        self.add(copy(11, CASH))
        with self.assertRaisesRegex(ValueError, "fingerprint"):
            self.add(event(12, 11, "received", itemKey=clipboard_key(RAW)))
        with self.assertRaisesRegex(ValueError, "identity"):
            self.add(event(13, 11, "display", source="ocr"))
        self.assertEqual(
            self.one(
                "select estimated_d,value_method from item_prices where name='神聖石'"
            ),
            (13, "denomination"),
        )
        self.assertEqual(self.one("select count(*) from price_cache"), (0,))
        self.db.execute(
            "UPDATE snapshots SET outcome='failed',reason='network' WHERE check_id=?",
            (uid(1),),
        )
        self.db.execute("pragma user_version=1")
        self.db.commit()
        self.reopen()
        self.assertEqual(
            self.one(
                "select outcome,reason from snapshots where check_id=?", (uid(1),)
            ),
            ("cancelled", "exit"),
        )
        self.assertEqual(self.one("pragma user_version"), (2,))
        self.assertEqual(self.one("select count(*) from records"), (5,))

    def test_partial_and_incomplete_conversions(self):
        self.priced(1)
        with self.db:
            self.j.store.rates("Test", timestamp(), {"exalted": 0.01})
        self.assertEqual(
            self.one(
                "select sample_count,converted_count,estimated_d from valued_snapshots"
            ),
            (4, 2, None),
        )
        with self.db:
            self.j.store.rates("Other", timestamp(), {"alch": 0.03})
        self.assertEqual(self.one("select estimated_d from valued_snapshots"), (None,))
        with self.db:
            self.j.store.rates("Test", timestamp(), {"alch": 0.03})
        # [0.01,0.06,0.03,0.12] -> median of converted offers 0.045
        self.assertAlmostEqual(
            self.one("select estimated_d from valued_snapshots")[0], 0.045
        )
        self.priced(11, amounts=(3, 2, 5), partial=True)
        self.assertEqual(
            self.one(
                "select estimated_d from valued_snapshots where check_id=?", (uid(11),)
            ),
            (None,),
        )
        self.priced(21, amounts=(3, 2, 5))
        self.assertAlmostEqual(
            self.one(
                "select estimated_d from valued_snapshots where check_id=?", (uid(21),)
            )[0],
            0.05,
        )
        with self.assertRaises(ValueError), self.db:
            self.j.store.rates("Test", timestamp(), {"exalted": -1})

    def test_cache_lookup_always_uses_the_last_success(self):
        self.priced(1)
        self.add(
            copy(10),
            event(
                11,
                10,
                "display",
                cachedFrom=uid(1),
                title="測試樣本",
                price="cached",
                notice=False,
            ),
            copy(20),
            event(21, 20, "cancelled", reason="superseded"),
            copy(30),
            event(31, 30, "display", title="測試樣本", price="無", notice=True),
        )
        req = dict(
            id=uid(90),
            at=int(time.time()),
            league="Test",
            mode="cache",
            source="clipboard",
            itemKey=clipboard_key(RAW),
            checkId=uid(91),
        )
        settings = {"league": "Test", "priceCache": True}
        result = cached_price(req, settings, self.j)
        self.assertEqual(
            (result["hit"], result["checkId"], result["displayAt"]),
            (True, uid(1), timestamp(5)),
        )
        self.assertNotIn("raw", result)
        self.assertEqual(self.one("select count(*) from snapshots"), (4,))
        self.assertEqual(self.one("select count(*) from price_cache"), (1,))
        for change in (
            dict(source="ocr"),
            dict(checkId=uid(1)),
            dict(itemKey=clipboard_key(RAW.replace("12(", "9("))),
        ):
            self.assertFalse(cached_price({**req, **change}, settings, self.j)["hit"])
        for change in (
            dict(source="relay"),
            dict(league="Other"),
            dict(itemKey="x"),
            dict(url="invalid"),
            dict(at=0),
        ):
            with self.assertRaises(ValueError):
                cached_price({**req, **change}, settings, self.j)
        with self.assertRaises(ValueError):
            cached_price(req, dict(settings, priceCache=False), self.j)
        for delta in (49 * 3600, -240):
            self.assertFalse(
                self.j.store.cached(
                    "Test",
                    "clipboard",
                    req["itemKey"],
                    micros(timestamp(delta)),
                    uid(90),
                )["hit"]
            )
        row = inspect(self.db, "Test", name="閃電傷害")[0]
        self.assertEqual(
            (row["check_id"], row["price_check"], row["times_checked"]),
            (uid(30), uid(1), 4),
        )
        self.assertEqual(inspect(self.db, "Test", name="%' OR 1=1 --"), [])

    def test_slot_count_is_independent_of_lookup_count(self):
        self.priced(1)
        self.priced(11)
        with self.db:
            self.j.store.rates("Test", timestamp(), {"alch": 0.03, "exalted": 0.01})
        self.assertEqual(totals(self.db, "Test"), [])
        position(self.db, "Test", "A", "1,2", uid(1))
        position(self.db, "Test", "A", "1,2", uid(1))
        self.assertEqual(
            self.one("select positions,priced,unpriced from stash_totals"), (1, 1, 0)
        )
        self.assertEqual(self.one("select price_check from stash_values"), (uid(11),))
        position(self.db, "Test", "A", "2,2", uid(11))
        self.assertAlmostEqual(totals(self.db, "Test")[0]["estimated_d"], 0.09)
        self.add(copy(21, CASH))
        with self.assertRaises(ValueError):
            position(self.db, "Test", "A", "2,2", uid(21))
        with self.assertRaises(ValueError):
            position(self.db, "Other", "A", "2,2", uid(21))
        with self.assertRaises(ValueError):
            position(self.db, "Test", "A", " ", uid(21))
        position(self.db, "Test", "A", "2,2", uid(21), replace=True)
        self.assertAlmostEqual(totals(self.db, "Test")[0]["estimated_d"], 13.045)
        position(self.db, "Test", "A", "2,2", None)
        self.assertEqual(len(inspect(self.db, "Test", stash=True)), 1)
        self.add(
            event(
                32,
                31,
                "received",
                source="ocr",
                itemKey="c" * 64,
                name="測試樣本",
                base="綠寶石",
                quantity=1,
                location="vendor",
                visibleStats=["閃電傷害"],
            )
        )
        self.assertEqual(len(inspect(self.db, "Test", source="ocr")), 1)
        with self.assertRaises(ValueError):
            position(self.db, "Test", "A", "3,3", uid(31))

    def test_exchange_trace_uses_full_precision(self):
        self.add(
            copy(1, CASH.replace("神聖石", "混沌石")),
            event(
                2,
                1,
                "response",
                provider="poe.ninja Exchange",
                unitD=0.04123456,
                subtotalD=13 * 0.04123456,
                retrievedAt=timestamp(1),
                rates={"chaos": 0.04123456},
                ratesAt=timestamp(1),
            ),
            event(
                3,
                1,
                "display",
                title="混沌石",
                price="≈ 0.54 D",
                provider="通貨交易所 · 剪貼簿",
                notice=False,
            ),
        )
        self.assertEqual(
            self.one("select quantity,estimated_d,conversion_at from valued_snapshots"),
            (13, 13 * 0.04123456, timestamp(1)),
        )
        self.assertEqual(
            self.one("select currency,unit_d from latest_rates"), ("chaos", 0.04123456)
        )

    def test_jewel_stats_require_matching_group(self):
        req = dict(
            id=uid(1),
            at=int(time.time()),
            league="Test",
            rarity="rare",
            base="Emerald",
            unidentified=False,
            corrupted=False,
            filters=[{"key": "j2231156303", "min": 10}],
        )
        opts = dict(
            league="Test",
            known={"Emerald", "Ornate Plate"},
            jewel_bases={"Emerald"},
            jewel_ids={"j2231156303": "explicit.stat_2231156303"},
        )
        self.assertEqual(
            build(req, **opts)["query"]["stats"][0]["filters"][0]["id"],
            "explicit.stat_2231156303",
        )
        for change in (
            dict(base="Ornate Plate"),
            dict(rarity="normal"),
            dict(unidentified=True),
            dict(filters=[{"key": "j1", "min": 2}]),
        ):
            with self.assertRaises(ValueError):
                build(dict(req, **change), **opts)
