"""Exercise the single-stream workflow without a PC or a network."""

import subprocess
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
        self.progress = flow.Progress()
        bind = patch.object(
            flow.ui,
            "bind_capture",
            return_value=(
                flow.ACTION,
                {"expectedProcessId": 7},
                self.frame["rule"],
                None,
            ),
        )
        catalog = patch.object(flow.ui, "check_catalog")
        invoke = patch.object(flow.transfer.stream, "invoke")
        for mock in (bind, catalog, invoke):
            mock.start()
            self.addCleanup(mock.stop)
        self.invoke = flow.transfer.stream.invoke
        self.sale = dict(
            name="宿敵 利眼",
            item=self.item,
            result="SOLD",
            mode="DIRECT",
        )
        self.invoke.return_value = dict(
            invocationId="act_one",
            output=dict(
                processId=7,
                source="resident-wgc",
                result="VERIFIED",
                state="HUD",
                sold=[self.sale],
            ),
        )

    def test_one_invocation(self):
        report = flow.run(self.req, self.progress)
        self.assertEqual(report["invocationId"], "act_one")
        self.invoke.assert_called_once_with(
            "poe2/stash-sale",
            {"expectedProcessId": 7},
            reviewed_rule=self.frame["rule"],
            on_event=self.progress,
        )

    def test_missing_approval(self):
        self.req["confirmation"] = "WITHDRAW_TO_BACKPACK_ONLY"
        with self.assertRaises(flow.StateError):
            flow.run(self.req, self.progress)
        self.invoke.assert_not_called()

    def test_lost_does_not_replay(self):
        self.invoke.side_effect = OSError("interrupted")
        with self.assertRaises(OSError):
            flow.run(self.req, self.progress)
        self.invoke.assert_called_once()

    def test_invalid_receipts(self):
        for bad in [dict(mode="PREVIEW"), dict(name="other"), dict(result="QUOTED")]:
            with patch.dict(self.sale, bad), self.assertRaises(flow.StateError):
                flow.run(self.req, self.progress)

    def test_stage_sources_current(self):
        subprocess.run(
            [sys.executable, str(RULE / "Tools/stash_sale/build.py"), "--check"],
            check=True,
        )

    def test_full_bag_limits(self):
        self.req.update(requireFullBag=True, items=[
            dict(tabIndex=1, itemName=str(i), quantity=1, fingerprint="a"*64,
                 origin=dict(row=1 if i<6 else 4, column=1+2*(i%6), width=2, height=3 if i<6 else 2))
            for i in range(12)
        ])
        self.assertEqual(len(flow.batches(self.req)[1]), 12)
        self.req["items"].pop()
        with self.assertRaises(flow.StateError):
            flow.batches(self.req)

    def test_private_stages_are_shared_verbatim(self):
        import runpy
        builder = runpy.run_path(str(RULE / "Tools/stash_sale/build.py"))
        generated = builder["build"]()["main.star"]
        names = set()
        for stage in ("stash-withdraw", "backpack-audit", "vendor-sale"):
            path = RULE / "Actions" / stage / "main.star"
            definitions = builder["definitions"](path, names)
            self.assertTrue(path.read_text().startswith(definitions))
            self.assertIn(definitions, generated)
            with self.assertRaisesRegex(ValueError, "duplicate definition"):
                builder["definitions"](path, names)
        for stage in ("open-stash", "select-stash-tab", "close-panel", "vendor-trade"):
            self.assertIn(f'action.call(id="poe2/{stage}"', generated)
        self.assertEqual(generated.count("def main(ctx):"), 1)
