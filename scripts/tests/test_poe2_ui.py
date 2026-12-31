"""No live client or actual game inputs."""

import json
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
import poe2_ui as ui  # noqa: E402


class UI(unittest.TestCase):
    def setUp(self):
        self.rule = dict(
            id=ui.RULE,
            generation="a" * 64,
            schemaVersion=7,
            status="matched",
            actions={"url": f"/v3/rules/{ui.RULE}/actions"},
        )
        self.capture = dict(
            rule=self.rule,
            foreground=dict(executable_name=ui.RULE, process_id=7),
            profile="native-png",
            width=2560,
            height=1440,
            created_at=datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        )

    def call(self, action, **args):
        return dict(actionId=action, capture=self.capture, inputs=args)

    def test_params(self):
        actions = json.loads((ROOT / "Rules" / ui.RULE / "rule.json").read_text())["actions"]
        for action in ui.PARAMETERS:
            spec = actions[action]
            if spec["execution"]["completion"] == "return":
                self.assertEqual(ui.READERS[action], spec["runtime"])
                self.assertNotIn(action, ui.stream.LABELS)
            else:
                self.assertNotIn(action, ui.READERS)
                self.assertIn(action, ui.stream.LABELS)
                self.assertEqual(spec["runtime"], ui.stream.RUNTIME)
        for bad in [
            self.call("poe2/merchant-route", mode="RETRY"),
            self.call("poe2/merchant-route", mode="SHOP", visibleContent=1),
            self.call("poe2/merchant-route", mode="CHECK_HUD", visibleContent=True),
            self.call("poe2/cancel-merchant-editor", height=5),
            self.call("poe2/cancel-merchant-editor", height=4, menuOpen=True),
            self.call("poe2/merchant-review", target=dict(tab="6", row=11, column=5), height=3, modifier="CTRL"),
            self.call("poe2/merchant-review", target=dict(tab="5", row=1, column=5), height=2, modifier="CTRL"),
            self.call("poe2/snapshot"),
            self.call(ui.VENDOR, mode="APPLY"),
            self.call("poe2/vendor-trade", mode="SELL"),
            self.call("poe2/snapshot-key", key="I"),
            self.call(ui.OBSERVE, expectedProcessId=9),
            self.call("poe2/close-panel", panel="UNKNOWN"),
            self.call(
                "poe2/select-stash-tab", expectedTab=True, tabCount=2, tabIndex=1
            ),
            self.call("poe2/select-stash-tab", expectedTab=1, tabCount=2, tabIndex=3),
            self.call(
                "poe2/select-stash-section",
                expectedTab=1,
                tabCount=2,
                layout="FRAGMENTS",
                section=4,
            ),
        ]:
            with self.assertRaises(ui.StateError):
                ui.prepare(bad)
        self.capture["foreground"]["executable_name"] = "Other.exe"
        with self.assertRaisesRegex(ui.StateError, "UI_CAPTURE"):
            ui.prepare(self.call(ui.OBSERVE))

    def test_dispatch(self):
        for action, args in [
            ("poe2/merchant-route", dict(mode="MANAGE")),
            ("poe2/merchant-route", dict(mode="SHOP", visibleContent=True)),
            ("poe2/merchant-route", dict(mode="CHECK_HUD")),
            ("poe2/cancel-merchant-editor", dict(height=4)),
            ("poe2/cancel-merchant-editor", dict(height=1, menuOpen=True)),
            ("poe2/merchant-review", dict(target=dict(tab="6", row=7, column=5), height=3, modifier="CTRL")),
            ("poe2/merchant-review", dict(target=dict(tab="6", row=12, column=12), modifier="CTRL")),
            (ui.OBSERVE, {}),
            ("poe2/locate-text", dict(region="DIALOGUE", targets=["多里亞尼"])),
            (ui.VENDOR, dict(mode="PANEL")),
            ("poe2/vendor-trade", dict(mode="OPEN")),
            ("poe2/vendor-trade", dict(mode="CLOSE")),
            ("poe2/vendor-trade", dict(mode="GOODBYE")),
            ("poe2/close-vendor", {}),
            ("poe2/select-stash-tab", dict(expectedTab=7, tabCount=18, tabIndex=2)),
        ]:
            finite = action in (ui.OBSERVE, ui.VENDOR, "poe2/locate-text")
            runtime = ui.FINITE if finite else ui.stream.RUNTIME
            if action == ui.VENDOR:
                runtime = "windows-observation-v1"
            entry = dict(
                id=action,
                ruleId=ui.RULE,
                runtime=runtime,
                execution=dict(completion="return" if finite else "stream"),
                invocation=dict(actionApi=True),
            )
            version = dict(id=ui.RULE, generation=self.rule["generation"])
            catalog = dict(
                ruleId=ui.RULE, generation=version["generation"], actions=[entry]
            )
            report = dict(
                invocationId="act_demo",
                ruleId=ui.RULE,
                actionId=action,
                runtime=runtime,
                state="COMPLETED",
                ruleVersion=version,
                output=dict(
                    processId=7,
                    panel="STASH",
                    inputMode="KEYBOARD",
                    selected=2,
                    tabCount=18,
                    layout="NORMAL",
                    section=0,
                ),
            )
            if args.get("mode") == "GOODBYE":
                report["output"] = dict(processId=7, mode="GOODBYE", state="HUD")
            with (
                patch.object(ui.stream, "connection", return_value=(None, "fixture")),
                patch.object(ui.agent, "request") as http,
                patch.object(
                    ui.agent,
                    "read_json",
                    side_effect=[catalog, report] if finite else [catalog],
                ),
                patch.object(ui, "precondition", return_value=version),
                patch.object(ui.stream, "invoke", return_value=report) as invoke,
            ):
                http.return_value.__enter__.return_value.status = 200
                self.assertEqual(ui.run(self.call(action, **args)), report)
                if finite:
                    invoke.assert_not_called()
                    self.assertEqual(http.call_count, 2)
                    self.assertEqual(
                        http.call_args.args[-1],
                        dict(
                            actionId=action,
                            expectedRule=version,
                            inputs=dict(args, expectedProcessId=7),
                        ),
                    )
                else:
                    invoke.assert_called_once_with(
                        action, dict(args, expectedProcessId=7), reviewed_rule=self.rule
                    )
                    self.assertEqual(http.call_count, 1)
                    if args.get("mode") == "GOODBYE":
                        ui.agent.read_json.side_effect = [catalog]
                        report["output"]["state"] = "DIALOGUE"
                        with self.assertRaisesRegex(ui.StateError, "UI_GOODBYE_RESULT"):
                            ui.run(self.call(action, **args))

    def test_changed_catalog(self):
        with (
            patch.object(ui.stream, "connection", return_value=(None, "fixture")),
            patch.object(ui.agent, "request") as http,
            patch.object(
                ui.agent,
                "read_json",
                return_value=dict(ruleId=ui.RULE, generation="b" * 64, actions=[]),
            ),
            patch.object(ui.stream, "invoke") as invoke,
        ):
            with self.assertRaisesRegex(ui.StateError, "UI_CATALOG"):
                ui.run(self.call("poe2/open-stash"))
            self.assertEqual(http.call_count, 1)
            invoke.assert_not_called()

class MerchantClose(unittest.TestCase):
    def test_evidence(self):
        import hashlib
        import tempfile
        from PIL import Image

        with tempfile.TemporaryDirectory() as tmp:
            p = Path(tmp) / "capture.png"
            image = Image.new("RGB", (2560, 1440), "#303030")
            cap = dict(include_cursor=True, image_path=str(p))

            def check():
                image.save(p)
                cap["sha256"] = hashlib.sha256(p.read_bytes()).hexdigest()
                ui.merchant_cursor(cap)

            with self.assertRaisesRegex(ui.StateError, "UI_MERCHANT_CURSOR"):
                check()
            image.paste((250, 40, 240), (2170, 1170, 2200, 1190))
            check()
            image.paste((240, 120, 20), (2140, 1150, 2160, 1160))
            with self.assertRaisesRegex(ui.StateError, "UI_MERCHANT_HELD"):
                check()
