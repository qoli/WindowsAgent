"""POE2WAY selection uses only pinned identities and current public aggregates."""

from concurrent.futures import ThreadPoolExecutor
from dataclasses import replace
import hashlib
import json
from pathlib import Path
from tempfile import TemporaryDirectory
from threading import Event
import time
import unittest
from unittest.mock import Mock

from appraisal_service import Planner
from buyers import buyer_plan
from prepare_way_impact import crosswalk, decode
from test_appraisal import lexicon, req
from test_buyers import fields, make_comparison, modifier, sword, weapon
from test_weights import family, make
from way_impact import FORMAT, INDEX, MAX_AGE, ImpactIndex, check_table
from way_source import MarketData, RateLimited, WayError, market_url


def snapshot():
    return dict(
        locale="en",
        page="gloves",
        values=dict(
            league="Test",
            kind="reference",
            createdAt=int(time.time()) * 1000,
            listings=5000,
            byMod=dict(
                Life=dict(x=3, tierX=2, listings=150, verdict="up"),
                Speed=dict(x=1.1, listings=205, verdict="flat"),
            ),
            ranks=dict(
                rows=[dict(labels=["life", "speed"], x=1.8, listings=25)],
                byMod=dict(Life=[[0, 0]], Speed=[[0, 1]]),
            ),
            sets=[dict(mods=["Life", "Speed"], x=1.8, listings=25)],
        ),
    )


def index():
    return dict(
        format=FORMAT,
        appraisal="index",
        pages=dict(
            gloves=dict(
                bases=["Test Glove"],
                mods=[["x7", 2, [[120, 139]], "Life"], ["x8", 1, [[12, 16]], "Speed"]],
            )
        ),
    )


class Data(unittest.TestCase):
    def test_only_normal_unambiguous_single_stat_groups(self):
        def mod(name, key):
            return dict(
                id=name,
                tier=1,
                mod=dict(
                    gen="prefix",
                    stats=[["min", 1, 2], ["max", 4, 6]],
                    trade=[dict(ids=[key])],
                ),
            )

        k = "explicit.stat_7"
        first = mod("Good", k)
        model = dict(
            locale="en",
            pageSlug="gloves",
            sections=[dict(id="prefix", groups=[dict(tiers=[first])])],
        )
        text = json.dumps(model, separators=(",", ":"))
        html = (
            "self.__next_f.push([1," + json.dumps(text) + "]); untrusted();"
        ).encode()
        self.assertEqual(decode("gloves", html), model)
        for bad in [b"", html + html, html.replace(b"gloves", b"belts")]:
            with self.assertRaises(WayError):
                decode("gloves", bad)
        self.assertEqual(crosswalk(model, {k}), [("x7", 1, ((1, 2), (4, 6)), "Good")])
        self.assertFalse(crosswalk(model, set()))
        first["mod"]["trade"][0]["ids"].append("explicit.stat_8")
        self.assertFalse(crosswalk(model, {k}))
        first["mod"]["trade"][0]["ids"] = [k]
        model["sections"][0]["groups"][0]["tiers"].append(mod("Other", k))
        self.assertFalse(crosswalk(model, {k}))
        model["sections"][0]["id"] = "essence"
        self.assertFalse(crosswalk(model, {k}))

    def test_pinned_vocabulary_and_uniqueness(self):
        with TemporaryDirectory() as dest:
            root = Path(dest)
            data = json.dumps(index()).encode()
            (root / INDEX).write_bytes(data)
            settings = {"wayImpactSha256": hashlib.sha256(data).hexdigest()}
            v = lexicon()
            self.assertEqual(
                ImpactIndex.load(root, settings, v, None).bases,
                {"Test Glove": "gloves"},
            )
            (root / INDEX).write_bytes(data + b" ")
            with self.assertRaises(WayError):
                ImpactIndex.load(root, settings, v, None)
            for broken in (
                dict(index(), appraisal="wrong"),
                dict(index(), format=FORMAT + 1),
            ):
                with self.assertRaises(WayError):
                    ImpactIndex(broken, v, None)
            doc = index()
            doc["pages"]["another"] = doc["pages"]["gloves"]
            with self.assertRaises(WayError):
                ImpactIndex(doc, v, None)

    def test_identity_date_and_cells(self):
        now = time.time()
        check_table(snapshot(), "gloves", "Test", now)
        for change in [
            dict(createdAt=int((now - MAX_AGE - 1) * 1000)),
            dict(league="Other"),
            dict(kind="unique"),
            dict(listings=True),
            dict(byMod=dict(Life=dict(listings=200, x=float("inf")))),
            dict(sets=[dict(mods=["Life", "Fake"], x=2, listings=100)]),
        ]:
            data = snapshot()
            data["values"].update(change)
            with self.assertRaises(WayError):
                check_table(data, "gloves", "Test", now)
        for cells in [[[1, 1]], [[0, -1]], [[True, 1]], [[0, 2]]]:
            data = snapshot()
            data["values"]["ranks"]["byMod"]["Speed"] = cells
            with self.assertRaises(WayError):
                check_table(data, "gloves", "Test", now)
        for page in ("gloves&query=1", "Gloves", "../gloves"):
            with self.assertRaises(WayError):
                market_url("Test", "impact", page)


class ImpactSelection(unittest.TestCase):
    def setUp(self):
        folder = TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.doc = snapshot()
        self.fetch = Mock(return_value=self.doc)
        self.cache = MarketData(Path(folder.name), "Test", self.fetch)
        self.v = lexicon()
        self.index = ImpactIndex(index(), self.v, self.cache)
        self.table = make(
            family(),
            family(
                template="增加#%攻擊速度",
                tiers=[
                    [60, [[12, 16]], 100],
                    [45, [[8, 11]], 150],
                    [30, [[5, 7]], 200],
                ],
            ),
        )
        self.req = req(
            "+121(120-139)最大生命",
            "增加15(12-16)%攻擊速度",
            base="Test Glove",
            metrics={"ilvl": 82},
            impact=True,
        )
        self.item = self.v.read(self.req)

    def evaluate(self, item=None, stop=None):
        return self.index.evaluate(
            "Test Glove",
            item or self.item,
            self.table,
            stop or Event(),
            time.monotonic() + 1,
        )

    def test_floor_and_cache_only_stat_page_goes_over_http(self):
        evidence = self.evaluate()
        self.assertEqual(evidence.status, "OK")
        self.assertFalse(evidence.cached)
        self.assertEqual(evidence.floor("x7"), 120)
        self.assertEqual(evidence.bonus("x8"), 0)
        self.assertEqual(evidence.stats["x7"]["tier"], 2)
        self.assertTrue(0 < evidence.bonus("x7") <= 20)
        self.assertEqual(len(evidence.combos), 1)
        self.assertTrue(self.evaluate().cached)
        self.fetch.assert_called_once()
        self.assertEqual(
            self.fetch.call_args.args[0],
            "https://www.poe2way.com/api/db-option-values?page=gloves&locale=en&view=page",
        )
        basic = buyer_plan(self.item, self.table)
        steps = buyer_plan(self.item, self.table, evidence)
        self.assertEqual(fields(basic[1])["x7"], 109)
        self.assertEqual(fields(steps[1])["x7"], 120)
        self.assertEqual(steps[1]["change"], "保留關鍵階級")
        self.assertLessEqual(len(steps), 3)
        self.assertEqual(fields(steps[0]), fields(basic[0]))

    def test_filtered_fourth_stat_and_comparison_after_crossing(self):
        item = self.v.read(
            req(
                "+121(120-139)最大生命",
                "增加15(12-16)%攻擊速度",
                "攻擊附加8(7-10)至12(11-15)冰冷傷害",
                "攻擊附加10(8-12)至18(16-22)火焰傷害",
                base="Test Glove",
                metrics={"ilvl": 82},
            )
        )
        basic = buyer_plan(item, self.table)
        evidence = self.evaluate(item)
        improved = buyer_plan(item, self.table, evidence)
        self.assertNotIn("x8", fields(basic[0]))
        self.assertEqual(set(fields(improved[0])), set(fields(basic[0])) | {"x8"})
        self.assertNotIn("narrow", improved[0])
        single = replace(item, rolls=tuple(r for r in item.rolls if r.key == "x7"))
        steps = buyer_plan(single, self.table, self.evaluate(single))
        self.assertEqual([fields(s)["x7"] for s in steps], [121, 120, 109])
        self.assertEqual(steps[-1]["role"], "reference")
        self.assertEqual(steps[-1]["change"], "跨階參考")

    def test_only_exact_ranges_and_ordinary_rolls(self):
        for attr in [
            dict(advanced=False),
            dict(rarity="unique"),
            dict(rarity="normal"),
        ]:
            self.assertIsNone(self.evaluate(replace(self.item, **attr)))
        for roll in [
            replace(self.item.rolls[0], line="+121(119-139)最大生命"),
            replace(self.item.rolls[0], key="f7"),
        ]:
            self.assertEqual(
                self.evaluate(replace(self.item, rolls=(roll,))).status, "UNMAPPED"
            )
        self.fetch.assert_not_called()
        with self.assertRaises(ValueError):
            self.v.read(dict(self.req, impact=1))

    def test_repeated_labels_and_combinations_do_not_stack(self):
        v = self.doc["values"]
        v["sets"] = []
        r = v["ranks"]
        # Reverse references only list a few rows. Other rows may reuse an
        # identical anchored cell on the very same page.
        r["rows"] += [dict(labels=["speed", "life"], x=2, listings=100)]
        r["rows"][0]["listings"] = 19
        evidence = self.evaluate()
        self.assertEqual(evidence.synergy({"x7", "x8"}), 24)
        self.assertEqual(evidence.synergy({"x7"}), 0)
        self.assertEqual(evidence.combos[0]["listings"], 100)
        self.assertEqual(len(evidence.combos), 1)

    def test_unverified_singles_and_ambiguous_or_incomplete_groups(self):
        v = self.doc["values"]
        v["sets"] = []
        v["byMod"]["Life"]["listings"] = 99
        v["ranks"]["byMod"]["Speed"] = [[0, 0]]
        e = self.evaluate()
        self.assertEqual((e.bonus("x7"), e.floor("x7"), e.combos), (0, 0, []))

    def test_open_verdict_cannot_promote_a_combo_or_single(self):
        self.doc["values"]["byMod"]["Life"].update(x=25, verdict="open")
        e = self.evaluate()
        self.assertEqual((e.bonus("x7"), e.floor("x7"), e.combos), (0, 0, []))
        self.assertEqual(
            buyer_plan(self.item, self.table), buyer_plan(self.item, self.table, e)
        )

    def test_public_failure_keeps_local_plan_cancellation_stays_terminal(self):
        self.doc["values"]["createdAt"] -= 1000 * (MAX_AGE + 1)
        for _ in range(2):
            bad = self.evaluate()
            self.assertEqual(bad.status, "STALE")
            self.assertEqual(
                buyer_plan(self.item, self.table),
                buyer_plan(self.item, self.table, bad),
            )
        self.fetch.assert_called_once()
        stop = Event()
        stop.set()
        with self.assertRaises(TimeoutError):
            self.evaluate(stop=stop)

    def test_rate_limit_shared_with_references(self):
        self.fetch.side_effect = RateLimited(300)
        self.assertEqual(self.evaluate().status, "LIMIT")
        self.assertEqual(self.evaluate().status, "LIMIT")
        self.fetch.assert_called_once()
        self.assertGreater(self.cache.cooldown, time.monotonic())

    def test_opt_in_planner_and_automatic_local_fallback(self):
        with ThreadPoolExecutor(max_workers=1) as executor:
            for enabled in (False, True):
                channel = Mock()
                p = Planner("Test", self.v, self.table, executor, Mock(), Mock())
                p.impact = self.index
                q = dict(self.req, impact=enabled, at=int(time.time()))
                self.assertTrue(p.dispatch(q, None, channel, time.time()))
                p.job[3].result(timeout=2)
                p.poll(q, channel, time.time())
                response = channel.reply.call_args.args[1]
                self.assertIn("plan", response)
                self.assertEqual("impact" in response, enabled)
                if enabled:
                    self.assertEqual(response["impact"]["status"], "OK")
        self.fetch.assert_called_once()

    def test_fractured_craft_is_not_a_normal_or_crafted_stat(self):
        c = make_comparison(self.v, sword())
        row = weapon()
        mod = modifier(7, "+150 to maximum Life", "fractured")
        mod["flags"] = dict(crafted=True, fractured=True)
        row["explicitMods"] = [mod]
        c.fields = {"x7": 120}
        self.assertEqual(c.exclusion(row), "otherDomain")
        c.fields = {"c7": 120}
        self.assertEqual(c.exclusion(row), "otherDomain")
        for changed in (dict(crafted=True), dict(fractured=True, desecrated=True)):
            row["explicitMods"] = [dict(mod, flags=changed)]
            with self.assertRaises(ValueError):
                c.exclusion(row)
