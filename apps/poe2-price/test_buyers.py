"""Buyer comparison invariants. All samples, offers and sellers here are synthetic."""

import json
from copy import deepcopy
from types import SimpleNamespace
import subprocess
import time
import unittest
from unittest.mock import patch

import market_bridge as bridge
from appraisal import STRATEGY
from appraisal_service import Comparison, Review
from test_appraisal import weight_table, lexicon, req, select


def order(*args, **kw):
    return req(*args, strategy=STRATEGY, **kw)


def sword(**overrides):
    return order(
        base="Test Bow",
        lines=[],
        metrics=dict(
            dict(pdps=207, edps=39.6, dps=246.6, crit=7.75, aps=1.2), **overrides
        ),
    )


def fields(step):
    return {f["key"]: f["min"] for f in step["filters"]}


def make_comparison(v, question):
    steps = select(v, question, weight_table())
    narrow = steps[0].pop("narrow", None)
    service = SimpleNamespace(vocab=v, cache={}, use_cache=True)
    target = Review(question, v.read(question), steps, time.time() + 23, narrow=narrow)
    return Comparison(service, {}, target)


def modifier(number, text, domain="explicit"):
    return dict(hash=f"stat.{domain}.stat_{number}", domain=domain, description=text)


def weapon():
    return dict(
        identified=True,
        baseType="Test Bow",
        rarity="Rare",
        metrics=dict(pdps=210, dps=260),
        properties=[
            dict(name="[Critical|Critical Hit] Chance", values=["7.75%"]),
            dict(name="Attacks per Second", values=["1.20"]),
        ],
        explicitMods=[],
    )


class Buyer(unittest.TestCase):
    def setUp(self):
        self.v = lexicon()
        for n, t in [
            (21, "#%火焰抗性"),
            (22, "#%冰冷抗性"),
            (23, "增加#%陷阱傷害"),
            (24, "#最大魔力"),
        ]:
            self.v.index[t] = dict(stat=f"explicit.stat_{n}", local="", ref="sample")

    def test_checked_damage_and_exact_crit(self):
        steps = select(self.v, sword())
        self.assertEqual(fields(steps[0]), dict(pdps=207, dps=246.6, crit=7.75))
        self.assertEqual(
            fields(steps[0]["narrow"]), dict(pdps=207, dps=246.6, crit=7.75, aps=1.2)
        )
        self.assertEqual(fields(steps[1]), dict(pdps=186.3, dps=221.94, crit=7.75))
        self.assertEqual(len(steps), 3)
        self.assertTrue(all(fields(s)["crit"] == 7.75 for s in steps))
        self.assertEqual(steps, select(self.v, sword()))
        for vals, key in [
            ((246.6, 0), "pdps"),
            ((0, 246.6), "edps"),
            ((120, 126.6), "dps"),
        ]:
            req = sword(pdps=vals[0], edps=vals[1])
            req["metrics"] = {k: n for k, n in req["metrics"].items() if n > 0}
            keys = set(fields(select(self.v, req, weight_table())[0]))
            self.assertEqual(keys, {key, "crit", "aps"})

    def test_boundaries(self):
        for question in (
            sword(edps=120),
            sword(crit=105),
            sword(aps=101),
            dict(sword(), strategy="future"),
            dict(sword(), strategy="qwen4-equipment-v1"),
        ):
            with self.assertRaises(ValueError):
                self.v.read(question)
        q = sword()
        choice = select(self.v, q, weight_table())[0]["narrow"]
        request = {
            k: q[k] for k in ("league", "id", "at", "base", "rarity", "corrupted")
        }
        request.update(unidentified=False, filters=choice["filters"])
        with self.assertRaises(ValueError):
            bridge.build(request, "Test", self.v.bases)
        payload = bridge.build(request, "Test", self.v.bases, reviewed=q["metrics"])
        eq = payload["query"]["filters"]["equipment_filters"]["filters"]
        self.assertEqual(eq["crit"], {"min": 7.75})
        self.assertEqual(eq["aps"], {"min": 1.2})
        request["filters"][0]["min"] += 1
        with self.assertRaises(ValueError):
            bridge.build(request, "Test", self.v.bases, reviewed=q["metrics"])

    def test_single_magic_jewel_only_ref_and_advanced(self):
        q = order("增加11(9-12)%陷阱傷害", rarity="magic", base="Test Jewel")
        steps = select(self.v, q, weight_table())
        self.assertEqual([fields(step) for step in steps], [{"x23": 11}, {"x23": 10}])
        self.assertTrue(all(step["role"] == "reference" for step in steps))
        self.assertFalse(make_comparison(self.v, q).better({}))
        self.assertEqual(select(self.v, dict(q, rarity="rare"), weight_table()), [])
        blind = dict(
            q, advanced=False, lines=[dict(kind="plain", text="增加11%陷阱傷害")]
        )
        self.assertEqual(select(self.v, blind, weight_table()), [])
        self.assertEqual(
            select(self.v, order("+18最大魔力", rarity="magic"), weight_table()), []
        )
        self.assertEqual(
            select(
                self.v,
                order(base="Test Glove", lines=[], metrics={"ev": 310, "ar": 100}),
                weight_table(),
            ),
            [],
        )

    def test_armour_and_caster_core_survive_all_relaxations(self):
        q = order(
            "+120最大生命",
            "+17%火焰抗性",
            "+24%冰冷抗性",
            base="Test Glove",
            metrics={"ev": 231, "res": 555},
        )
        steps = select(self.v, q, weight_table())
        self.assertEqual(fields(steps[0]), dict(x7=120, res=41, ev=231))
        self.assertTrue(all("x7" in fields(step) for step in steps))
        cmp = make_comparison(self.v, q)
        row = dict(
            metrics={"ev": 234},
            explicitMods=[
                modifier(7, "+135 to maximum Life"),
                modifier(21, "+19% Fire Resistance"),
                modifier(22, "+23% Cold Resistance"),
            ],
        )
        self.assertTrue(cmp.better(row))
        row["explicitMods"].pop()
        self.assertFalse(cmp.better(row))
        for step in select(self.v, order(), weight_table()):
            self.assertEqual(fields(step)["x1"], 3)
            self.assertIn("x2", fields(step))
        for step in select(
            self.v,
            order(
                "增加35%移動速度",
                "+124最大生命",
                base="Test Glove",
                metrics={"es": 102},
            ),
            weight_table(),
        ):
            self.assertEqual(fields(step)["x11"], 35)

    def test_cache_reconsiders_saturation_and_partial_never_continues(self):
        cmp = make_comparison(self.v, sword())
        now = time.time()
        saturated = dict(
            total=466, partial=False, offers=[], window=50, sampledAt=int(now)
        )
        saved = cmp.finish(saturated, now)
        self.assertEqual(saved["nextStep"]["role"], "narrow")
        self.assertEqual(len(cmp.target.steps), 2)
        self.assertNotIn("nextStep", next(iter(cmp.service.cache.values())))
        again = make_comparison(self.v, sword())
        again.service.cache = cmp.service.cache
        again.target.narrow = None
        hit = again.cached(now + 17)
        self.assertTrue(hit["reused"])
        self.assertNotIn("nextStep", hit)
        self.assertEqual(len(again.target.steps), 1)
        self.assertIsNone(again.cached(now + 301))
        for entry in [dict(saturated, partial=True), dict(error="LIMIT", wait=20)]:
            missing = make_comparison(self.v, sword())
            self.assertEqual(missing.finish(entry, now), entry)
            self.assertEqual(missing.target.expected, 0)
            self.assertFalse(missing.service.cache)

    def test_jump_from_zero_to_saturated_tightens_between_thresholds(self):
        cmp = make_comparison(self.v, sword())
        now = time.time()
        select_next = cmp.finish(dict(partial=False, total=0, offers=[]), now)
        step = select_next["nextStep"]
        cmp = Comparison(cmp.service, {"round": 2}, cmp.target)
        receipt = cmp.finish(dict(partial=False, total=452, offers=[]), now + 4)
        middle = receipt["nextStep"]
        self.assertEqual(middle["role"], "tighten")
        self.assertEqual(fields(middle)["crit"], 7.75)
        self.assertLess(fields(step)["pdps"], fields(middle)["pdps"])
        self.assertLess(fields(middle)["pdps"], 207)
        last = Comparison(cmp.service, {"round": 3}, cmp.target)
        self.assertNotIn(
            "nextStep", last.finish(dict(partial=False, total=750, offers=[]), now + 8)
        )

    def test_unknown_evidence_cannot_cap_and_flat_values_are_not_truncated(self):
        cmp = make_comparison(self.v, sword())
        self.assertTrue(cmp.better(weapon()))
        self.assertFalse(cmp.better(dict(weapon(), properties=[])))
        self.assertFalse(cmp.better(dict(weapon(), metrics=dict(pdps=207, dps=246.6))))
        self.assertFalse(cmp.better(dict(weapon(), metrics=dict(pdps=206, dps=290))))
        glove = order(
            "攻擊附加10至17冰冷傷害",
            "+111最大生命",
            "增加14%攻擊速度",
            base="Test Glove",
        )
        cmp = make_comparison(self.v, glove)
        rounded = deepcopy(glove)
        rounded["lines"][0]["text"] = "攻擊附加10至16冰冷傷害"
        self.assertNotEqual(cmp.cache_key, make_comparison(self.v, rounded).cache_key)
        row = dict(
            identified=True,
            baseType="Test Glove",
            rarity="Rare",
            explicitMods=[
                modifier(7, "+151 Life"),
                modifier(8, "16% Attack Speed"),
                modifier(9, "Adds 10 to 16 [Cold] damage to Attacks"),
            ],
        )
        self.assertFalse(cmp.better(row))
        row["explicitMods"][2] = modifier(9, "Adds 10 to 17 [Cold] damage to Attacks")
        self.assertTrue(cmp.better(row))
        for domain in ("crafted", "desecrated", "fractured"):
            row["explicitMods"][2] = modifier(9, "Adds 10 to 17 Cold", domain)
            self.assertEqual(cmp.exclusion(row), "otherDomain")
        with self.assertRaises(ValueError):
            cmp.exclusion(dict(row, explicitMods=row["explicitMods"][:2]))

    @patch("market_bridge.subprocess.run")
    def test_sellers_in_one_fetch_only(self, run):
        cmp = make_comparison(self.v, sword())
        body = dict(league="Test", query={}, limit=10, sample="spread")
        doc = dict(
            league="Test",
            query={},
            sample=dict(
                window=50, mode="spread", ranks=[1, 2, 8, 14, 20, 26, 32, 38, 44, 50]
            ),
            total=111,
            returned=10,
            coverage="complete",
            searchedAt="2026-12-28T01:00:00Z",
            listings=[
                dict(
                    sellerGroup=g,
                    item=weapon(),
                    price=dict(amount=1, currency="exalted"),
                )
                for g in [1, 1, 1, 2, 2, 3, 4, 5, 6, 0]
            ],
        )

        def read(d):
            run.return_value = subprocess.CompletedProcess([], 0, stdout=json.dumps(d))
            return bridge.market(body, cmp)

        result = read(doc)
        self.assertFalse(result["partial"])
        self.assertEqual(run.call_count, 1)
        self.assertNotIn("sellerGroup", json.dumps(result))
        flags = result["offers"]
        self.assertEqual(sum(o.get("better", 0) for o in flags), 6)
        self.assertTrue(flags[2]["repeat"])
        self.assertTrue(flags[-1]["unknownSeller"])
        self.assertTrue(read(dict(doc, missingIds=["x"]))["partial"])
        doc["listings"][0]["gone"] = True
        self.assertTrue(read(doc)["partial"])
        bad = deepcopy(doc)
        bad["sample"]["ranks"][1] = 1
        with self.assertRaises(ValueError):
            read(bad)
