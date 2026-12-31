"""Regression tests with synthetic, private, per-test ledgers."""

import datetime as dt
import json
from pathlib import Path
import sqlite3
import tempfile
import time
import unittest

from history import Journals, recent, recent_quotes, records
from ledger import FILE, SCHEMA, Ledger, clipboard_key, micros, open_readonly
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

    def test_double_tap_is_distinct_from_timeout_and_historical_f7(self):
        self.add(
            event(1, 10, "ocrRequested", source="ocr", trigger="F8-double"),
            event(2, 20, "copyTimeout", source="ocr", ocr=True),
            event(3, 30, "ocrRequested", source="ocr", trigger="F7"),
        )
        for check, expected in ((10, "F8-double"), (20, "timeout"), (30, "F7")):
            self.assertEqual(
                self.one(
                    "SELECT trigger FROM snapshots WHERE check_id=?", (uid(check),)
                ),
                (expected,),
            )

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

    def test_memory_history_isolated_from_copies_ocr_and_misses(self):
        key = "b" * 64
        self.add(
            event(1, 10, "memoryRequested", "memory", trigger="F8-single"),
            event(
                2,
                10,
                "received",
                "memory",
                name="測試樣本",
                base="綠寶石",
                rarity="rare",
                location="stash",
                itemKey=key,
                visibleStats=["增加12%閃電傷害"],
                advanced=False,
                quantity=1,
            ),
            event(
                3,
                10,
                "display",
                "memory",
                title="測試樣本",
                price="2 C",
                provider="official",
                notice=False,
            ),
            event(4, 20, "memoryRequested", "memory", trigger="F8-single"),
            event(5, 20, "memoryMiss", "memory", reason="EMPTY_CELL"),
            event(6, 20, "display", "memory", title="空格", notice=True),
            event(
                7,
                30,
                "received",
                "memory",
                name="覲見國王",
                rarity="quest",
                itemKey="a" * 64,
                location="inventory",
                quantity=1,
            ),
            event(
                8,
                30,
                "display",
                "memory",
                title="覲見國王",
                price="任務物品",
                notice=True,
            ),
        )
        self.reopen()
        self.assertEqual(
            self.one("SELECT kind,text FROM modifiers"), ("memory", "增加12%閃電傷害")
        )
        self.assertEqual(self.one("SELECT count(*) FROM copies"), (0,))
        self.assertEqual(
            self.one(
                "SELECT trigger,outcome,reason FROM snapshots WHERE check_id=?",
                (uid(20),),
            ),
            ("F8-single", "memory_miss", "EMPTY_CELL"),
        )
        self.assertEqual(len(inspect(self.db, "Test", name="閃電傷害")), 1)
        self.assertEqual(inspect(self.db, "Test", source="ocr"), [])
        self.assertEqual(recent(self.root, 5), [])
        self.assertEqual([x["source"] for x in recent_quotes(self.root, 5)], ["memory"])
        position(self.db, "Test", "Sample", "1", uid(10))
        with self.assertRaises(ValueError):
            position(self.db, "Test", "Sample", "2", uid(30))
        req = dict(
            id=uid(40),
            at=int(time.time()),
            league="Test",
            mode="cache",
            source="memory",
            itemKey=key,
            checkId=uid(41),
        )
        settings = dict(league="Test", priceCache=True)
        self.assertTrue(cached_price(req, settings, self.j)["hit"])
        for change in (
            dict(source="clipboard"),
            dict(source="ocr"),
            dict(itemKey="a" * 64),
        ):
            self.assertFalse(cached_price({**req, **change}, settings, self.j)["hit"])
        for bad in (
            dict(copy(42), source="memory"),
            event(43, 50, "memoryMiss", "ocr"),
            event(44, 51, "ocrRequested", "memory"),
        ):
            with self.assertRaises(ValueError):
                self.add(bad)

    def test_v5_rebuild_preserves_children_and_rolls_back_on_broken_link(self):
        # Exercise the actual old CHECK, not just the old version number.
        schema = (
            SCHEMA.read_text()
            .replace(",'memory'", "")
            .replace("user_version=6", "user_version=5")
        )
        with tempfile.TemporaryDirectory() as work:
            root = Path(work)
            db = sqlite3.connect(root / FILE)
            db.executescript(schema)
            with db:
                db.execute(
                    "INSERT INTO snapshots(check_id,league,source,observed_at,observed_us) "
                    "VALUES('abc','Test','clipboard','old',1)"
                )
                db.execute("INSERT INTO copies VALUES('abc','old','exact copy')")
                db.execute(
                    "INSERT INTO stash_slots VALUES('Test','Tab','1','abc','old')"
                )
                db.execute(
                    "INSERT INTO modifiers VALUES('missing',0,'explicit','stat')"
                )
            with self.assertRaisesRegex(ValueError, "foreign key mismatch"):
                Ledger(root)
            self.assertEqual(db.execute("PRAGMA user_version").fetchone()[0], 5)
            self.assertEqual(
                db.execute("SELECT raw_text FROM copies").fetchone()[0], "exact copy"
            )
            with self.assertRaises(sqlite3.IntegrityError), db:
                db.execute("UPDATE snapshots SET source='memory'")
            with db:
                db.execute("DELETE FROM modifiers WHERE check_id='missing'")
            db.close()
            app = Ledger(root)
            try:
                self.assertEqual(app.db.execute("PRAGMA foreign_keys").fetchone()[0], 1)
                self.assertEqual(app.db.execute("PRAGMA user_version").fetchone()[0], 6)
                self.assertFalse(app.db.execute("PRAGMA foreign_key_check").fetchall())
                self.assertEqual(
                    app.db.execute(
                        "SELECT raw_text FROM copies JOIN stash_slots USING(check_id) "
                        "JOIN snapshots USING(check_id)"
                    ).fetchone()[0],
                    "exact copy",
                )
                with app.db:
                    app.db.execute("UPDATE snapshots SET source='memory'")
            finally:
                app.close()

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
        self.assertEqual(self.one("pragma user_version"), (6,))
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

    def smart_reply(self, i, **changes):
        args = dict(
            provider="official",
            smart=True,
            planId=uid(90),
            attempt=i - 1,
            requestId=uid(i + 100),
            partial=False,
            total=45,
            comparable=5,
            sampledAt=int(START.timestamp()),
            reused=True,
            rates={"exalted": 0.01},
            ratesAt=timestamp(-10),
            offers=[dict(Amount=n, Currency="exalted") for n in (5, 1, 3, 2, 4)],
        )
        return event(i, 1, "response", **dict(args, **changes))

    def smart_display(self, **changes):
        args = dict(
            provider="智能比價 · 進階",
            smart=True,
            title="測試",
            price="2–4 E",
            planId=uid(90),
            selectedRequestId=uid(102),
        )
        return event(6, 1, "display", **dict(args, **changes))

    def spread_reply(self, i, **changes):
        offers = [dict(Amount=n, Currency="divine") for n in range(1, 11)]
        for j, k in (
            (0, "better"),
            (1, "better"),
            (2, "repeat"),
            (3, "otherDomain"),
            (6, "extra"),
        ):
            offers[j][k] = True
        return self.smart_reply(
            i,
            **dict(
                dict(
                    strategy="buyer-v2",
                    offers=offers,
                    comparable=7,
                    window=45,
                    ranks=[1, 2, 7, 13, 18, 24, 29, 34, 40, 45],
                    projection=dict(uncapped=[3.5, 6, 8.5], ceilingD=2),
                ),
                **changes,
            ),
        )

    def test_weighted_cache_never_reuses_pre_v3_price(self):
        from appraisal import STRATEGY

        self.add(
            copy(1),
            self.smart_display(provider="詞綴比價   ·   進階", price="≤ 179.81 E"),
            self.spread_reply(2, strategy="affix-weights-v2"),
        )

        def cached():
            return self.j.store.cached(
                "Test", "clipboard", clipboard_key(RAW), micros(timestamp(10)), uid(10)
            )

        self.assertFalse(cached()["hit"])
        self.assertEqual(self.one("select price from snapshots"), ("≤ 179.81 E",))
        self.assertEqual(self.one("select count(*) from offers"), (10,))
        self.assertEqual(self.one("select median_d from reviewed_rounds"), (2,))
        another = self.spread_reply(3, strategy=STRATEGY, requestId=uid(103))
        display = self.smart_display(
            provider="詞綴比價   ·   進階",
            price="10 C  (1 筆)\n≈ 5–11 D  (7 筆)",
            selectedRequestId=uid(103),
        )
        display.update(id=uid(7), at=timestamp(7))
        self.add(another, display)
        self.assertEqual(cached()["price"], display["details"]["price"])
        self.assertEqual(self.one("select estimated_d from valued_snapshots"), (6,))

    def test_native_caps_verified_from_three_sellers_and_five_comparables(self):
        from appraisal import STRATEGY

        def sample(i, chaos, divine):
            offers = [
                dict(Amount=x, Currency=code, better=True)
                for code, amounts in (("chaos", chaos), ("divine", divine))
                for x in amounts
            ]
            self.add(
                self.spread_reply(
                    i,
                    strategy=STRATEGY,
                    rates={"chaos": 0.05},
                    comparable=len(offers),
                    total=len(offers),
                    ranks=list(range(1, len(offers) + 1)),
                    window=len(offers),
                    offers=offers,
                    projection=dict(uncapped=[0.01, 0.01, 0.01], ceilingD=0.01),
                )
            )
            return self.one(
                "select median_d,high_d from reviewed_rounds where response_id=?",
                (uid(i),),
            )

        self.add(copy(1))
        # Two cheap C asks cannot cap the seven D offers at 0.75 D.
        self.assertEqual(sample(2, [10, 15], [3, 5, 5, 7, 9, 13, 15]), (5, 5))
        # Three marks in a four-row currency group still do not create a cap.
        self.assertEqual(sample(3, [1, 1, 1, 4], [5, 5, 5, 5, 5, 5]), (5, 5))
        # Six C asks have enough evidence to cap only the C contribution.
        median, high = sample(4, [2, 2, 7, 12, 15, 17], [1, 1, 1, 1])
        self.assertAlmostEqual(median, 0.35)
        self.assertEqual(high, 1)

    def test_spread_caps_from_offers_and_preserves_original_rows(self):
        self.add(copy(1), self.smart_display(price="≤ 2 D"), self.spread_reply(2))
        self.assertEqual(
            self.one(
                "select comparable,converted,low_d,median_d,high_d from reviewed_rounds"
            ),
            (7, 7, 2, 2, 2),
        )
        self.assertEqual(
            self.one("select estimated_d,value_method from valued_snapshots"),
            (2, "official_comparison_ceiling"),
        )
        self.assertEqual(
            [
                r[0]
                for r in self.db.execute("select amount from offers order by position")
            ],
            list(range(1, 11)),
        )
        self.reopen()
        self.assertEqual(self.one("select estimated_d from valued_snapshots"), (2,))

    def test_same_tier_waystone_keeps_offers_without_a_value_or_price_cache(self):
        for i, early in ((1, False), (21, True)):
            ref = uid(i + 100)
            display = event(
                i + 3,
                i,
                "display",
                "memory",
                notice=True,
                tierReferenceId=ref,
                title="換界石",
                price="1 E",
                provider="換界石同階參考",
            )
            reply = event(
                i + 2,
                i,
                "response",
                "memory",
                provider="official",
                requestId=ref,
                offers=[dict(Amount=1, Currency="exalted")] * 5,
                total=10,
                partial=False,
                referenceOnly=True,
                unitD=1,
                subtotalD=1,
            )
            self.add(
                event(
                    i,
                    i,
                    "received",
                    "memory",
                    rarity="rare",
                    name="測試",
                    base="換界石（階級 15）",
                    quantity=1,
                    itemKey="b" * 64,
                ),
                event(
                    i + 1,
                    i,
                    "query",
                    "memory",
                    provider="official",
                    attempt=1,
                    referenceOnly=True,
                    request={"id": ref},
                    conditions="同階參考",
                ),
                *((display, reply) if early else (reply, display)),
            )
        self.reopen()
        self.assertEqual(
            self.one(
                "SELECT count(*), count(response_id), count(estimated_d) FROM valued_snapshots WHERE outcome='reference'"
            ),
            (2, 0, 0),
        )
        self.assertEqual(self.one("SELECT count(*) FROM price_cache"), (0,))
        self.assertEqual(self.one("SELECT count(*) FROM offers"), (10,))
        self.assertEqual(
            self.one("SELECT count(unit_d),count(subtotal_d) FROM responses"), (0, 0)
        )

    def test_automatic_reference_visible_in_history_never_valued_or_cached(self):
        from appraisal import STRATEGY

        display = self.smart_display(
            provider="詞綴比價",
            strategy=STRATEGY,
            notice=True,
            comparisonOnlyRequestId=uid(102),
            price="物等參考  ·  1 E",
        )
        del display["details"]["selectedRequestId"]
        self.add(
            copy(1),
            display,
            self.spread_reply(
                2,
                strategy=STRATEGY,
                projection={"role": "reference"},
                comparisonOnly=True,
                busyRetry=True,
            ),
        )
        self.reopen()
        self.assertEqual(
            self.one(
                "select outcome,price,estimated_d,response_id from valued_snapshots"
            ),
            ("reference", "物等參考  ·  1 E", None, None),
        )
        self.assertEqual(
            self.one("select comparable,median_d from reviewed_rounds"), (7, None)
        )
        self.assertEqual(self.one("select count(*) from price_cache"), (0,))
        self.assertEqual(self.one("select count(*) from offers"), (10,))
        self.assertEqual(len(recent_quotes(self.root, 1)), 1)
        self.assertFalse(
            self.j.store.cached(
                "Test", "clipboard", clipboard_key(RAW), micros(timestamp(10)), uid(10)
            )["hit"]
        )

    def test_special_source_in_later_round_blocks_old_display_and_cache(self):
        from appraisal import STRATEGY

        # Even an out-of-order display incorrectly linked to an earlier
        # ordinary round cannot survive evidence from the same plan.
        self.add(
            copy(1),
            self.spread_reply(2, strategy=STRATEGY),
            self.smart_display(provider="詞綴比價", strategy=STRATEGY),
        )
        self.assertIsNotNone(self.one("SELECT estimated_d FROM valued_snapshots")[0])
        self.add(self.spread_reply(3, strategy=STRATEGY, projection=dict(special="fr")))
        self.reopen()
        self.assertEqual(
            self.one("SELECT estimated_d,response_id FROM valued_snapshots"),
            (None, None),
        )
        self.assertEqual(self.one("SELECT count(*) FROM price_cache"), (0,))
        self.assertEqual(
            self.one("SELECT count(*),count(median_d) FROM reviewed_rounds"), (2, 1)
        )

    def test_untagged_rune_collision_survives_late_display(self):
        from appraisal import STRATEGY

        self.add(
            copy(1),
            self.spread_reply(2, strategy=STRATEGY, projection=dict(possibleRune=True)),
            self.smart_display(provider="詞綴比價", strategy=STRATEGY),
        )
        self.reopen()
        self.assertEqual(
            self.one("SELECT outcome,estimated_d,response_id FROM valued_snapshots"),
            ("reference", None, None),
        )
        self.assertEqual(self.one("SELECT count(*) FROM price_cache"), (0,))
        self.assertEqual(self.one("SELECT median_d FROM reviewed_rounds"), (None,))

    def test_secondary_proof_cannot_be_linked_as_a_regular_quote(self):
        from appraisal import STRATEGY

        self.add(
            copy(1),
            self.smart_display(provider="詞綴比價", strategy=STRATEGY),
            self.spread_reply(2, strategy=STRATEGY, projection=dict(basis="secondary")),
        )
        self.assertEqual(
            self.one("SELECT estimated_d,response_id FROM valued_snapshots"),
            (None, None),
        )
        self.assertEqual(self.one("SELECT count(*) FROM price_cache"), (0,))
        self.assertEqual(self.one("SELECT median_d FROM reviewed_rounds"), (None,))

    def test_spread_partial_rate_missing_reference_and_invalid_order(self):
        self.add(
            copy(1),
            self.smart_display(),
            self.spread_reply(2, projection=dict(role="reference")),
        )
        self.assertIsNone(self.one("select estimated_d from valued_snapshots")[0])
        self.add(self.spread_reply(3, partial=True))
        missing = self.spread_reply(4)
        missing["details"]["offers"][9]["Currency"] = "unknown"
        self.add(missing)
        self.assertEqual(
            self.one("select count(*) from reviewed_rounds where median_d is null"),
            (2,),
        )
        with self.assertRaises(ValueError):
            self.add(self.spread_reply(5, ranks=[1] * 10))
        self.assertEqual(self.one("select count(*) from offers"), (30,))

    def test_v4_upgrade_preserves_prices_then_accepts_ten(self):
        self.add(copy(1), self.smart_reply(2), self.smart_display())
        before = self.one("select * from reviewed_rounds")
        self.db.execute("PRAGMA user_version=4")
        self.db.commit()
        self.reopen()
        self.assertEqual(self.one("pragma user_version"), (6,))
        self.assertEqual(self.one("select * from reviewed_rounds"), before)
        self.add(self.spread_reply(3))
        self.assertEqual(self.one("select max(comparable) from reviewed_rounds"), (7,))
        self.assertEqual(self.db.execute("PRAGMA foreign_key_check").fetchall(), [])

    def test_reviewed_round_evidence_and_original_rate_survive_reordering(self):
        self.add(copy(1), self.smart_display(), self.smart_reply(3))
        self.assertIsNone(self.one("select response_id from snapshots")[0])
        self.assertEqual(
            self.j.store.cached(
                "Test", "clipboard", clipboard_key(RAW), micros(timestamp(10)), uid(10)
            ),
            {"hit": False},
        )
        self.add(self.smart_reply(2), self.smart_reply(4, partial=True))
        with self.db:
            self.j.store.rates("Test", timestamp(12), {"exalted": 0.9})
        self.assertEqual(
            self.one(
                "select response_id,estimated_d,conversion_at from valued_snapshots"
            ),
            (uid(2), 0.03, timestamp(-10)),
        )
        self.assertEqual(
            self.one(
                "select low_d,high_d,comparable from reviewed_rounds where response_id=?",
                (uid(2),),
            ),
            (0.02, 0.04, 5),
        )
        self.assertEqual(
            self.one(
                "select group_concat(amount) from (select amount from offers where response_id=? order by position)",
                (uid(2),),
            ),
            ("5.0,1.0,3.0,2.0,4.0",),
        )
        hit = self.j.store.cached(
            "Test", "clipboard", clipboard_key(RAW), micros(timestamp(10)), uid(10)
        )
        self.assertEqual(micros(hit["displayAt"]), int(START.timestamp()) * 1_000_000)
        self.assertFalse(
            self.j.store.cached(
                "Test",
                "clipboard",
                clipboard_key(RAW),
                micros(timestamp(48 * 3600 + 1)),
                uid(10),
            )["hit"]
        )

    def test_no_estimate_for_extras_missing_rates_or_mismatched_selection(self):
        reply = self.smart_reply(2, comparable=4)
        reply["details"]["offers"][2]["Extra"] = True
        self.add(copy(1), reply, self.smart_display())
        self.assertEqual(
            self.one("select response_id,estimated_d from valued_snapshots"),
            (uid(2), None),
        )
        self.add(self.smart_reply(3, rates={}))
        with self.db:
            self.j.store.rates("Test", timestamp(5), {"exalted": 0.2})
        self.assertEqual(
            self.one(
                "select median_d from sample_values where response_id=?", (uid(3),)
            ),
            (None,),
        )
        other = self.smart_display(planId=uid(91))
        other.update(id=uid(7), at=timestamp(7))
        self.add(other)
        self.assertIsNone(self.one("select response_id from snapshots")[0])

    def test_v3_upgrade_does_not_change_manual_evidence(self):
        self.priced(1)
        before = list(
            map(tuple, self.db.execute("select * from records order by event_id"))
        )
        self.db.executescript(
            "DROP VIEW sample_values; DROP TABLE reviewed_rounds; PRAGMA user_version=3;"
        )
        self.reopen()
        self.assertEqual(self.one("pragma user_version"), (6,))
        self.assertEqual(self.one("select count(*) from reviewed_rounds"), (0,))
        self.assertEqual(
            list(
                map(tuple, self.db.execute("select * from records order by event_id"))
            ),
            before,
        )
        self.assertEqual(self.one("select sample_count from valued_snapshots"), (4,))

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

    def test_way_reference_never_becomes_value_or_displaces_an_exchange(self):
        for i, provider, reference in (
            (1, "POE2WAY 參考", True),
            (11, "poe.ninja 交易所", True),
            (21, "通貨交易所", False),
        ):
            self.add(
                copy(i, CASH),
                event(
                    i + 1,
                    i,
                    "display",
                    title="樣本",
                    provider=provider,
                    price="13 D",
                    notice=reference,
                    wayRequestId=uid(i + 100),
                    wayReference=reference,
                ),
                event(
                    i + 2,
                    i,
                    "response",
                    provider="poe.ninja Exchange",
                    unitD=1,
                    subtotalD=13,
                    retrievedAt=timestamp(i),
                ),
                event(
                    i + 3,
                    i,
                    "response",
                    provider="POE2WAY",
                    requestId=uid(i + 100),
                    way={"rows": [{"ex": 300}]},
                    unitD=88,
                    subtotalD=999,
                    offers=[dict(currency="divine", amount=999)],
                    rates={"exalted": 0.7},
                    ratesAt=timestamp(i),
                ),
            )
            row = self.one(
                "select outcome,estimated_d from valued_snapshots where check_id=?",
                (uid(i),),
            )
            self.assertEqual(row, ("reference", None) if reference else ("priced", 13))
        self.assertEqual(self.one("select count(*) from latest_rates"), (0,))
        self.assertEqual(self.one("select count(*) from offers"), (0,))
        self.assertEqual(
            self.one("select count(unit_d) from responses where provider='POE2WAY'"),
            (0,),
        )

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
