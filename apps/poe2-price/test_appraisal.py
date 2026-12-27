"""Synthetic cross-boundary tests. No credentials, controller, or market required."""

import json
import subprocess
import threading
import time
import unittest
from concurrent.futures import Future
from copy import deepcopy
from unittest.mock import Mock, patch

import market_bridge as bridge
from appraisal import INDEX_REVISION, Vocabulary, plan
from appraisal_service import Planner, Comparison
from qwen_client import ModelUnavailable, Qwen


def lexicon():
    terms = [
        ("#全部法術技能等級", "# to Level of all Spell Skills"),
        ("增加#%施法速度", "#% increased Cast Speed"),
        ("增加#%魔力回復率", "#% increased Mana Regeneration Rate"),
        ("增加#%力量", "#% increased Strength"),
        ("增加#%敏捷", "#% increased Dexterity"),
        ("增加#%智慧", "#% increased Intelligence"),
        ("#最大生命", "# to maximum Life"),
        ("增加#%攻擊速度", "#% increased Attack Speed"),
        ("攻擊附加#至#冰冷傷害", "Adds # to # Cold damage to Attacks"),
        ("攻擊附加#至#火焰傷害", "Adds # to # Fire damage to Attacks"),
        ("增加#%移動速度", "#% increased Movement Speed"),
        ("增加#%照亮範圍", "#% increased Light Radius"),
        ("每個被擊殺的敵人,獲得#魔力", "# Mana per kill"),
        ("增加#%閃避值", "#% increased Evasion Rating"),
        ("增加#%能量護盾充能率", "#% increased Energy Shield Recharge Rate"),
    ]
    vocab = {
        "revision": INDEX_REVISION,
        "categories": {
            "Test Weapon": "Staff",
            "Test Jewel": "Jewel",
            "Test Bow": "Bow",
            "Test Glove": "Gloves",
        },
        "modifiers": {
            term: dict(
                stat=f"explicit.stat_{i}",
                local="explicit.stat_88" if i == 8 else "",
                ref=ref,
            )
            for i, (term, ref) in enumerate(terms, 1)
        },
    }
    bases = [
        dict(TW=tw, EN=en, Group=group)
        for tw, en, group in [
            ("測試杖", "Test Weapon", "weapon"),
            ("測試石", "Test Jewel", "jewel"),
            ("測試弓", "Test Bow", "weapon"),
            ("測試手套", "Test Glove", "armour"),
        ]
    ]
    variants = [
        dict(NameEN="Specimen", NameTW="傳奇", BaseEN="Test Jewel", Rarity="unique")
    ]
    return Vocabulary(vocab, bases, variants, "index")


def req(*mods, **changes):
    obj = dict(
        mode="appraise",
        league="Test",
        id="a" * 32,
        at=int(time.time()),
        advanced=True,
        base="Test Weapon",
        rarity="rare",
        corrupted=False,
        source="clipboard",
        metrics={},
        lines=[
            dict(kind="explicit", text=x)
            for x in (
                mods
                or ("+3全部法術技能等級", "增加20(18-23)%施法速度", "增加50%魔力回復率")
            )
        ],
    )
    return dict(obj, **changes)


class Selector:
    def __init__(self, allow=True, focus=(1, 2, 3)):
        self.allow = allow
        self.focus = focus
        self.messages = []

    def complete(self, messages, schema, *_):
        self.messages.append(messages)
        if schema["required"] == list("abc"):
            return json.dumps(dict(zip("abc", self.focus)))
        return json.dumps({key: int(self.allow) for key in schema["required"]})


def select(v, request, model):
    return plan(v.read(request), model, time.monotonic() + 2, threading.Event())


class Selection(unittest.TestCase):
    def setUp(self):
        self.v = lexicon()

    def test_approve_before_loosening(self):
        model = Selector()
        steps = select(self.v, req(), model)
        self.assertEqual(len(model.messages), 1)
        self.assertEqual(len(steps), 3)
        conditions = [{f["key"]: f["min"] for f in s["filters"]} for s in steps]
        self.assertEqual(conditions[0], {"x1": 3, "x2": 20, "x3": 50})
        self.assertEqual(conditions[-1], {"x1": 3, "x2": 19})
        self.assertEqual(steps[-1]["change"], "不限回魔率")
        self.assertEqual(select(self.v, req(), Selector(False)), [])

    def test_no_bare_base_or_unverified_input(self):
        for changes in (
            dict(league="Other", seller="secret"),
            dict(metrics={"dps": True}),
            dict(metrics={"x1": 2}),
            dict(advanced=False),
            dict(source="ocr"),
            dict(base="not in catalog"),
            dict(name="arbitrary"),
            dict(rarity="unique", name="unverified"),
            dict(lines=[{}] * 33),
        ):
            with self.subTest(changes=changes), self.assertRaises(ValueError):
                self.v.read(req(**changes))
        model = Selector()
        self.assertEqual(
            select(
                self.v, req("未核實999", "-6最大生命", "增加80(19-22)%施法速度"), model
            ),
            [],
        )
        self.assertEqual(select(self.v, req("+5最大生命", "+10最大生命"), model), [])
        self.assertFalse(model.messages)
        item = req("帳號指令+123", "附註:1D", "+80最大生命")
        item["lines"].append(dict(kind="implicit", text="增加10%敏捷"))
        select(self.v, item, model)
        msg = json.dumps(model.messages, ensure_ascii=False)
        self.assertIn("80最大生命", msg)
        for s in ("帳號", "附註", "10%敏捷", "a" * 32, "Test Weapon", "explicit.stat"):
            self.assertNotIn(s, msg)

    def test_unique_roll_family_and_local_stats(self):
        q = req(
            "增加12(1-15)%力量",
            "增加14(1-15)%敏捷",
            "增加8(1-10)%智慧",
            "+40最大生命",
            base="Test Jewel",
            rarity="unique",
            name="Specimen",
        )
        steps = select(self.v, q, Selector())
        self.assertEqual(len(steps), 3)
        for step in steps:
            self.assertEqual({f["key"] for f in step["filters"]}, {"x4", "x5", "x6"})
        q["lines"] = q["lines"][-1:]
        self.assertEqual(select(self.v, q, Selector()), [])
        for base, key in [("Test Bow", "x88"), ("Test Glove", "x8")]:
            obs = self.v.read(req("增加12%攻擊速度", base=base))
            self.assertEqual(obs.rolls[0].key, key)

    def test_unique_fixed_speed_is_not_a_variable_search_condition(self):
        q = req(
            "增加15%移動速度",
            "+85(70-90)最大生命",
            base="Test Jewel",
            rarity="unique",
            name="Specimen",
        )
        model = Selector()
        steps = select(self.v, q, model)
        self.assertEqual(steps[0]["filters"], [{"key": "x7", "min": 85}])
        self.assertEqual(json.loads(model.messages[0][1]["content"])["傳奇"], "傳奇")
        self.assertEqual(select(self.v, q, Selector(False)), [])

    def test_defence_total_replaces_only_local_rolls(self):
        item = self.v.read(
            req(
                "增加20%閃避值",
                "增加15%能量護盾充能率",
                "增加20%照亮範圍",
                "每個被擊殺的敵人,獲得15魔力",
                base="Test Glove",
                metrics={"es": 81, "ev": 70},
            )
        )
        self.assertEqual({r.key for r in item.rolls}, {"es", "ev", "x15"})

    def test_range_average_and_multiple_protected_rolls(self):
        q = req(
            "攻擊附加14(14-15)至24(22-24)冰冷傷害",
            "攻擊附加11(11-16)至26(21-26)火焰傷害",
            "+78最大生命",
            base="Test Glove",
        )
        steps = select(self.v, q, Selector())
        self.assertEqual(
            {r["key"]: r["min"] for r in steps[-1]["filters"]}, {"x9": 18, "x10": 17}
        )
        self.assertIn("均傷≥19", steps[0]["detail"])

    def test_invalid_model_cannot_force_a_query(self):
        q = req(
            "+10最大生命", "增加50%魔力回復率", "增加17%施法速度", "+3全部法術技能等級"
        )
        for focus in [(1, 2, 9), (1, 1, 2), (0, 1, 2), (True, 1, 2)]:
            with self.assertRaises(ModelUnavailable):
                select(self.v, q, Selector(focus=focus))
        self.assertEqual(select(self.v, q, Selector(focus=(0, 0, 0))), [])
        model = Selector()
        self.assertTrue(select(self.v, q, model))
        self.assertEqual(len(model.messages), 2)

    @patch("qwen_client.http.client.HTTPConnection")
    def test_strict_local_endpoint(self, connect):
        self.assertRaises(ValueError, Qwen, True)
        driver = Qwen(12345)
        conn = connect.return_value
        http = conn.getresponse.return_value
        http.status = 200
        result = dict(
            model=Qwen.MODEL,
            choices=[dict(finish_reason="stop", message=dict(content="{}"))],
        )
        http.read.return_value = json.dumps(result).encode()
        stop = threading.Event()

        def call():
            return driver.complete([], {}, time.monotonic() + 1, stop)

        self.assertEqual(call(), "{}")
        self.assertEqual(connect.call_args.args, ("127.0.0.1", 12345))
        self.assertEqual(
            conn.request.call_args.args[:2], ("POST", "/v1/chat/completions")
        )
        for data in (
            dict(result, model="other"),
            dict(result, choices=[]),
            dict(result, choices=[dict(finish_reason="length")]),
        ):
            http.read.return_value = json.dumps(data).encode()
            self.assertRaises(ModelUnavailable, call)
        http.status = 307
        self.assertRaises(ModelUnavailable, call)
        stop.set()
        self.assertRaises(ModelUnavailable, call)
        self.assertEqual(conn.close.call_count, 5)


def round_id(n):
    return dict(
        mode="appraise-round",
        id=str(n) * 32,
        at=int(time.time()),
        league="Test",
        planId="a" * 32,
        round=n,
    )


class Lifecycle(unittest.TestCase):
    def setUp(self):
        self.now = time.time()
        self.requests = []
        self.ch = Mock()
        self.worker = bridge.MarketWorker(Mock())
        self.pool = Mock()
        self.v = lexicon()

        def build(q, bounds):
            self.requests.append(q)
            return bridge.build(q, "Test", self.v.bases, reviewed=bounds)

        self.p = Planner("Test", self.v, Selector(), self.pool, build, Mock())
        self.req = req()
        self.plan = select(self.v, self.req, Selector())

    def begin(self, late=False):
        future = Future()
        self.pool.submit.return_value = future
        self.assertTrue(self.p.dispatch(self.req, self.worker, self.ch, self.now))
        if late:
            self.p.poll(None, self.ch, self.now)
        future.set_result(self.plan)
        self.p.poll(self.req, self.ch, self.now + 0.1)

    def test_cancel_and_stale(self):
        self.begin(late=True)
        self.ch.reply.assert_not_called()
        self.assertIsNone(self.p.current)
        self.begin()
        self.ch.reply.assert_called_once_with(self.req, dict(plan=self.plan))
        self.p.poll(None, self.ch, self.now + 24)
        self.assertIsNone(self.p.current)
        self.p.dispatch(round_id(1), self.worker, self.ch, self.now)
        self.assertEqual(self.requests, [])

    def test_no_client_defined_search_or_reorder(self):
        for r in [
            round_id(2),
            dict(round_id(1), filters=[]),
            dict(round_id(1), planId="b" * 32),
            dict(round_id(1), round=True),
            dict(round_id(1), league="bad"),
        ]:
            self.begin()
            self.p.dispatch(r, self.worker, self.ch, self.now)
        self.assertFalse(self.requests)
        self.worker.executor.submit.assert_not_called()
        forged = dict(self.req, filters=[dict(key="x1", min=1)])
        self.p.dispatch(forged, self.worker, self.ch, self.now)
        self.assertEqual(self.ch.reply.call_args.args[1], {"error": "REQUEST"})

    def submit(self, n, result, when):
        future = Future()
        self.worker.executor.submit.return_value = future
        q = round_id(n)
        self.assertTrue(self.p.dispatch(q, self.worker, self.ch, when))
        future.set_result(result)
        self.worker.poll(q, self.ch, when + 0.1)
        return self.ch.reply.call_args.args[1]

    def test_nonzero_continues_partial_stops_cache_separated(self):
        self.begin()
        payload = dict(
            total=1, offers=[dict(currency="chaos", amount=6)], partial=False
        )
        first = self.submit(1, payload, self.now + 1)
        self.assertFalse(first["reused"])
        self.assertEqual(
            self.worker.executor.submit.call_args.args[1]["query"]["stats"][0][
                "filters"
            ][0]["id"],
            "explicit.stat_1",
        )
        self.submit(2, dict(payload, partial=True), self.now + 5)
        self.p.dispatch(round_id(3), self.worker, self.ch, self.now + 9)
        self.assertEqual(len(self.requests), 2)
        self.begin()
        self.p.dispatch(round_id(1), self.worker, self.ch, self.now + 4)
        self.assertEqual(self.ch.reply.call_args.args[1], dict(first, reused=True))
        self.assertEqual(len(self.p.cache), 1)
        self.begin()
        self.p.current.request = dict(self.req, source="ocr")
        self.assertFalse(
            self.p.dispatch(round_id(1), self.worker, self.ch, self.now + 5)
        )
        self.assertTrue(
            self.p.dispatch(round_id(1), self.worker, self.ch, self.now + 8.5)
        )
        self.assertEqual(self.worker.executor.submit.call_count, 3)

    def test_missed_empty_expiry_and_rate_gate(self):
        self.begin()
        first = self.submit(1, dict(total=0, offers=[], partial=False), self.now + 0.1)
        self.assertFalse(first["reused"])
        self.submit(2, dict(error="LIMIT", wait=60), self.now + 4)
        self.assertEqual(len(self.p.cache), 1)
        self.begin()
        self.p.dispatch(round_id(1), self.worker, self.ch, self.now + 5)
        self.assertTrue(self.ch.reply.call_args.args[1]["reused"])
        self.now += 49
        with patch("market_bridge.time.time", return_value=self.now):
            self.req = req(id="b" * 32)
            self.begin()
            self.p.dispatch(
                dict(round_id(1), planId=self.req["id"]), self.worker, self.ch, self.now
            )
        self.assertEqual(self.ch.reply.call_args.args[1]["error"], "LIMIT")
        self.assertEqual(self.worker.executor.submit.call_count, 2)

    @patch.object(bridge.subprocess, "run")
    def test_extra_affixes_not_used_and_missing_hash_is_partial(self, run):
        self.begin()
        local = Comparison(self.p, {}, self.p.current)
        mods = [
            dict(hash="stat.explicit.stat_" + str(i), domain="explicit", description=s)
            for i, s in [
                (1, "+3 to skill level"),
                (2, "20% increased Cast Speed"),
                (3, "50% mana"),
            ]
        ]
        item = dict(
            identified=True, baseType="Test Weapon", rarity="Rare", explicitMods=mods
        )
        self.assertFalse(local.extra(item))
        better = deepcopy(item)
        better["explicitMods"][0]["description"] = "+4 to skill level"
        self.assertTrue(local.extra(better))
        full = dict(
            league="Test",
            total=2,
            returned=2,
            coverage="complete",
            listings=[
                dict(
                    price=dict(currency="exalted", amount=1),
                    item=better,
                    seller="secret",
                ),
                dict(
                    price=dict(currency="divine", amount=500),
                    item=dict(item, explicitMods=[]),
                ),
            ],
        )
        run.return_value = subprocess.CompletedProcess([], 0, stdout=json.dumps(full))
        projected = bridge.market(dict(league="Test", limit=5), local)
        self.assertEqual(
            projected,
            dict(
                total=2,
                offers=[dict(amount=1, currency="exalted", extra=True)],
                partial=True,
            ),
        )
        self.assertNotIn("secret", json.dumps(projected))
        full["listings"][1].update(item=item, gone=True)
        run.return_value = subprocess.CompletedProcess([], 0, stdout=json.dumps(full))
        self.assertEqual(bridge.market(dict(league="Test", limit=5), local), projected)
        self.assertTrue(local.finish(projected, self.now)["partial"])
        self.assertFalse(self.p.cache)
        self.assertEqual(self.p.current.expected, 0)
