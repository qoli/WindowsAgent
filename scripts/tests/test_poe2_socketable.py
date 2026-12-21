import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
sys.path[:0] = [
    str(ROOT / "Rules/PathOfExileSteam.exe/Tools"),
    str(ROOT / ".agents/skills/use-windows-pc/scripts"),
]
import poe2_socketable as m


class Socketable(unittest.TestCase):
    def test_once(self):
        rule = dict(id="PathOfExileSteam.exe", generation="a" * 64, schemaVersion=7, status="matched",
                    actions=dict(url="/v3/rules/PathOfExileSteam.exe/actions"))
        capture = dict(id="fake", rule=rule, profile="native-png", width=2560, height=1440,
                       created_at="2026-01-01T00:00:00Z", foreground=dict(process_id=7, executable_name=rule["id"]))
        item = dict(section=1, row=7, column=5, name="測試符文", fingerprint="a"*64, stackLimit=10, stackSize=1)
        base = dict(tabIndex=17, tabCount=18, modifier="WIN_AS_CTRL", item=item)
        request = dict(base, capture=capture, confirmation="WITHDRAW_SOCKETABLE_STACK")
        report = dict(invocationId="act_fake", output=dict(base, result="VERIFIED", processId=7,
                                                          inventoryRow=1, inventoryColumn=1))
        with tempfile.TemporaryDirectory() as d, patch.object(m, "state_root", return_value=Path(d)), \
                patch.object(m, "check_catalog"), patch.object(m.stream, "invoke", return_value=report) as invoke:
            self.assertEqual(m.run(request), report)
            with self.assertRaisesRegex(m.StateError, "ALREADY_RESERVED"):
                m.run(request)
            with self.assertRaisesRegex(m.StateError, "PLAN"):
                m.run(dict(request, item=dict(item, stackSize=11)))
            invoke.assert_called_once()
            self.assertEqual(invoke.call_args.kwargs["reviewed_rule"], rule)
