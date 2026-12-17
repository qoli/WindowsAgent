"""Exercise the six-stage workflow without a PC or a network."""

import sys
from pathlib import Path
from unittest import TestCase
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
RULE = ROOT / "Rules/PathOfExileSteam.exe"
sys.path[:0] = [
    str(RULE / "Skills/poe2-items/scripts"),
    str(RULE / "Tools"),
    str(ROOT / ".agents/skills/use-windows-pc/scripts"),
]
import stash_sale as flow  # noqa: E402


class StashSale(TestCase):
    def setUp(self):
        self.frame = dict(foreground=dict(process_id=7), rule=dict(generation="b" * 64))
        self.req = dict(
            capture=self.frame,
            modifier="WIN_AS_CTRL",
            confirmation="SELL_SELECTED_FOR_GOLD",
            items=[dict(tabIndex=2, itemName="宿敵 利眼", quantity=1)],
        )
        self.item = dict(
            inventoryRow=1, inventoryColumn=1, width=2, height=4, fingerprint="a" * 64
        )
        self.progress = flow.transfer.Progress()
        self.calls = []
        self.log = []
        self.fault = ""
        for obj, method in [
            (flow.ui, self.ui),
            (flow.transfer, self.items),
            (flow.vendor, self.vendor),
        ]:
            mock = patch.object(obj, "run", side_effect=method)
            mock.start()
            self.addCleanup(mock.stop)

    def report(self, action, **output):
        self.calls.append(action)
        return dict(
            actionId=action, invocationId=f"act_{len(self.calls)}", output=output
        )

    def ui(self, r):
        key = r["actionId"].split("/")[-1]
        page = dict(tabCount=18, selected=2, layout="NORMAL")
        if key == "open-stash":
            return self.report(key, opened=page)
        if key == "close-panel":
            return self.report(key, panel="HUD")
        self.assertEqual(r["inputs"], dict(mode="OPEN"))
        return self.report(key, state="SHOP")

    def items(self, command, r, progress):
        self.assertEqual(command, "items")
        if r["mode"] == "WITHDRAW":
            self.assertEqual(
                r["inputs"]["items"], [dict(itemName="宿敵 利眼", quantity=1)]
            )
            return self.report("withdraw", result="VERIFIED", items=[self.item])
        self.assertEqual(r["mode"], "AUDIT")
        other = dict(self.item, inventoryColumn=5)
        items = [other, dict(self.item, name="宿敵 利眼")]
        if self.fault == "swap":
            items[1] = dict(self.item, name="宿敵 利眼", fingerprint="c" * 64)
        if self.fault == "missing":
            items = [other]
        return self.report("audit", items=items)

    def vendor(self, r, *, on_event=None):
        if r["mode"] == "PREVIEW":
            self.assertEqual(
                r["inputs"],
                dict(
                    openInvocationId="act_4", auditInvocationId="act_5", item=self.item
                ),
            )
            return self.report(
                "quote",
                result="QUOTED",
                name="宿敵 利眼",
                item=self.item,
                price=0 if self.fault == "quote" else 45,
            )
        self.assertEqual(r["inputs"]["previewInvocationId"], "act_6")
        on_event(
            dict(
                type="action.poe2.vendor-sale",
                payload=dict(phase="SALE_PENDING", price=45),
            ),
            "act_7",
        )
        if self.fault == "lost":
            self.calls.append("apply")
            raise OSError("lost reply")
        return self.report(
            "apply",
            result="SOLD",
            item=self.item,
            price=45,
            goldBefore=10,
            goldAfter=55,
        )

    def run_flow(self):
        return flow.run(self.req, lambda: self.frame, self.log, self.progress)

    def test_route(self):
        self.assertEqual(len(self.run_flow()["sold"]), 1)
        self.assertEqual(
            self.calls,
            [
                "open-stash",
                "withdraw",
                "close-panel",
                "vendor-trade",
                "audit",
                "quote",
                "apply",
            ],
        )

    def test_fail_before_sale(self):
        for fault in ["missing", "swap", "quote"]:
            self.fault = fault
            self.calls.clear()
            self.log.clear()
            with self.assertRaises(flow.StateError):
                self.run_flow()
            self.assertNotIn("apply", self.calls)

    def test_lost_does_not_replay(self):
        self.fault = "lost"
        with self.assertRaises(OSError):
            self.run_flow()
        self.assertEqual(self.calls.count("apply"), 1)
        self.assertEqual(self.progress.summary()["pending"]["phase"], "SALE_PENDING")

    def test_withdrawal_does_not_authorize_sale(self):
        self.req["confirmation"] = "WITHDRAW_TO_BACKPACK_ONLY"
        with self.assertRaises(flow.StateError):
            self.run_flow()
        self.assertFalse(self.calls)
