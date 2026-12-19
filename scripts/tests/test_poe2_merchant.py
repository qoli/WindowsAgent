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
        with self.assertRaisesRegex(m.StateError, "LIST_AUDIT_MISMATCH"):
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
        with self.assertRaisesRegex(m.StateError, "LIST_AUDIT_MISMATCH"):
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

    def test_quick_categories(self):
        for kind, rarity, height in (("腰帶", "稀有", 1), ("腰帶", "魔法", 1), ("胸甲", "魔法", 3)):
            self.item.update(height=height)
            entry = dict(self.item, rarity=rarity, itemClass=kind)
            self.rows["act_audit"]["items"] = [entry]
            self.assertEqual(m.prepare(self.quick(), self.now)[0]["item"], self.item)
            entry["itemClass"] = "戒指"
            if height == 1 or rarity == "魔法":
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
