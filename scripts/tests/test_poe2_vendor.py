"""Receipt binding without a game session or private character data."""

import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
sys.path[:0] = [
    str(ROOT / "Rules/PathOfExileSteam.exe/Tools"),
    str(ROOT / ".agents/skills/use-windows-pc/scripts"),
]
import poe2_vendor as v  # noqa: E402


class Vendor(unittest.TestCase):
    def setUp(self):
        self.now = datetime(2026, 1, 1, 0, 4, tzinfo=timezone.utc)
        self.version = dict(generation="a" * 64)
        self.capture = dict(rule=self.version, foreground=dict(process_id=7))
        self.item = dict(
            inventoryRow=2,
            inventoryColumn=4,
            width=2,
            height=3,
            fingerprint="b" * 64,
        )
        self.refs = dict(openInvocationId="act_open", auditInvocationId="act_audit")
        base = dict(source="resident-wgc", processId=7)
        self.rows = {
            "act_audit": dict(
                **base,
                verifiedAt="2026-01-01T00:02:30Z",
                modifier="WIN_AS_CTRL",
                items=[dict(self.item, name="Test")],
            ),
            "act_open": dict(
                **base, verifiedAt="2026-01-01T00:02:00Z", mode="OPEN", state="SHOP"
            ),
            "act_plan": dict(
                **base,
                **self.refs,
                verifiedAt="2026-01-01T00:03:00Z",
                mode="PREVIEW",
                result="QUOTED",
                price=82,
                goldBefore=100,
                goldAfter=100,
                item=self.item,
                modifier="WIN_AS_CTRL",
            ),
        }
        mock = patch.object(
            v.stream,
            "result",
            side_effect=lambda action, ref: dict(
                output=self.rows[ref], state="COMPLETED", ruleVersion=self.version
            ),
        )
        mock.start()
        self.addCleanup(mock.stop)
        self.approval = dict(
            previewInvocationId="act_plan",
            price=82,
            fingerprint=self.item["fingerprint"],
            confirmation="SELL_ONE_FOR_GOLD",
        )

    def prepare(self, **changes):
        return v.prepare(
            dict(
                capture=self.capture, mode="APPLY", inputs={**self.approval, **changes}
            ),
            self.now,
        )

    def test_handoff(self):
        args, version = v.prepare(
            dict(
                capture=self.capture,
                mode="PREVIEW",
                inputs=dict(**self.refs, item=self.item),
            ),
            self.now,
        )
        self.assertEqual(args["item"], self.item)
        self.assertIsNone(version)
        args, version = self.prepare()
        self.assertEqual(version, self.version)
        self.assertEqual((args["expectedPrice"], args["expectedGold"]), (82, 100))

    def test_reject_changed_approval(self):
        for change in [
            dict(price=83),
            dict(fingerprint="a" * 64),
            dict(confirmation="WITHDRAW_TO_BACKPACK_ONLY"),
            dict(item=self.item),
        ]:
            with self.assertRaises(v.StateError):
                self.prepare(**change)

    def test_stale_wrong_slot_and_invalid_item(self):
        for ref, key, bad in [
            ("act_plan", "verifiedAt", "2026-01-01T00:01:59Z"),
            ("act_open", "processId", 8),
            ("act_audit", "verifiedAt", "2026-01-01T00:01:00Z"),
            ("act_audit", "items", [dict(self.item, inventoryRow=3)]),
            ("act_audit", "items", [self.item, self.item]),
            ("act_plan", "item", dict(self.item, inventoryColumn=13)),
            ("act_plan", "item", dict(self.item, decision="SELL")),
            ("act_plan", "item", dict(self.item, fingerprint="e" * 64)),
        ]:
            with (
                patch.dict(self.rows[ref], {key: bad}),
                self.assertRaises(v.StateError),
            ):
                self.prepare()

    def test_direct_batch(self):
        other = dict(self.item, inventoryColumn=1)
        args = dict(**self.refs, confirmation="SELL_SELECTED_FOR_GOLD", items=[self.item, other])
        req = dict(capture=self.capture, mode="DIRECT_BATCH", inputs=args)
        self.rows["act_audit"]["items"].append(dict(other, name="Other"))
        inputs, _ = v.prepare(req, self.now)
        self.assertEqual(inputs["items"], [self.item, other])
        self.assertEqual(inputs["reviewedAt"], self.rows["act_audit"]["verifiedAt"])
        for change in (dict(items=[]), dict(items=[self.item]*13), dict(items=[other, other]),
                       dict(items=[dict(other, fingerprint="c"*64)]), dict(confirmation="SELL_ONE_FOR_GOLD"),
                       dict(item=other), dict(verifiedAt="bad")):
            with self.subTest(change=change), self.assertRaises(v.StateError):
                v.prepare(dict(req,inputs={**args, **change}),self.now)

    def test_batch_requires_receipts_from_one_check(self):
        second = dict(self.item,inventoryColumn=1)
        self.rows["act_audit"]["items"].append(dict(second, name="Other"))
        args = dict(**self.refs, confirmation="SELL_SELECTED_FOR_GOLD", items=[self.item, second])
        req = dict(capture=self.capture,mode="DIRECT_BATCH",inputs=args)
        for fault in ("", "early", "partial", "reordered", "different-frame"):
            def invoke(action, inputs, *, on_event, **kwargs):
                results = [{"item":k,"name":"Test"} for k in inputs["items"]]
                phases = [("SALE_PENDING",1),("SALE_PENDING",2),("SOLD",1),("SOLD",2)]
                if fault=="early":
                    phases[1],phases[2] = phases[2],phases[1]
                if fault=="partial":
                    phases.pop()
                if fault=="reordered":
                    results.reverse()
                for phase,i in phases:
                    when = "2026-01-01T00:03:00Z" if phase=="SALE_PENDING" else "2026-01-01T00:03:03Z"
                    if fault=="different-frame" and phase=="SOLD" and i==1:
                        when="2026-01-01T00:03:02Z"
                    on_event(dict(type="action.poe2.vendor-sale",
                                  payload=dict(phase=phase,selectionIndex=i,capturedAt=when)), "act_batch")
                return dict(invocationId="act_batch", output=dict(**self.refs,processId=7,source="resident-wgc",
                    mode="DIRECT_BATCH",modifier="WIN_AS_CTRL",result="SOLD",sold=results,verifiedAt="2026-01-01T00:03:03Z"))
            with (self.subTest(fault=fault), patch.object(v, "datetime") as dt,
                  patch.object(v, "bind_capture", side_effect=lambda a,i,c:(a,dict(i,expectedProcessId=7),self.version,self.now)),
                  patch.object(v, "check_catalog"),patch.object(v.stream,"invoke",side_effect=invoke) as call):
                dt.now.return_value=self.now
                if fault:
                    with self.assertRaises(v.StateError):
                        v.run(req,on_event=lambda *_:None)
                else:
                    self.assertEqual(len(v.run(req,on_event=lambda *_:None)["output"]["sold"]), 2)
                call.assert_called_once()
