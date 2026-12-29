"""Synthetic coverage of automatic equipment references and trade lock contention."""

from concurrent.futures import Future
import json
import subprocess
import time
import unittest
from unittest.mock import Mock, patch

import market_bridge as bridge
from appraisal_service import Comparison
from test_appraisal import lexicon, req, select
from test_buyers import fields, make_comparison, modifier, sword


def complete(total=0, **flags):
    return dict(
        total=total,
        partial=False,
        offers=[
            dict(currency="chaos", amount=3, **flags) for _ in range(min(total, 10))
        ],
    )


class AutomaticReferences(unittest.TestCase):
    def setUp(self):
        self.v = lexicon()
        for name, group in (
            ("Belt", "accessory"),
            ("Sceptre", "weapon"),
            ("Quiver", "armour"),
        ):
            base = "Test " + name
            self.v.bases[base] = (group, "測試")
            self.v.categories[base] = name
        for n, t in [
            (731781020, "藥劑每秒獲得#充能"),
            (1102738251, "生命藥劑每秒獲得#充能"),
            (2200293569, "魔力藥劑每秒獲得#充能"),
            (27, "#%閃電抗性"),
            (28, "#點智慧"),
            (29, "#最大魔力"),
            (30, "#命中值"),
        ]:
            self.v.index[t] = dict(stat=f"explicit.stat_{n}", local="", ref="sample")
        self.belt = req(
            "藥劑每秒獲得0.5(0.5-0.55)充能",
            "+40(36-40)%閃電抗性",
            base="Test Belt",
            rarity="magic",
            metrics={"ilvl": 81},
        )

    def test_charges_survive_through_the_verified_market_query(self):
        steps = select(self.v, self.belt)
        self.assertEqual(
            [fields(x) for x in steps],
            [
                {"x27": 40, "x731781020": 0.5},
                {"x27": 38, "x731781020": 0.475},
                {"x27": 36},
            ],
        )
        self.assertTrue(all(x["role"] == "reference" for x in steps))
        self.assertIn("藥劑每秒充能≥0.5", steps[0]["detail"])
        self.assertEqual(
            steps, select(self.v, dict(self.belt, lines=self.belt["lines"][::-1]))
        )
        query = {
            k: self.belt[k]
            for k in ("id", "at", "league", "base", "rarity", "corrupted")
        }
        query.update(unidentified=False, filters=steps[1]["filters"])
        bounds = fields(steps[0])
        payload = bridge.build(query, "Test", self.v.bases, reviewed=bounds)
        self.assertIn(
            dict(id="explicit.stat_731781020", value={"min": 0.475}),
            payload["query"]["stats"][0]["filters"],
        )
        for key, n in [
            ("x27", 0.5),
            ("x731781020", 0.5001),
            ("x731781020", 0.6),
            ("x731781020", 0),
        ]:
            with self.assertRaises(ValueError):
                bridge.build(
                    dict(query, filters=[dict(key=key, min=n)]),
                    "Test",
                    self.v.bases,
                    reviewed=bounds,
                )
        with self.assertRaises(ValueError):
            bridge.build(query, "Test", self.v.bases)
        item = self.v.read(req("生命藥劑每秒獲得1.92充能", "魔力藥劑每秒獲得0.4充能"))
        self.assertEqual([x.value for x in item.rolls], [1.92, 0.4])

    def test_reference_requires_evidence_of_level_and_fractional_charges(self):
        item = dict(identified=True, baseType="Test Belt", rarity="Magic")
        level = make_comparison(
            self.v,
            dict(self.belt, lines=[], metrics={"ilvl": 81}),
        )
        self.assertEqual(level.exclusion(dict(item, ilvl=82)), "")
        for bad in (None, 80, True, 101, "81"):
            with self.assertRaises(ValueError):
                level.exclusion(dict(item, ilvl=bad))
        charge = make_comparison(self.v, self.belt)
        for rate in ("0.5", "0.54", "0.49", "unknown"):
            item["explicitMods"] = [
                modifier(27, "+40% to Lightning Resistance"),
                modifier(731781020, f"Flasks gain {rate} charges per Second"),
            ]
            if rate in ("0.5", "0.54"):
                self.assertEqual(charge.exclusion(item), "")
            else:
                with self.assertRaises(ValueError):
                    charge.exclusion(item)

    def test_panel_single_and_sceptre_use_their_own_anchors(self):
        panel = req(
            base="Test Glove",
            rarity="magic",
            lines=[],
            metrics=dict(ar=420, es=90, ilvl=81),
        )
        steps = select(self.v, panel)
        self.assertEqual(fields(steps[0]), {"ar": 420, "es": 90})
        self.assertEqual(steps[0]["change"], "面板參考")
        self.assertTrue(
            all(
                set(fields(x)) == {"ar", "es"} and x["role"] == "reference"
                for x in steps
            )
        )
        quiver = req(
            "攻擊附加1(1-3)至53(48-59)冰冷傷害",
            base="Test Quiver",
            rarity="magic",
            metrics=dict(ilvl=80),
        )
        self.assertEqual(
            [fields(x) for x in select(self.v, quiver)],
            [dict(x9=n) for n in (27, 26, 24)],
        )
        sceptre = req(
            "+30點智慧",
            "+37最大魔力",
            base="Test Sceptre",
            metrics=dict(spirit=130, ilvl=71),
        )
        first, second, third = select(self.v, sceptre)
        self.assertEqual(fields(first), {"spirit": 130, "x29": 37})
        self.assertEqual(fields(third), {"spirit": 117})
        self.assertTrue(
            all(
                x["role"] == "reference" and "spirit" in fields(x)
                for x in [first, second, third]
            )
        )
        self.assertEqual(
            fields(
                select(
                    self.v,
                    req(
                        "+30點智慧",
                        base="Test Sceptre",
                        metrics=dict(spirit=130, ilvl=71),
                    ),
                )[0]
            ),
            {"spirit": 130, "x28": 30},
        )

    def test_ilvl_is_only_for_verified_advanced_non_unique_items(self):
        for lines in ([], [dict(kind="explicit", text="+29命中值")]):
            q = req(
                base="Test Quiver", lines=lines, metrics={"ilvl": 80}, rarity="magic"
            )
            (step,) = select(self.v, q)
            self.assertEqual((step["role"], fields(step)), ("reference", {"ilvl": 80}))
            self.assertFalse(select(self.v, dict(q, metrics={})))
            self.assertFalse(
                select(self.v, dict(q, lines=[], advanced=False, source="ocr"))
            )
            self.assertFalse(
                select(
                    self.v, dict(q, base="Test Jewel", name="Specimen", rarity="unique")
                )
            )
            for bad in (0, 1000, 12.5, True):
                with self.assertRaises(ValueError):
                    select(self.v, dict(q, metrics={"ilvl": bad}))

    def test_reference_stops_on_first_comparable_and_handles_cache(self):
        first = make_comparison(self.v, self.belt)
        now = time.time()
        excluded = first.finish(complete(400, extra=True), now)
        self.assertEqual(fields(excluded["nextStep"]), {"x27": 38, "x731781020": 0.475})
        second = Comparison(first.service, {"round": 2}, first.target)
        self.assertFalse(second.better({}))
        self.assertNotIn("nextStep", second.finish(complete(1), now + 4))
        self.assertEqual(len(first.target.steps), 2)
        again = make_comparison(self.v, self.belt)
        again.service.cache = first.service.cache
        self.assertEqual(
            fields(again.cached(now + 5)["nextStep"]), fields(second.target.steps[1])
        )
        second = Comparison(again.service, {"round": 2}, again.target)
        reply = second.cached(now + 6)
        self.assertTrue(reply["reused"])
        self.assertNotIn("nextStep", reply)
        empty = make_comparison(self.v, self.belt)
        empty.finish(complete(), now)
        last = Comparison(empty.service, {"round": 2}, empty.target).finish(
            complete(4, otherDomain=True), now + 4
        )
        self.assertEqual(fields(last["nextStep"]), {"x27": 36})

    def test_reference_does_not_replace_a_working_regular_quote(self):
        q = req(
            "+112最大生命", "+40%閃電抗性", base="Test Glove", metrics=dict(ilvl=81)
        )
        for original, second, should_drop in [
            (1, 0, False),
            (0, 1, False),
            (0, 0, True),
        ]:
            cmp = make_comparison(self.v, q)
            steps = cmp.target.steps
            self.assertEqual(len(steps), 3)
            self.assertTrue(all("x7" in fields(step) for step in steps))
            self.assertEqual(steps[-1]["role"], "reference")
            self.assertIn("nextStep", cmp.finish(complete(original), time.time()))
            second_cmp = Comparison(cmp.service, {"round": 2}, cmp.target)
            follow = second_cmp.finish(complete(second), time.time() + 4)
            self.assertEqual("nextStep" in follow, should_drop)

    def test_all_excluded_can_relax_but_partial_is_terminal(self):
        q = make_comparison(self.v, sword())
        data = q.finish(complete(340, extra=True), time.time())
        self.assertEqual(data["nextStep"]["change"], "微調")
        for extra in (
            dict(error="MARKET"),
            dict(error="LIMIT", wait=20),
            dict(error="TRADE_BUSY"),
            dict(complete(10), partial=True),
        ):
            cmp = make_comparison(self.v, self.belt)
            self.assertEqual(cmp.finish(extra, time.time()), extra)
            self.assertEqual(cmp.target.expected, 0)
            self.assertFalse(cmp.service.cache)


class LocalLock(unittest.TestCase):
    def setUp(self):
        self.channel = Mock()
        self.executor = Mock()
        self.first, self.second = Future(), Future()
        self.executor.submit.side_effect = (self.first, self.second)
        self.worker = bridge.MarketWorker(self.executor)
        self.req = dict(id="one", at=100)
        self.payload = dict(query={"type": "Test Bow"})
        self.assertTrue(self.worker.submit(self.req, self.payload, self.channel, 100))

    def busy(self):
        self.first.set_result({"error": "TRADE_BUSY"})
        self.worker.poll(self.req, self.channel, 100.2)
        self.worker.poll(self.req, self.channel, 102.9)
        self.assertEqual(self.executor.submit.call_count, 1)
        self.channel.reply.assert_not_called()

    def test_busy_retries_the_same_request_once_then_reports_it(self):
        self.busy()
        self.worker.poll(self.req, self.channel, 103)
        self.assertEqual(
            self.executor.submit.call_args_list[0],
            self.executor.submit.call_args_list[1],
        )
        self.second.set_result({"error": "TRADE_BUSY"})
        self.worker.poll(self.req, self.channel, 103.1)
        self.worker.poll(self.req, self.channel, 108)
        self.channel.reply.assert_called_once_with(
            self.req, dict(error="TRADE_BUSY", busyRetry=True)
        )
        self.assertEqual(self.executor.submit.call_count, 2)
        self.assertIsNone(self.worker.active)

    def test_new_item_retires_the_pending_retry(self):
        self.busy()
        self.worker.poll({"id": "new", "at": 101}, self.channel, 102.91)
        self.worker.poll(self.req, self.channel, 104)
        self.assertEqual(self.executor.submit.call_count, 1)
        self.channel.reply.assert_not_called()
        self.assertIsNone(self.worker.active)

    def test_cancel_on_stream_loss(self):
        self.busy()
        self.worker.cancel()
        self.worker.poll(self.req, self.channel, 104)
        self.assertIsNone(self.worker.active)
        self.assertEqual(self.executor.submit.call_count, 1)

    def test_successful_retry_publishes_a_single_annotated_reply(self):
        self.busy()
        self.worker.poll(self.req, self.channel, 103)
        self.second.set_result(complete(2))
        self.worker.poll(self.req, self.channel, 103.4)
        self.channel.reply.assert_called_once_with(
            self.req, dict(complete(2), busyRetry=True)
        )
        self.assertIsNone(self.worker.active)

    def test_aged_out_removed_and_non_lock_failures(self):
        self.first.set_result({"error": "TRADE_BUSY"})
        self.worker.poll(self.req, self.channel, 113.5)
        self.channel.reply.assert_called_once_with(self.req, {"error": "TRADE_BUSY"})
        self.assertIsNone(self.worker.active)
        self.assertTrue(
            self.worker.submit(dict(self.req, at=115), self.payload, self.channel, 115)
        )
        self.second.set_result({"error": "LIMIT", "wait": 6})
        self.worker.poll(dict(self.req, at=115), self.channel, 115.1)
        self.assertEqual(self.worker.limited_until, 121.1)
        self.assertIsNone(self.worker.active)
        self.assertEqual(self.executor.submit.call_count, 2)

    def test_distinct_lock_code(self):
        for conflict in (
            dict(completedSearch={"total": 3}),
            dict(retryAfterSeconds=10),
            dict(bucket="fetch"),
        ):
            failure = dict(error=dict(code="TRADE_BUSY", **conflict))
            result = subprocess.CompletedProcess(
                [], 1, b"", json.dumps(failure).encode()
            )
            with patch.object(bridge.subprocess, "run", return_value=result):
                self.assertEqual(bridge.market(self.payload)["error"], "MARKET")
        for code, expected in [
            ("TRADE_BUSY", "TRADE_BUSY"),
            ("TRADE_RATE_LIMIT", "LIMIT"),
            ("TRADE_LOGIN_REQUIRED", "LOGIN"),
            ("MARKET_CHALLENGE", "CHALLENGE"),
            ("TRADE_STORE_UNAVAILABLE", "MARKET"),
        ]:
            failed = subprocess.CompletedProcess(
                [], 1, b"", json.dumps(dict(error=dict(code=code))).encode()
            )
            with patch.object(bridge.subprocess, "run", return_value=failed):
                self.assertEqual(bridge.market(self.payload)["error"], expected)
