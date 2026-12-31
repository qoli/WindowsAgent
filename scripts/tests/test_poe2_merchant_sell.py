"""Offline sequence preflight, immutable reservation and receipt checks."""

import copy
import json
import sys
import tempfile
import unittest
from datetime import datetime, timezone
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
sys.path[:0] = [
    str(ROOT / "Rules/PathOfExileSteam.exe/Tools"),
    str(ROOT / ".agents/skills/use-windows-pc/scripts"),
]
import poe2_merchant_sell as m
import poe2_merchant as merchant


class Sell(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.rule = dict(
            id=m.RULE,
            generation="a" * 64,
            schemaVersion=7,
            status="matched",
            actions=dict(url=f"/v3/rules/{m.RULE}/actions"),
        )
        self.req = dict(
            capture=dict(
                id="cap_a",
                rule=self.rule,
                profile="native-png",
                width=2560,
                height=1440,
                foreground=dict(executable_name=m.RULE, process_id=7),
                created_at=datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
            ),
            modifier="WIN_AS_CTRL",
            confirmation="LIST_EXACT_STASH_ITEM",
            listings=[
                dict(
                    item=dict(
                        tabIndex=4,
                        tabCount=18,
                        layout="NORMAL",
                        width=1,
                        height=1,
                        row=1,
                        column=i,
                        fingerprint=str(i) * 64,
                    ),
                    price=dict(currency="exalted", amount=3),
                )
                for i in [1, 2]
            ],
        )
        for target, key, value in [
            (merchant, "state_root", self.root),
            (m, "state_root", self.root),
            (m, "check_catalog", (None, None, None)),
        ]:
            p = patch.object(target, key, return_value=value)
            p.start()
            self.addCleanup(p.stop)

    def single(self):
        path = self.root / "stash.json"
        entry = dict(row=7, column=9, width=2, height=4, itemClass="新類別",
                     rarity="新稀有度", name="測試", sections=[[], ["詞綴"]], fingerprint="a"*64)
        page = dict(index=11, layout="NORMAL", result="COMPLETE", items=[entry],
                    unresolved=[], verifiedAt="2026-01-01T00:00:00Z")
        stash = dict(processId=7, tabCount=18, tabs=[page], ruleVersion=dict(generation="b"*64))
        request = dict(item=dict(stash=str(path), tabIndex=11, row=7, column=9),
                       price=dict(amount=1, currency="divine"))
        return path, stash, page, entry, request

    def test_visible_order(self):
        path, stash, page, entry, request = self.single()
        stash["source"] = "VISIBLE_CONTENT"
        page["source"] = "process-memory"
        for key in ["fingerprint", "sections", "itemClass"]:
            del entry[key]
        entry.update(metadataKey="Test/X", baseName="示例", rarity="MAGIC", itemLevel=80,
                     identification="IDENTIFIED", nameSource="POE2WAY_ZH_HANT_EXPLICIT",
                     affixes=[dict(group="explicit", id="Synthetic1", rolls=[4])])
        path.write_text(json.dumps(stash))
        order, _, _, version = m.snapshot_order(request, with_generation=True)
        self.assertEqual(version, "b"*64)
        self.assertNotIn("fingerprint", order["item"])
        self.assertNotIn("name", order["item"]["memoryIdentity"])
        m.prepare(dict(self.req, listings=[order]))
        with patch.object(m, "environment", return_value=(self.req["capture"], "CTRL")), \
                self.assertRaisesRegex(m.StateError, "MERCHANT_VERSION_CHANGED"):
            m.run(request)
        for fault in ["duplicate", "rolls", "source", "missing", "mixed", "no-affixes"]:
            d = copy.deepcopy(stash)
            t = d["tabs"][0]
            if fault == "duplicate":
                t["items"].append(dict(entry, row=6))
            elif fault == "no-affixes":
                del t["items"][0]["affixes"]
            elif fault == "rolls":
                t["items"][0]["affixes"][0]["rolls"] = [False]
            elif fault == "source":
                t["source"] = "resident-wgc"
            elif fault == "mixed":
                t["items"][0]["fingerprint"] = "a"*64
            else:
                t["items"][0]["identification"] = "UNKNOWN"
            path.write_text(json.dumps(d))
            with self.subTest(fault=fault), self.assertRaisesRegex(m.StateError, "MERCHANT_"):
                m.snapshot_order(request)

    def test_visible_records_by_position(self):
        path, stash, page, entry, request = self.single()
        stash["source"] = "VISIBLE_CONTENT"
        page["source"] = "process-memory"
        for fields in [dict(identification="IDENTIFIED", rarity="NORMAL", itemLevel=8),
                       dict(identification="IDENTIFIED", rarity="FUTURE", itemLevel=80,
                            affixes=[dict(group="implicit", id="Example", rolls=[])]),
                       dict(identification="UNKNOWN", stackCount=10),
                       dict(identification="UNKNOWN")]:
            item = dict(metadataKey="Test/X", baseName="示例", width=1, height=1, **fields)
            page["items"] = [dict(item, row=7, column=c) for c in [9, 10]]
            path.write_text(json.dumps(stash))
            orders = [m.snapshot_order(dict(request, item=dict(request["item"], column=c)))[0]
                      for c in [9, 10]]
            for order in orders:
                self.assertEqual(order["item"]["memoryIdentity"], dict(fields, metadataKey="Test/X", baseName="示例"))
            m.prepare(dict(self.req, listings=orders))
            with self.assertRaisesRegex(m.StateError, "MERCHANT_DUPLICATE"):
                m.prepare(dict(self.req, listings=orders[:1]*2))
        for invalid in [dict(stackCount=0), dict(stackCount=True), dict(itemLevel=4),
                        dict(metadataKey=""), dict(baseName=""), dict(affixes=[])]:
            with self.assertRaisesRegex(m.StateError, "MERCHANT_MEMORY_IDENTITY"):
                m.validate_identity(dict({"metadataKey":"Test", "baseName":"Sample", "identification":"UNKNOWN"}, **invalid))

    def test_single_snapshot(self):
        path, stash, page, entry, request = self.single()
        path.write_text(json.dumps(stash))
        cap = dict(self.req["capture"], created_at="2026-02-01T00:00:00Z")
        with patch.object(m, "environment", return_value=(cap, "WIN_AS_CTRL")), \
                patch.object(m.stream, "invoke", side_effect=self.invoke) as post:
            m.run(request)
            action, args = post.call_args.args
            self.assertEqual(action, m.SELL)
            self.assertEqual(args["modifier"], "WIN_AS_CTRL")
            self.assertTrue(args["preserveBag"])
            self.assertEqual(args["price"], request["price"])
            self.assertEqual(args["item"], dict(row=7, column=9, width=2, height=4,
                             tabIndex=11, tabCount=18, layout="NORMAL", fingerprint=entry["fingerprint"]))
            self.assertEqual(post.call_args.kwargs["reviewed_rule"], self.rule)
            cap["id"] = "new_capture"
            with self.assertRaisesRegex(m.StateError, "ALREADY_RESERVED"):
                m.run(request)
            self.assertEqual(post.call_count, 1)

    def test_single_snapshot_evidence(self):
        for fault in ("guild", "overlap", "ambiguous", "gap", "no-copy", "wrong", "bounds",
                      "missing", "stale", "pid", "note", "price", "symlink"):
            path, stash, page, entry, request = self.single()
            cap = dict(self.req["capture"], created_at="2026-02-01T00:00:00Z")
            if fault == "guild":
                stash["stashKind"] = "GUILD"
            elif fault == "overlap":
                page["items"].append(dict(entry, row=8))
            elif fault == "ambiguous":
                stash["tabs"].append(page)
            elif fault == "gap":
                page["unresolved"].append(dict(row=10, column=10))
            elif fault == "no-copy":
                entry["copy"] = "NO_UPDATE"
            elif fault == "wrong":
                request["item"]["fingerprint"] = "c"*64
            elif fault == "bounds":
                entry["height"] = 5
            elif fault == "missing":
                del entry["width"]
            elif fault == "stale":
                cap["created_at"] = page["verifiedAt"]
            elif fault == "pid":
                stash["processId"] = 8
            elif fault == "note":
                entry["sections"].append(["Note: ~b/o 1 divine"])
            elif fault == "price":
                request["price"]["amount"] = 0
            elif fault == "symlink":
                link = self.root / "linked.json"
                link.symlink_to(path)
                request["item"]["stash"] = str(link)
            path.write_text(json.dumps(stash))
            with self.subTest(fault=fault), patch.object(m, "environment", return_value=(cap, "CTRL")), \
                    patch.object(m.stream, "invoke") as post, self.assertRaises(m.StateError):
                m.run(request)
            post.assert_not_called()

    def test_partial_disjoint(self):
        path, stash, page, entry, request = self.single()
        page.update(result="PARTIAL", unresolved=[dict(row=2, column=4)])
        entry.update(width=1, height=3)
        path.write_text(json.dumps(stash))
        self.assertEqual(m.snapshot_order(request)[0]["item"]["width"], 1)

    def test_preserved_quick_sequence(self):
        self.req["preserveBag"] = True
        orders = self.req["listings"]
        orders.append(copy.deepcopy(orders[0]))
        orders[2]["item"].update(column=3, width=2, fingerprint="3"*64)
        prices = [("divine", 5), ("chaos", 50), ("divine", 2)]
        for order, (currency, amount) in zip(orders, prices):
            order["price"] = dict(currency=currency, amount=amount)
        steps, _, _ = m.prepare(self.req)
        self.assertEqual([(s["inputs"]["item"], s["inputs"]["price"]) for s in steps],
                         [(o["item"], o["price"]) for o in orders])
        self.assertTrue(all(s["inputs"]["preserveBag"] for s in steps))

    def test_prices(self):
        first, second = self.req["listings"]
        first["price"] = dict(currency="chaos", amount=1)
        second["price"] = dict(currency="divine", amount=150)
        steps, _, _ = m.prepare(self.req)
        self.assertEqual([step["inputs"]["price"] for step in steps], [first["price"], second["price"]])
        for amount in [0, True, 1.5, 10000]:
            second["price"]["amount"] = amount
            with self.assertRaises(m.StateError):
                m.prepare(self.req)
        second["price"] = dict(currency="unknown", amount=1)
        with self.assertRaises(m.StateError):
            m.prepare(self.req)

    def test_quick_belt_and_body(self):
        self.req["listings"][0]["item"].update(width=2, height=1, row=12)
        self.req["listings"][1]["item"].update(width=2, height=3, row=4, column=5)
        steps, _, _ = m.prepare(self.req)
        self.assertEqual([s["inputs"]["item"]["height"] for s in steps], [1, 3])

    def test_quick_bow(self):
        item = self.req["listings"][0]["item"]
        item.update(width=2, height=4, row=9, column=6)
        steps, _, _ = m.prepare(self.req)
        self.assertEqual(steps[0]["inputs"]["item"], item)
        for changes in (dict(row=10), dict(width=3), dict(height=5)):
            request = copy.deepcopy(self.req)
            request["listings"][0]["item"].update(changes)
            with self.assertRaises(m.StateError):
                m.prepare(request)

    def test_preflight(self):
        for changes in [
            dict(tabIndex=19),
            dict(width=2, column=12),
            dict(column=1),
            dict(fingerprint="1" * 64),
            dict(layout="QUAD"),
            dict(tabCount=17),
        ]:
            request = copy.deepcopy(self.req)
            request["listings"][1]["item"].update(changes)
            with self.assertRaises(m.StateError):
                m.prepare(request)
        with self.assertRaises(m.StateError):
            m.prepare(dict(self.req, confirmation="NO"))

    def test_lost_response_and_new_capture(self):
        with (
            patch.object(m, "sequence_catalog"),
            patch.object(m.stream, "invoke", side_effect=OSError()) as post,
        ):
            with self.assertRaises(OSError):
                m.run(self.req)
            with self.assertRaisesRegex(m.StateError, "LIST_ALREADY_RESERVED"):
                m.run(self.req)
            self.assertEqual(post.call_count, 1)
            self.req["capture"]["id"] = "cap_b"
            with self.assertRaises(OSError):
                m.run(self.req)
            self.assertEqual(post.call_count, 2)

    def invoke(self, action, inputs, *, reviewed_rule, on_event, on_accepted):
        ref = getattr(self, "invocation", "act_test")
        on_accepted(ref, 10, reviewed_rule)
        steps = (
            inputs["steps"] if action == m.stream.SEQUENCE else [dict(inputs=inputs)]
        )
        for index, step in enumerate(steps, 1):
            args = step["inputs"]
            out = dict(
                processId=7,
                source="resident-wgc",
                item=args["item"],
                price=args["price"],
                result="SUBMITTED",
                bag="RESTORED" if args.get("preserveBag") else "EMPTY",
                panel="HUD",
            )
            if len(steps) > 1:
                on_event(
                    dict(
                        type="action.sequence.child.output",
                        payload=dict(actionId=m.SELL, output=out, step=index),
                    ),
                    ref,
                )
                if getattr(self, "fail_after_first", False) is True:
                    on_event(dict(type="action.failed", payload={}), ref)
                    raise m.agent.ClientError("step failed")
        if len(steps) > 1:
            out = dict(completedSteps=len(steps), totalSteps=len(steps))
        on_event(dict(type="action.completed", payload=dict(output=out)), ref)
        return dict(output=out)

    def test_preserve(self):
        self.req["preserveBag"] = True
        with patch.object(m, "sequence_catalog"), patch.object(m.stream, "invoke", side_effect=self.invoke) as post:
            for count in (2, 1):
                self.invocation = f"act_preserve_{count}"
                self.req["listings"] = self.req["listings"][:count]
                self.assertEqual(len(m.run(self.req)["listings"]), count)
                payload = post.call_args.args[1]
                steps = payload["steps"] if count > 1 else [dict(inputs=payload)]
                for step in steps:
                    self.assertIs(step["inputs"]["preserveBag"], True)
                    with self.assertRaisesRegex(m.StateError, "MERCHANT_POSTCONDITION"):
                        m.validate_output(dict(result="SUBMITTED", bag="EMPTY"), step)
        for value in (1, "true", None):
            self.req["preserveBag"] = value
            with self.assertRaisesRegex(m.StateError, "MERCHANT_BAG_POLICY"):
                m.prepare(self.req)

    def test_one(self):
        self.req["listings"].pop()
        with patch.object(m.stream, "invoke", side_effect=self.invoke) as post:
            self.assertEqual(len(m.run(self.req)["listings"]), 1)
            self.assertEqual(post.call_args.args[0], m.SELL)

    def test_batch(self):
        with (
            patch.object(m, "sequence_catalog"),
            patch.object(m.stream, "invoke", side_effect=self.invoke) as post,
        ):
            self.assertEqual(len(m.run(self.req)["listings"]), 2)
            self.assertEqual(post.call_args.args[0], m.stream.SEQUENCE)

    def test_partial(self):
        self.fail_after_first = True
        with (
            patch.object(m, "sequence_catalog"),
            patch.object(m.stream, "invoke", side_effect=self.invoke),
        ):
            with self.assertRaises(m.agent.ClientError):
                m.run(self.req)
        lines = (
            (self.root / "merchant-reservations/act_test.jsonl")
            .read_text()
            .splitlines()
        )
        self.assertEqual(json.loads(lines[1])["step"], 1)
        self.assertEqual(
            json.loads(lines[-1]), dict(terminal="action.failed", completed=1)
        )

    def test_sequence_transport(self):
        steps, rule, _ = m.prepare(self.req)
        expected = dict(id=m.RULE, generation=rule["generation"])
        ref = "act_order"
        path = "/v1/action-invocations/" + ref
        runtime = m.stream.SEQUENCE_RUNTIME
        accepted = dict(
            actionId=m.stream.SEQUENCE,
            ruleId=m.RULE,
            invocationId=ref,
            runtime=runtime,
            ruleVersion=expected,
            watch=dict(afterCursor=10, url=path + "/events?after=10"),
            stop=dict(method="POST", url=path + "/stop"),
        )
        output = dict(schemaVersion=1, completedSteps=2, totalSteps=2)
        report = dict(accepted, state="COMPLETED", output=output)
        base = dict(
            sessionId=ref,
            correlationId=ref,
            source=dict(moduleId=m.stream.SEQUENCE, instanceId=ref, runtime=runtime),
        )
        events = [
            dict(base, sequence=11, eventId="a", type="action.started", payload={}),
            dict(
                base,
                sequence=12,
                eventId="b",
                causationId="a",
                type="action.completed",
                payload=dict(state="COMPLETED", output=output),
            ),
        ]
        with (
            patch.object(m.stream, "connection", return_value=(None, "fixture")),
            patch.object(m.stream, "precondition", return_value=expected),
            patch.object(m.agent, "request") as http,
            patch.object(m.agent, "read_json", side_effect=[accepted, report]),
        ):
            response = http.return_value.__enter__.return_value
            response.status = 202
            response.headers = {"Location": path}
            response.__iter__.return_value = [json.dumps(e) for e in events]
            self.assertEqual(
                m.stream.invoke(
                    m.stream.SEQUENCE, dict(steps=steps), reviewed_rule=rule
                ),
                report,
            )
            self.assertEqual(
                http.call_args_list[0].args[2], "fixture/v1/action-sequences/invoke"
            )
            self.assertEqual(
                http.call_args_list[0].args[-1],
                dict(steps=steps, ruleId=m.RULE, expectedRule=expected),
            )
            self.assertEqual(
                [c.args[1] for c in http.call_args_list], ["POST", "GET", "GET"]
            )
