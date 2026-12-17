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
            decision="SELL",
        )
        self.refs = dict(withdrawInvocationId="act_bag", openInvocationId="act_open")
        base = dict(source="resident-wgc", processId=7)
        self.rows = {
            "act_bag": dict(
                **base,
                verifiedAt="2026-01-01T00:01:00Z",
                mode="WITHDRAW",
                result="VERIFIED",
                verified=1,
                items=[dict(self.item, row=5, column=10)],
                modifier="WIN_AS_CTRL",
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
                inputs=dict(**self.refs, inventoryRow=2, inventoryColumn=4),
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

    def test_stale_wrong_slot_and_wrong_decision(self):
        for ref, key, bad in [
            ("act_plan", "verifiedAt", "2026-01-01T00:01:59Z"),
            ("act_open", "processId", 8),
            ("act_bag", "verified", 0),
            ("act_bag", "items", [dict(self.item, inventoryColumn=5)]),
            ("act_bag", "items", [dict(self.item, decision="BACKPACK")]),
            ("act_bag", "items", [dict(self.item, fingerprint="e" * 64)]),
        ]:
            with (
                patch.dict(self.rows[ref], {key: bad}),
                self.assertRaises(v.StateError),
            ):
                self.prepare()
