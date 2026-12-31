"""Offline merchant receipt, authorization and one-shot transport tests."""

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
import poe2_merchant as m


class Merchant(unittest.TestCase):
    def setUp(self):
        self.now = datetime.now(timezone.utc)
        self.version = dict(generation="a" * 64)
        self.cap = dict(rule=self.version, foreground=dict(process_id=7))
        self.item = dict(
            inventoryRow=2, inventoryColumn=2, width=2, height=3, fingerprint="b" * 64
        )
        self.plan = dict(
            item=self.item,
            target=dict(row=1, column=5, tab="6"),
            price=dict(currency="exalted", amount=2),
            auditInvocationId="act_audit",
        )
        base = dict(source="resident-wgc", processId=7, modifier="CTRL")
        self.rows = {
            "act_audit": dict(
                **base,
                verifiedAt=self.stamp(90),
                items=[dict(self.item, rarity="稀有")],
                result="COMPLETE", unresolved=[], soleItem=True,
                cells=["OCCUPIED" if i // 12 in (1, 2, 3) and i % 12 in (1, 2) else "EMPTY" for i in range(60)],
            ),
            "act_preview": dict(
                **base,
                **self.plan,
                mode="PREVIEW",
                result="PLANNED",
                verifiedAt=self.stamp(30),
            ),
        }
        receipts = patch.object(
            m.stream,
            "result",
            side_effect=lambda action, ref: dict(
                state="COMPLETED", output=self.rows[ref], ruleVersion=self.version
            ),
        )
        receipts.start()
        self.addCleanup(receipts.stop)

    def stamp(self, seconds):
        return datetime.fromtimestamp(
            self.now.timestamp() - seconds, timezone.utc
        ).strftime("%Y-%m-%dT%H:%M:%SZ")

    def request(self, **changes):
        inputs = dict(
            self.plan,
            previewInvocationId="act_preview",
            confirmation="LIST_ONE_FOR_EXALTED",
        )
        inputs.update(changes)
        return dict(capture=self.cap, mode="APPLY", inputs=inputs)

    def test_handoff(self):
        args, ver = m.prepare(
            dict(capture=self.cap, mode="PREVIEW", inputs=self.plan), self.now
        )
        self.assertIsNone(ver)
        self.assertEqual(args["modifier"], "CTRL")
        args, ver = m.prepare(self.request(), self.now)
        self.assertEqual(ver, self.version)
        self.assertEqual(args["reviewedAt"], self.stamp(30))

    def test_general_price_approval(self):
        for currency, amount in [("chaos", 1), ("divine", 150), ("exalted", 9999)]:
            self.plan["price"].update(currency=currency, amount=amount)
            args, _ = m.prepare(self.request(confirmation="LIST_ONE_AT_PRICE"), self.now)
            self.assertEqual(args["price"], self.plan["price"])
            if currency != "exalted":
                with self.assertRaises(m.StateError):
                    m.prepare(self.request(), self.now)
            with self.assertRaises(m.StateError):
                m.prepare(self.request(confirmation="LIST_ONE_AT_PRICE",
                                       price=dict(currency=currency, amount=2)), self.now)

    def test_refuse_substitutions(self):
        for change in [
            dict(confirmation="YES"),
            dict(target=dict(self.plan["target"], column=6)),
            dict(item=dict(self.item, fingerprint="c" * 64)),
            dict(item=dict(self.item, inventoryRow=4)),
            dict(target=dict(row=11, column=1, tab="6")),
            dict(price=dict(currency="divine", amount=2)),
            *[
                dict(price=dict(currency="exalted", amount=v))
                for v in [True, 1, 2.0, 4, 0]
            ],
        ]:
            with self.subTest(change=change), self.assertRaises(m.StateError):
                m.prepare(self.request(**change), self.now)

    def test_unique_rarity(self):
        item = self.rows["act_audit"]["items"][0]
        item["rarity"] = "傳奇"
        m.prepare(self.request(), self.now)
        item["rarity"] = "魔法"
        m.prepare(self.request(), self.now)

    def test_small_listing(self):
        self.item.update(width=1, height=1, inventoryColumn=12, inventoryRow=5)
        self.plan["target"].update(row=12, column=12)
        self.plan["price"]["amount"] = 3
        audit = self.rows["act_audit"]
        audit["cells"] = ["EMPTY"] * 59 + ["OCCUPIED"]
        for kind in ("戒指", "項鍊", "珠寶"):
            audit["items"] = [dict(self.item, itemClass=kind, rarity="傳奇")]
            self.assertEqual(m.prepare(self.request(), self.now)[0]["price"]["amount"], 3)
        audit["items"][0]["itemClass"] = "通貨"
        m.prepare(self.request(), self.now)

    def test_verified_rectangle(self):
        audit = self.rows["act_audit"]
        self.item.update(inventoryRow=1, inventoryColumn=1)
        audit["items"] = [dict(self.item, rarity="傳奇", name="幽暗之衣")]
        audit["cells"] = ["OCCUPIED" if i in (0, 1, 12, 13, 24) else "EMPTY" for i in range(60)]
        audit["cells"][25] = "UNKNOWN"
        m.prepare(self.request(), self.now)
        with patch.dict(audit, soleItem=False), self.assertRaisesRegex(m.StateError, "LIST_BAG_NOT_SINGLE"):
            m.prepare(self.request(), self.now)
        audit["items"][0]["fingerprint"] = "e" * 64
        with self.assertRaisesRegex(m.StateError, "LIST_AUDIT_MISMATCH"):
            m.prepare(self.request(), self.now)

    def test_single_item_only(self):
        audit = self.rows["act_audit"]
        for change in (dict(result="PARTIAL"), dict(unresolved=[{}]),
                       dict(items=audit["items"] * 2), dict(soleItem=False, cells=audit["cells"][:-1] + ["UNKNOWN"]),
                       dict(soleItem=False, cells=audit["cells"][:-1] + ["OCCUPIED"])):
            with patch.dict(audit, change), self.assertRaisesRegex(m.StateError, "LIST_BAG_NOT_SINGLE"):
                m.prepare(self.request(), self.now)

    def test_stale(self):
        self.rows["act_preview"]["verifiedAt"] = self.stamp(121)
        with self.assertRaisesRegex(m.StateError, "LIST_STALE"):
            m.prepare(self.request(), self.now)

    def test_lost_response_never_reposts(self):
        with (
            tempfile.TemporaryDirectory() as root,
            patch.object(m, "state_root", return_value=Path(root)),
            patch.object(
                m,
                "bind_capture",
                return_value=(
                    m.ACTION,
                    dict(self.request()["inputs"], mode="APPLY"),
                    self.version,
                    self.now,
                ),
            ),
            patch.object(m, "check_catalog"),
            patch.object(m.stream, "invoke", side_effect=OSError()) as invoke,
        ):
            with self.assertRaises(OSError):
                m.run(self.request())
            with self.assertRaisesRegex(m.StateError, "LIST_ALREADY_RESERVED"):
                m.run(self.request())
            self.assertEqual(invoke.call_count, 1)

    def test_confirm_editor_history(self):
        req = self.request(
            failedInvocationId="act_failed", confirmation="CONFIRM_OPEN_EDITOR"
        )
        req["mode"] = "CONFIRM_EDITOR"
        self.cap.update(created_at=self.stamp(0), rule=dict(generation="d" * 64))
        audit = self.rows["act_audit"]
        audit["items"][0].update(
            itemClass="頭部", name="護冠", sections=[["天冠"], ["護甲: 20"]]
        )
        audit["cells"] = [
            "OCCUPIED" if i // 12 in (1, 2, 3) and i % 12 in (1, 2) else "EMPTY"
            for i in range(60)
        ]
        failure = dict(
            state="FAILED",
            error="fail: LIST_EXPIRED_DIGIT_PENDING",
            ruleVersion=self.version,
            watch=dict(afterCursor=10),
        )
        events = [
            dict(
                type="action.poe2.merchant-list",
                payload=dict(
                    self.plan,
                    phase=phase,
                    modifier="CTRL",
                    capturedAt=self.stamp(20 - i),
                ),
            )
            for i, phase in enumerate(
                ["CHECK", "PICK_PENDING", "PLACE_PENDING", "DIGIT_PENDING"]
            )
        ]
        events.append(dict(type="action.failed", payload=dict(error=failure["error"])))
        original = m.stream.result.side_effect
        m.stream.result.side_effect = (
            lambda action, ref: failure
            if ref == "act_failed"
            else original(action, ref)
        )
        with patch.object(
            m.stream,
            "read_history",
            side_effect=lambda a, r, c, v, f: [f(e, r) for e in events],
        ):
            args, version = m.prepare(req, self.now)
            self.assertIsNone(version)
            self.assertEqual(args["bagAfter"], ["EMPTY"] * 60)
            self.assertEqual(args["sourceItem"]["fields"], ["頭部", "稀有", "護冠"])
            events[-2]["payload"]["phase"] = "CONFIRM_PENDING"
            with self.assertRaisesRegex(m.StateError, "LIST_EDITOR_HISTORY"):
                m.prepare(req, self.now)
            failure["error"] = "fail: LIST_EDITOR_EXPECTED_FOCUSED_GOT_UNKNOWN"
            events[-1]["payload"]["error"] = failure["error"]
            events[-2]["payload"]["phase"] = "DIGIT_PENDING"
            with self.assertRaisesRegex(m.StateError, "LIST_EDITOR_HISTORY"):
                m.prepare(req, self.now)
            del events[-2]
            self.assertEqual(m.prepare(req, self.now)[0]["bagAfter"], ["EMPTY"]*60)
            failure["error"] = "fail: LIST_OCR_ITEM"
            events[-1]["payload"]["error"] = failure["error"]
            with self.assertRaisesRegex(m.StateError, "LIST_EDITOR_HISTORY"):
                m.prepare(req, self.now)
            events.insert(-1, dict(type="action.poe2.merchant-ocr",
                                   payload=dict(region="EDITOR", capturedAt=self.stamp(15))))
            self.assertEqual(m.prepare(req, self.now)[0]["bagAfter"], ["EMPTY"] * 60)
            for phase in ("DIGIT_PENDING", "CONFIRM_PENDING"):
                events.insert(-1, dict(type="action.poe2.merchant-list",
                                       payload=dict(events[2]["payload"], phase=phase)))
                with self.assertRaisesRegex(m.StateError, "LIST_EDITOR_HISTORY"):
                    m.prepare(req, self.now)
                del events[-2]
            events[-2]["payload"]["region"] = "SHOP"
            with self.assertRaisesRegex(m.StateError, "LIST_EDITOR_HISTORY"):
                m.prepare(req, self.now)
            failure["error"] = "fail: LIST_EXPIRED_CONFIRM_PENDING"
            with self.assertRaisesRegex(m.StateError, "LIST_NOT_PRE_KEY"):
                m.prepare(req, self.now)

    def test_sequence_prekey_tall(self):
        ref = "act_parent"
        old = dict(generation="c" * 64, packageSha256="d" * 64)
        sell = "poe2/merchant-sell"
        step = dict(step=1, totalSteps=2, actionId=sell, childExecutionId="act_child")
        req = self.quick()
        item = dict(self.item, height=4, inventoryRow=1, inventoryColumn=1)
        price = dict(currency="divine", amount=3)
        req["inputs"] = dict(
            item=item, price=price, confirmation="CONFIRM_QUICK_EDITOR", failedSequenceId=ref
        )
        baseline = ["EMPTY"] * 56 + ["OCCUPIED"] * 4
        occupied = ["OCCUPIED" if i < 48 and i % 12 < 2 else v for i, v in enumerate(baseline)]
        common = dict(processId=7, source="resident-wgc", modifier="CTRL")
        move = dict(
            common,
            result="VERIFIED",
            verified=1,
            mode="WITHDRAW",
            schemaVersion=1,
            items=[dict(item)],
            bagBaseline=baseline,
            verifiedAt=self.stamp(90),
        )
        target = dict(item, name="test", rarity="test", itemClass="test", sections=[["base"], ["mod"]])
        audit = dict(
            common,
            result="COMPLETE",
            unresolved=[],
            soleItem=False,
            occupancy=occupied,
            items=[target],
            verifiedAt=self.stamp(60),
        )
        error = "fail: LIST_EDITOR_EXPECTED_FOCUSED_GOT_UNKNOWN"
        report = dict(
            state="FAILED",
            error="child Action " + m.ACTION + " failed: " + error,
            ruleVersion=old,
            watch=dict(afterCursor=1),
        )
        events = [
            dict(type="action.started", payload=dict(ruleVersion=old, actionId=m.stream.SEQUENCE)),
            dict(type="action.sequence.step.started", payload=dict(step, ruleVersion=old)),
        ]

        def emit(kind, payload):
            events.append(
                dict(type="action.sequence.child.event", payload=dict(step, type=kind, payload=payload))
            )

        def phase(name, seconds):
            emit(
                "action.poe2.merchant-sell",
                dict(phase=name, price=price, capturedAt=self.stamp(seconds)),
            )

        def child(action, output):
            tag = dict(actionId=action, childExecutionId="child_" + action)
            emit("action.child.started", dict(tag, ruleVersion=dict(old)))
            emit("action.child.completed", dict(tag, output=output))

        phase("STASH", 110)
        phase("WITHDRAW_PENDING", 100)
        child("poe2/stash-withdraw", move)
        phase("WITHDRAWN", 90)
        phase("STASH_CLOSED", 80)
        phase("SHOP", 70)
        child(m.AUDIT, audit)
        phase("AUDITED", 60)
        phase("APPLY_PENDING", 60)
        tag = dict(actionId=m.ACTION, childExecutionId="child_final")
        emit("action.child.started", dict(tag, ruleVersion=dict(old)))
        for name, seconds in (("CHECK", 55), ("QUICK_CLICK_PENDING", 50)):
            click = dict(
                quick=True,
                phase=name,
                price=dict(price),
                item=dict(item),
                capturedAt=self.stamp(seconds),
                inlineAuditAt=audit["verifiedAt"],
                modifier="CTRL",
            )
            emit("action.child.event", dict(tag, type="action.poe2.merchant-list", payload=click))
        boxes = [
            dict(
                text=text,
                recognitionConfidence=0.99,
                detectionConfidence=0.91,
                points=[dict(x=x - 10, y=307), dict(x=x + 10, y=327)],
            )
            for x, text in [(126, "崇高石"), (393, "列出物品")]
        ]
        editor = dict(region="EDITOR_TALL", capturedAt=self.stamp(45), regions=boxes)
        emit("action.child.event", dict(tag, type="action.poe2.merchant-ocr", payload=editor))
        emit("action.child.failed", dict(tag, error=error))
        events.append(
            dict(type="action.failed", payload=dict(error=report["error"]), observedAt=self.stamp(40))
        )

        def history(*args):
            for e in events:
                args[-1](e, ref)

        with (
            patch.object(m.stream, "result", return_value=report),
            patch.object(m.stream, "read_history", side_effect=history),
        ):
            out, _ = m.prepare(req, self.now)
            self.assertEqual(
                (out["failedInvocationId"], out["originalCurrency"], out["bagBaseline"]),
                (ref, "exalted", baseline),
            )
            for obj, key, value in (
                (click, "phase", "DIGIT_PENDING"),
                (click, "price", dict(price, amount=4)),
                (audit, "processId", 8),
                (audit, "result", "PARTIAL"),
                (move, "verified", 0),
                (target, "fingerprint", "c" * 64),
                (baseline, 0, "OCCUPIED"),
                (occupied, 59, "EMPTY"),
                (events[-3]["payload"], "step", 2),
                (events[-3]["payload"]["payload"], "childExecutionId", "other"),
                (events[-6]["payload"]["payload"]["ruleVersion"], "generation", "a" * 64),
                (editor, "region", "EDITOR"),
                (boxes[1], "text", "other"),
                (audit, "verifiedAt", self.stamp(3800)),
                (audit, "items", [target, target]),
            ):
                original = obj[key]
                obj[key] = value
                with self.assertRaises(m.StateError, msg=key):
                    m.prepare(req, self.now)
                obj[key] = original
            events.insert(-2, events[-4])
            with self.assertRaises(m.StateError):
                m.prepare(req, self.now)
            events.pop(-3)
            with (
                tempfile.TemporaryDirectory() as root,
                patch.object(m, "state_root", return_value=Path(root)),
                patch.object(m, "check_catalog"),
                patch.object(m.stream, "invoke", side_effect=m.StateError("lost")) as invoke,
            ):
                for code in ("lost", "LIST_ALREADY_RESERVED"):
                    with self.assertRaisesRegex(m.StateError, code):
                        m.run(req)
                self.assertEqual(invoke.call_count, 1)

    def quick(self, **change):
        rule = "PathOfExileSteam.exe"
        cap = dict(
            created_at=self.stamp(2), profile="native-png", width=2560, height=1440,
            foreground=dict(process_id=7, executable_name=rule),
            rule=dict(self.version, id=rule, status="matched", schemaVersion=7,
                      actions=dict(url=f"/v3/rules/{rule}/actions")),
        )
        args = dict(auditInvocationId="act_audit", item=self.item,
                    confirmation="QUICK_LIST_AT_PRICE", price=self.plan["price"])
        return dict(capture=cap, mode="QUICK", inputs=dict(args, **change))

    def test_quick_uses_geometry_and_identity(self):
        self.item.update(inventoryRow=1, inventoryColumn=1)
        for width in (1, 2):
            for height in range(1, 5):
                self.item.update(width=width, height=height)
                entry = dict(self.item, itemClass="未知類別", rarity="普通", name="測試", sections=[[], ["描述"]])
                self.rows["act_audit"]["items"] = [entry]
                self.assertEqual(m.prepare(self.quick(), self.now)[0]["item"], self.item)
                entry["fingerprint"] = "f" * 64
                with self.assertRaisesRegex(m.StateError, "LIST_AUDIT_MISMATCH"):
                    m.prepare(self.quick(), self.now)

    def test_quick_audit_only(self):
        for currency, amount in [("chaos", 1), ("exalted", 1), ("divine", 123)]:
            req = self.quick(price=dict(currency=currency, amount=amount))
            args, version = m.prepare(req, self.now)
            self.assertIsNone(version)
            self.assertEqual(args, dict(
                mode="QUICK", modifier="CTRL", inlineAuditAt=self.stamp(90),
                item=self.item, price=req["inputs"]["price"], confirmation="QUICK_LIST_AT_PRICE",
            ))
        for change in (
            dict(item=dict(self.item, fingerprint="c"*64)), dict(confirmation="LIST_ONE_AT_PRICE"),
            dict(target=self.plan["target"]), dict(inlineAuditAt=self.stamp(1)),
            dict(previewInvocationId="act_preview"), dict(price=dict(currency="chaos", amount=True)),
        ):
            with self.assertRaises(m.StateError):
                m.prepare(self.quick(**change), self.now)
        for change in (dict(verifiedAt=self.stamp(1)), dict(processId=8), dict(soleItem=False),
                       dict(result="PARTIAL"), dict(unresolved=[{}]), dict(verifiedAt=self.stamp(601))):
            with patch.dict(self.rows["act_audit"], change), self.assertRaises(m.StateError):
                m.prepare(self.quick(), self.now)

    def test_verified_delivery_recovery(self):
        from copy import deepcopy
        audit = self.rows["act_audit"]
        audit.update(soleItem=False, occupancy=list(audit["cells"]))
        audit["occupancy"][58:] = ["OCCUPIED"] * 2
        audit["items"].extend(dict(fingerprint=c * 64) for c in "cd")
        base = ["EMPTY"] * 58 + ["OCCUPIED"] * 2
        old = dict(generation="e"*64)
        move = dict(schemaVersion=1, source="resident-wgc", processId=7, modifier="CTRL", items=[self.item],
                    verifiedAt=self.stamp(180), mode="WITHDRAW", verified=1, result="VERIFIED",
                    bagBaseline=base)
        sell = "poe2/merchant-sell"
        report = dict(state="FAILED", ruleVersion=old, watch=dict(afterCursor=1), error="route")
        step = dict(step=1, actionId=sell, childExecutionId="act_child")
        body = [dict(type="action.poe2.merchant-sell", payload=dict(
            phase=p, price=self.plan["price"], capturedAt=self.stamp(180)))
            for p in ("STASH", "WITHDRAW_PENDING", "WITHDRAWN", "STASH_CLOSED")]
        body.insert(2, dict(type="action.child.completed",
                            payload=dict(actionId="poe2/stash-withdraw", childExecutionId="child_a", output=move)))
        body.insert(2, dict(type="action.child.started", payload=dict(
            actionId="poe2/stash-withdraw", childExecutionId="child_a", ruleVersion=old)))
        body.append(dict(type="action.child.failed", payload=dict(actionId="poe2/merchant-route")))

        def history(action, ref, cursor, version, callback):
            callback(dict(type="action.started", payload=dict(actionId=action, ruleVersion=old)), ref)
            if action == m.stream.SEQUENCE:
                callback(dict(type="action.sequence.step.started",
                              payload=dict(step, ruleVersion=old)), ref)
            for event in body:
                if action == m.stream.SEQUENCE:
                    event = dict(type="action.sequence.child.event", payload=dict(step, **event))
                callback(event, ref)
            callback(dict(type="action.failed", payload=dict(error="route"), observedAt=self.stamp(160)), ref)

        def result(action, ref):
            if action == m.AUDIT:
                return dict(state="COMPLETED", output=audit, ruleVersion=self.version)
            return report

        req = self.quick(failedSequenceId="act_batch")
        with (patch.object(m.stream, "result", side_effect=result),
              patch.object(m.stream, "read_history", side_effect=history)):
            for request in (req, self.quick(failedSellId="act_single")):
                inputs, _ = m.prepare(request, self.now)
                self.assertEqual(inputs["bagBaseline"], base)
                self.assertNotIn("failedSequenceId", inputs)
                self.assertNotIn("failedSellId", inputs)
            for obj, key, value in (
                (body[5]["payload"], "phase", "APPLY_PENDING"),
                (body[2]["payload"], "ruleVersion", self.version),
                (body[2]["payload"], "childExecutionId", "child_other"),
                (move, "schemaVersion", 2),
                (req["capture"]["rule"], "generation", "c"*64),
                (move, "bagBaseline", ["UNKNOWN"] + base[1:]),
                (move, "items", [dict(self.item, width=1)]),
                (move, "processId", 8), (move, "result", "PENDING"),
                (audit, "occupancy", audit["occupancy"][:-1]+["EMPTY"]),
                (audit, "items", audit["items"] + [audit["items"][0]]),
                (audit, "verifiedAt", self.stamp(200)),
                (report, "ruleVersion", dict(generation="d"*64)),
                (req["inputs"], "price", dict(currency="divine", amount=5)),
            ):
                saved = obj[key]
                obj[key] = value
                with self.assertRaises(m.StateError, msg=key):
                    m.prepare(req, self.now)
                obj[key] = saved
            with (tempfile.TemporaryDirectory() as root,
                  patch.object(m, "state_root", return_value=Path(root)),
                  patch.object(m, "check_catalog"),
                  patch.object(m.stream, "invoke", side_effect=OSError("lost")) as invoke):
                with self.assertRaises(OSError):
                    m.run(req)
                new = deepcopy(req)
                new["inputs"]["auditInvocationId"] = "act_another"
                with self.assertRaisesRegex(m.StateError, "LIST_ALREADY_RESERVED"):
                    m.run(new)
                self.assertEqual(invoke.call_count, 1)
                self.assertEqual(invoke.call_args.args[0], m.ACTION)

    def test_open_quick_editor(self):
        audit = self.rows["act_audit"]
        audit["items"][0].update(itemClass="鞋子", name="name", sections=[["base"], ["mod"]])
        req = self.quick(failedInvocationId="act_open", confirmation="CONFIRM_QUICK_EDITOR")
        req["capture"]["rule"]["generation"] = "e"*64
        error = "fail: LIST_EDITOR_EXPECTED_FOCUSED_GOT_UNKNOWN"
        report = dict(state="FAILED", ruleVersion=self.version, error=error, watch=dict(afterCursor=1))
        plan = dict(quick=True, price=self.plan["price"], item=self.item,
                    inlineAuditAt=audit["verifiedAt"], modifier="CTRL")
        label = dict(points=[dict(x=126, y=341)], recognitionConfidence=.99,
                     detectionConfidence=.92, text="崇高石")
        events = [
            dict(type="action.started", payload=dict(ruleVersion=self.version, actionId=m.ACTION)),
            dict(type="action.poe2.merchant-list", payload=dict(plan, phase="CHECK", capturedAt=self.stamp(70))),
            dict(type="action.poe2.merchant-list", payload=dict(plan, phase="QUICK_CLICK_PENDING", capturedAt=self.stamp(60))),
            dict(type="action.poe2.merchant-ocr", payload=dict(region="EDITOR", regions=[label], capturedAt=self.stamp(55))),
            dict(type="action.failed", payload=dict(error=error), observedAt=self.stamp(50)),
        ]

        def result(action, ref):
            if action == m.AUDIT:
                return dict(state="COMPLETED", ruleVersion=self.version, output=audit)
            return report

        def history(action, ref, cursor, version, callback):
            for event in events:
                callback(event, ref)

        with (patch.object(m.stream, "result", side_effect=result),
              patch.object(m.stream, "read_history", side_effect=history),
              patch.object(m, "check_catalog"), tempfile.TemporaryDirectory() as root,
              patch.object(m, "state_root", return_value=Path(root)),
              patch.object(m.stream, "invoke", side_effect=OSError("lost")) as invoke):
            inputs, _ = m.prepare(req, self.now)
            self.assertEqual(inputs["originalCurrency"], "exalted")
            self.assertEqual(inputs["sourceItem"]["fingerprint"], self.item["fingerprint"])
            for obj, key, value in (
                (events[2]["payload"], "phase", "DIGIT_PENDING"),
                (events[1]["payload"], "price", dict(currency="divine", amount=5)),
                (label, "recognitionConfidence", .5),
                (audit, "processId", 8), (audit, "verifiedAt", self.stamp(120)),
                (req["inputs"], "confirmation", "QUICK_LIST_AT_PRICE"),
                (report, "state", "COMPLETED"),
            ):
                old = obj[key]
                obj[key] = value
                with self.assertRaises(m.StateError, msg=key):
                    m.prepare(req, self.now)
                obj[key] = old
            events.insert(4, dict(type="action.poe2.merchant-list", payload=dict(phase="DIGIT_PENDING")))
            with self.assertRaises(m.StateError):
                m.prepare(req, self.now)
            events.pop(4)
            m.reserve("act_audit")
            with self.assertRaises(OSError):
                m.run(req)
            with self.assertRaisesRegex(m.StateError, "LIST_ALREADY_RESERVED"):
                m.run(req)
            self.assertEqual(invoke.call_count, 1)

    def test_filled_quick_only_once(self):
        audit = self.rows["act_audit"]
        audit["items"][0].update(itemClass="鞋子", name="name", sections=[["base"], ["mod"]])
        req = self.quick(failedInvocationId="act_open", filledInvocationId="act_typed",
                         confirmation="CONFIRM_FILLED_QUICK_EDITOR")
        initial = "fail: LIST_EDITOR_EXPECTED_FOCUSED_GOT_UNKNOWN"
        failure = "fail: LIST_EDITOR_EXPECTED_TWO_GOT_UNKNOWN"
        plan = dict(quick=True, inlineAuditAt=audit["verifiedAt"], modifier="CTRL",
                    price=req["inputs"]["price"], item=self.item)
        label = dict(points=[dict(x=126, y=341)], recognitionConfidence=.99,
                     detectionConfidence=.92, text="崇高石")
        digit = dict(label, points=[dict(x=20, y=341)], detectionConfidence=.62, text="2")

        def intent(phase, seconds):
            return dict(type="action.poe2.merchant-list",
                        payload=dict(plan, phase=phase, capturedAt=self.stamp(seconds)))

        def editor(seconds, *extra):
            return dict(type="action.poe2.merchant-ocr", payload=dict(
                region="EDITOR", regions=[label, *extra], capturedAt=self.stamp(seconds)))

        bodies = {"act_open": [intent("CHECK", 80), intent("QUICK_CLICK_PENDING", 75), editor(70)],
                  "act_typed": [editor(40), intent("DIGIT_PENDING", 35), editor(30, digit)]}

        def result(action, ref):
            if action == m.AUDIT:
                return dict(state="COMPLETED", output=audit, ruleVersion=self.version)
            return dict(state="FAILED", ruleVersion=self.version, watch=dict(afterCursor=1),
                        error=initial if ref == "act_open" else failure)

        def history(action, ref, cursor, version, callback):
            callback(dict(type="action.started", payload=dict(actionId=action, ruleVersion=version)), ref)
            for event in bodies[ref]:
                callback(event, ref)
            callback(dict(type="action.failed", payload=dict(error=result(action, ref)["error"]),
                          observedAt=self.stamp(60 if ref == "act_open" else 25)), ref)

        with (patch.object(m.stream, "result", side_effect=result),
              patch.object(m.stream, "read_history", side_effect=history),
              patch.object(m, "check_catalog"), tempfile.TemporaryDirectory() as root,
              patch.object(m, "state_root", return_value=Path(root)),
              patch.object(m.stream, "invoke", side_effect=OSError("lost")) as invoke):
            args, _ = m.prepare(req, self.now)
            self.assertEqual(args["failedInvocationId"], "act_typed")
            self.assertNotIn("filledInvocationId", args)
            for phase in ("MENU_PENDING", "CURRENCY_PENDING", "CONFIRM_PENDING", "DIGIT_PENDING"):
                bodies["act_typed"].append(intent(phase, 26))
                with self.assertRaises(m.StateError):
                    m.prepare(req, self.now)
                bodies["act_typed"].pop()
            for obj, key, value in ((digit, "text", "3"), (digit, "recognitionConfidence", .5),
                                    (bodies["act_typed"][1]["payload"], "phase", "MENU_PENDING")):
                saved = obj[key]
                obj[key] = value
                with self.assertRaises(m.StateError):
                    m.prepare(req, self.now)
                obj[key] = saved
            m.reserve("act_open")
            with self.assertRaises(OSError):
                m.run(req)
            with self.assertRaisesRegex(m.StateError, "LIST_ALREADY_RESERVED"):
                m.run(req)
            self.assertEqual(invoke.call_count, 1)

    def test_quick_single_dispatch(self):
        for failure in ("", "lost", "wrong-price", "listed"):
            def post(action, args, **kw):
                self.assertEqual(action, m.ACTION)
                self.assertIsNone(kw["expected_version"])
                self.assertEqual(kw["reviewed_rule"]["generation"], self.version["generation"])
                self.assertEqual(args["expectedProcessId"], 7)
                self.assertNotIn("target", args)
                self.assertNotIn("auditInvocationId", args)
                if failure == "lost":
                    raise OSError()
                out = dict(args, verifiedAt=self.stamp(0), processId=7,
                           result="LISTED" if failure == "listed" else "SUBMITTED",
                           source="resident-wgc")
                if failure == "wrong-price":
                    out["price"] = dict(currency="chaos", amount=100)
                return dict(output=out, invocationId="act_quick")
            with (
                tempfile.TemporaryDirectory() as root,
                patch.object(m, "state_root", return_value=Path(root)),
                patch.object(m, "check_catalog"),
                patch.object(m.stream, "invoke", side_effect=post) as invoke,
            ):
                if failure:
                    with self.assertRaises(OSError if failure == "lost" else m.StateError):
                        m.run(self.quick())
                else:
                    self.assertEqual(m.run(self.quick())["output"]["result"], "SUBMITTED")
                with self.assertRaisesRegex(m.StateError, "LIST_ALREADY_RESERVED"):
                    m.run(self.quick())
                self.assertEqual(invoke.call_count, 1)

    def test_quick_cross_package_generation(self):
        req = self.quick()
        self.version["packageSha256"] = "b" * 64
        with patch.dict(self.version, generation="c" * 64), self.assertRaisesRegex(m.StateError, "LIST_STALE"):
            m.prepare(req, self.now)
        inputs, version = m.prepare(req, self.now)
        self.assertIsNone(version)
        listing = dict(self.version, packageSha256="d" * 64)
        ref = "act_listing"
        path = m.stream.invocation_path(ref, "LIST")
        accepted = dict(
            actionId=m.ACTION, ruleId=m.stream.RULE, runtime=m.stream.runtime(m.ACTION),
            invocationId=ref, ruleVersion=listing,
            watch=dict(afterCursor=0, url=path + "/events?after=0"),
            stop=dict(method="POST", url=path + "/stop"),
        )
        terminal = dict(type="action.completed", payload=dict(state="COMPLETED"))
        rule = req["capture"]["rule"]
        with (
            patch.object(m.stream, "connection", return_value=(None, "")),
            patch.object(m.stream, "precondition", return_value=dict(generation=rule["generation"])) as guard,
            patch.object(m.agent, "request") as transport,
            patch.object(m.agent, "read_json", return_value=accepted),
            patch.object(m.stream, "watch", return_value=terminal),
            patch.object(m.stream, "result", return_value=dict(state="COMPLETED", ruleVersion=listing)),
        ):
            response = transport.return_value.__enter__.return_value
            response.status, response.headers = 202, {"Location": path}
            m.stream.invoke(m.ACTION, inputs, expected_version=version, reviewed_rule=rule)
            guard.assert_called_once_with(None, "", rule)
            self.assertEqual(transport.call_count, 2)  # POST and watch, no cancellation
            accepted["ruleVersion"] = dict(listing, generation="e" * 64)
            with self.assertRaisesRegex(m.StateError, "MERCHANT_LIST_VERSION_CHANGED"):
                m.stream.invoke(m.ACTION, inputs, expected_version=version, reviewed_rule=rule)
