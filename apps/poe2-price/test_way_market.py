"""Offline POE2WAY contracts. No browser, game, SFTP host or trade account."""

from concurrent.futures import ThreadPoolExecutor
from contextlib import closing
from copy import deepcopy
from datetime import datetime, timezone
import gzip
import io
import json
from pathlib import Path
import sqlite3
import tempfile
import threading
import time
import unittest
from unittest.mock import Mock, patch
from urllib.error import HTTPError
from urllib.parse import parse_qs, urlsplit

from way_market import ReferenceMarket, ReferenceWorker, level_band
from way_source import (
    MarketData,
    RateLimited,
    WayError,
    exchange_doc,
    market_url,
    read_public,
)

LEAGUE = "Test & Test"
BASE = "Test Armour"
KEY = "Test Name::" + BASE
A = "explicit.stat_1062208444"
B = "explicit.stat_774059442"
C = "implicit.stat_1234"
LABELS = {
    A: {"en": "#% increased Armour"},
    B: {"en": "+# to maximum Runic Ward"},
    C: {"en": "+# to maximum Life"},
}


def roll(template="增加#%護甲值", value=232, low=200, high=300, kind="explicit"):
    return dict(kind=kind, template=template, value=value, min=low, max=high)


def quote(ex, count=24, *conds):
    day = datetime.now(timezone.utc).date().isoformat()
    return dict(
        priceFrom=day,
        latestDay=day,
        priceListings=count,
        medianEx=ex,
        p25Ex=ex * 0.8,
        p75Ex=ex * 1.2,
        conditions=list(conds),
    )


def table(days, *items):
    return dict(
        league=LEAGUE,
        windowDays=days,
        exPerDiv=300,
        asOfDay=datetime.now(timezone.utc).date().isoformat(),
        items=list(items),
    )


def public_exchange():
    hour = int(time.time()) // 3600 * 3600 - 3600
    return dict(
        league=LEAGUE,
        lastHour=datetime.fromtimestamp(hour, timezone.utc).isoformat(),
        exPerDiv=300,
        items=[
            dict(nameEn="Divine Orb", category="currency", priceEx=300, volume24h=8000),
            dict(nameEn="Exalted Orb", category="currency", priceEx=1, volume24h=11000),
            dict(nameEn="Test Support", category="gems", priceEx=0.125, volume24h=60),
        ],
    )


def page(doc, *, ref="$4:props:league", active=True):
    selected = dict(name=doc["league"], lastSeen=doc["lastHour"], active=active)
    data = "4:" + json.dumps(
        {"league": selected, "initial": dict(doc, league=ref)}, separators=(",", ":")
    )
    return "<script>self.__next_f.push(" + json.dumps([1, data]) + ")</script>"


def request(kind="unique", base=BASE, **extra):
    params = dict(
        mode="poe2way",
        at=int(time.time()),
        id="a" * 32,
        league=LEAGUE,
        kind=kind,
        base=base,
    )
    if kind == "unique":
        params.update(
            name="Test Name",
            variant="standard",
            rolls=[
                roll(),
                roll("#最大符文保護", 52, 50, 100),
                roll("#最大生命", 81, 75, 90, "implicit"),
            ],
        )
    if kind == "base":
        params.update(variant="normal", level=80, sockets=0)
    return dict(params, **extra)


class PublicSnapshots(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        (self.root / "appraisal.json").write_text(
            json.dumps(
                {
                    "modifiers": {
                        "增加#%護甲值": {
                            "stat": "explicit.stat_999",
                            "local": A,
                            "ref": "#% increased Armour",
                        },
                        "#最大生命": {
                            "stat": "explicit.stat_1234",
                            "local": "",
                            "ref": "+# to maximum Life",
                        },
                    }
                }
            )
        )
        self.options = [
            quote(600, 40, [A, 200, 249], [B, 50, 74]),
            quote(1200, 12, [B, 50, 74], [C, 75, 85]),
            quote(400, 80, [A, 250, 300], [B, 50, 74]),
            quote(5600, 4, [A, 200, 249], [C, 75, 85]),
            quote(3000, 110, [B, 50, 74]),
        ]
        self.urls = []
        self.fetcher = self.documents
        self.store = MarketData(self.root, LEAGUE, self.fetch)
        self.market = ReferenceMarket(
            self.root,
            LEAGUE,
            [dict(EN=BASE, Group="armour")],
            [
                dict(Rarity=k, NameEN=n, BaseEN=b)
                for k, n, b in [
                    ("unique", "Test Name", BASE),
                    ("gem", "", "Test Support"),
                    ("currency", "", "Exalted Orb"),
                    ("currency", "", "Djinn Barya"),
                    ("currency", "", "Foo Wombgift"),
                ]
            ],
            market=self.store,
        )
        speed = patch("way_source.STEP", 0)
        speed.start()
        self.addCleanup(speed.stop)

    def fetch(self, url, stop, deadline):
        self.urls.append(url)
        return self.fetcher(parse_qs(urlsplit(url).query))

    def documents(self, params):
        if not params.get("kind"):
            return public_exchange()
        if "optionsFor" in params:
            return dict(
                uniqueKey=KEY, optionLabels=deepcopy(LABELS), options=self.options
            )
        if "baseKind" in params:
            variant = params["baseKind"][0]
            row = quote(2)
            if variant == "exceptional_normal":
                row.update(
                    qualities=[
                        dict(quote(35), minQuality=24),
                        dict(quote(210), minQuality=27),
                    ],
                    variants=[dict(quote(140), sockets=2, maxQuality=20)],
                )
            return table(14, dict(nameEn=BASE, baseKind=variant, bands={"80": row}))
        return table(
            7,
            dict(
                quote(240),
                uniqueKey=KEY,
                nameEn="Test Name",
                baseEn=BASE,
                variant=params["variant"][0],
                optionCount=len(self.options),
                optionLabels=LABELS,
            ),
        )

    def lookup(self, q=None):
        return self.market.reference(
            q or request(), threading.Event(), time.monotonic() + 3
        )

    def test_only_public_selection_leaves_mac_and_restart_reuses_sqlite(self):
        first = self.lookup()
        self.assertEqual([r["ex"] for r in first["rows"]], [240, 600, 1200])
        self.assertEqual([c["index"] for c in first["rows"][2]["conditions"]], [1, 2])
        self.assertFalse(first["cached"])
        self.assertEqual(first["groups"], "MATCH")
        self.assertEqual(len(self.urls), 2)
        main, group = [urlsplit(url) for url in self.urls]
        self.assertEqual(main.hostname, "www.poe2way.com")
        self.assertEqual(main.path, "/api/market/item-values")
        expected = dict(
            kind=["uniques"],
            variant=["standard"],
            league=[LEAGUE],
            days=["7"],
            minListings=["3"],
        )
        self.assertEqual(parse_qs(main.query), dict(expected, options=["0"]))
        self.assertEqual(parse_qs(group.query), dict(expected, optionsFor=[KEY]))
        self.market.market = MarketData(
            self.root, LEAGUE, fetch=Mock(side_effect=AssertionError("network"))
        )
        cached = self.lookup()
        self.assertTrue(cached["cached"] and cached["groupsCached"])
        self.assertEqual(first["rows"], cached["rows"])
        self.assertEqual(first["fetched"], cached["fetched"])
        self.assertEqual(self.store.path.stat().st_mode & 0o777, 0o600)

    def test_brackets_stay_separate(self):
        self.assertEqual(
            [level_band(i) for i in (1, 74, 75, 79, 80, 81, 82, 83, 100)],
            ["<75", "<75", "75-79", "75-79", "80", "81", "82", "83+", "83+"],
        )
        for v, s, n in [
            ("normal", 0, 2),
            ("socket", 2, 140),
            ("q24", 0, 35),
            ("q27", 0, 210),
        ]:
            r = self.lookup(request("base", variant=v, sockets=s))
            self.assertEqual((r["band"], r["rows"][0]["ex"]), ("80", n))
        self.assertEqual(len(self.urls), 2)
        for req in [
            request("base", level=79),
            request("base", variant="socket", sockets=1),
        ]:
            with self.assertRaisesRegex(WayError, "NO_MATCH"):
                self.lookup(req)
        self.assertEqual(len(self.urls), 2)

    def test_disallow_unknown_and_private_input_before_io(self):
        for req in [
            request(base="note"),
            request(league="Test"),
            request(raw="private"),
            request(at=int(time.time()) - 20),
            request(id="../read"),
            request(variant="normal"),
            request(rolls=[roll()] * 33),
            request(rolls=[roll("private#")]),
            request(rolls=[roll(value=450)]),
            request(rolls=[roll(value=float("nan"))]),
            request(rolls=[roll(kind="enchant")]),
            request("base", level=True),
            request("base", variant="socket", sockets=0),
            request("base", variant="rare"),
            request("exchange", "Djinn Barya"),
            request("exchange", "Foo Wombgift"),
            request("lineage", "Exalted Orb"),
        ]:
            with self.subTest(req=req):
                with self.assertRaisesRegex(WayError, "REQUEST"):
                    self.lookup(req)
        self.assertEqual(self.urls, [])

    def test_overlapping_groups_duplicates_thin_and_unranged(self):
        self.options.extend(
            [
                quote(200, 21, [B, 50, 52], [A, 231, 245]),
                quote(500, 10, [A, 220, 245], [A, 230, 245]),
            ]
        )
        self.assertEqual([r["ex"] for r in self.lookup()["rows"]], [240, 1200])
        self.assertEqual(self.lookup(request(rolls=[]))["groups"], "NO_ROLLS")
        rolls = request()["rolls"]
        self.assertEqual(
            self.lookup(request(rolls=rolls + [rolls[1]]))["groups"], "NO_GROUP"
        )
        only_implicit = self.lookup(request(rolls=[roll(kind="implicit")]))
        self.assertEqual(only_implicit["groups"], "NO_GROUP")
        self.assertEqual(len(self.urls), 2)

    def test_variant_and_market_identity_isolation(self):
        self.lookup(request(rolls=[]))
        self.lookup(request(rolls=[], variant="corrupted"))
        self.assertEqual(len(self.urls), 2)
        self.assertIn("variant=corrupted", self.urls[-1])
        with closing(sqlite3.connect(self.store.path)) as db, db:
            db.execute("UPDATE public_quotes SET fetched=fetched-10805")
        self.fetcher = lambda args: dict(self.documents(args), league="Other")
        with self.assertRaisesRegex(WayError, "DATA"):
            self.lookup(request(rolls=[]))
        self.assertEqual(len(self.urls), 3)

    def test_expired_hour_and_exhausted_listing_window(self):
        old = public_exchange()
        old["lastHour"] = "2020-01-01T00:00:00Z"
        self.fetcher = lambda args: old
        with self.assertRaisesRegex(WayError, "STALE"):
            self.lookup(request("exchange", "Exalted Orb"))
        self.fetcher = lambda args: table(
            7, dict(self.documents(args)["items"][0], priceFrom="2020-01-01")
        )
        with self.assertRaisesRegex(WayError, "STALE"):
            self.lookup()

    def test_server_rendered_market_is_json_only(self):
        doc = public_exchange()
        rendered = page(doc)
        self.assertEqual(exchange_doc(rendered), doc)
        for html in [
            "",
            rendered + rendered,
            page(doc, active=False),
            page(doc, ref="$3:props:league"),
            page(dict(doc, exPerDiv=1)),
            rendered.replace("self.__next_f.push(", "fetch(").replace(
                "priceEx", "wrong"
            ),
        ]:
            with self.assertRaises((KeyError, ValueError, WayError)):
                exchange_doc(html)
        coin = self.lookup(request("exchange", "Exalted Orb"))
        self.assertEqual(coin["rows"], [{"ex": 1}])
        gem = self.lookup(request("lineage", "Test Support"))
        self.assertEqual(gem["rows"], [{"ex": 0.125}])
        self.assertEqual(coin["hour"], int(time.time()) // 3600 * 3600)
        self.assertEqual(len(self.urls), 1)
        self.assertEqual(urlsplit(self.urls[0]).path, "/market/browse")

    def test_duplicate_exchange_ambiguity_not_fallback_to_another_item(self):
        doc = public_exchange()
        doc["items"].append(doc["items"][-1])
        self.fetcher = lambda _: doc
        with self.assertRaisesRegex(WayError, "AMBIGUOUS"):
            self.lookup(request("lineage", "Test Support"))

    def test_429_stops_new_reads_but_keeps_valid_table(self):
        def throttle(params):
            if params.get("optionsFor"):
                raise RateLimited(120)
            return self.documents(params)

        self.fetcher = throttle
        actual = self.lookup()
        self.assertEqual(actual["groups"], "LIMIT")
        self.assertEqual(len(actual["rows"]), 1)
        self.assertEqual(self.lookup()["groups"], "LIMIT")
        with self.assertRaisesRegex(WayError, "LIMIT"):
            self.lookup(request("base"))
        self.assertEqual(len(self.urls), 2)
        self.assertTrue(self.lookup(request(rolls=[]))["cached"])

    def test_bounded_public_http(self):
        url = market_url(LEAGUE, "uniques", "standard")
        stop = threading.Event()

        def get():
            return read_public(url, stop, time.monotonic() + 3)

        with patch("way_source.urllib.request.build_opener") as opener:
            client = opener.return_value
            data = gzip.compress(b'{"league":"Test"}')
            reply = client.open.return_value.__enter__.return_value
            reply.status = 200
            reply.headers.get_content_type.return_value = "application/json"
            reply.headers.get.return_value = "gzip"
            reply.read.side_effect = io.BytesIO(data).read
            self.assertEqual(get(), {"league": "Test"})
            self.assertFalse(client.open.call_args.args[0].has_header("Cookie"))
            reply.read.side_effect = io.BytesIO(gzip.compress(b"a" * 2048)).read
            with (
                patch("way_source.MAX_BYTES", 100),
                self.assertRaisesRegex(WayError, "DATA"),
            ):
                get()
            with self.assertRaisesRegex(WayError, "DATA"):
                read_public("https://other.invalid/", stop, time.monotonic() + 3)
            for status, code in [(302, "HTTP"), (429, "LIMIT"), (503, "HTTP")]:
                client.open.side_effect = HTTPError(
                    url, status, "test", {"Retry-After": "120"}, io.BytesIO()
                )
                with self.assertRaisesRegex(WayError, code):
                    get()
            stop.set()
            with self.assertRaisesRegex(WayError, "CANCELLED"):
                get()

    def test_one_worker_no_late_delivery_or_retry(self):
        channel = Mock()
        q = request()
        channel.read.return_value = q
        entered = threading.Event()

        def wait_for_cancellation(url, stop, deadline):
            entered.set()
            if not stop.wait(2):
                raise AssertionError("worker was not cancelled")
            raise WayError("CANCELLED")

        self.store.fetch = wait_for_cancellation
        with ThreadPoolExecutor(1) as executor:
            worker = ReferenceWorker(self.market, executor, Mock())
            now = time.time()
            worker.poll(channel, now)
            self.assertTrue(entered.wait(2))
            original = worker.active[2]
            channel.read.return_value = None
            worker.poll(channel, now + 0.4)
            original.result(timeout=2)
            channel.reply.assert_not_called()
            self.store.fetch = self.fetch
            new = request("base", id="b" * 32)
            channel.read.return_value = new
            worker.poll(channel, now + 1)
            worker.active[2].result(timeout=2)
            worker.poll(channel, now + 1.5)
            worker.poll(channel, now + 2)
            self.assertEqual(channel.reply.call_count, 1)
            self.assertEqual(channel.reply.call_args.args[0]["id"], new["id"])
            channel.read.return_value = request(raw="invalid", id="c" * 32)
            worker.poll(channel, now + 2.5)
            self.assertEqual(channel.reply.call_args.args[1], {"error": "REQUEST"})
            self.assertEqual(len(self.urls), 1)


if __name__ == "__main__":
    unittest.main()
