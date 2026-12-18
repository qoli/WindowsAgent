"""Offline single-use handoff tests."""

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
import poe2_merchant_quick as q
from poe2_rule import RULE


class Quick(unittest.TestCase):
    def test_once(self):
        rule = dict(id=RULE, generation="a"*64, schemaVersion=7, status="matched",
                    actions=dict(url=f"/v3/rules/{RULE}/actions"))
        capture = dict(id="cap_a", rule=rule, profile="native-png", width=2560, height=1440,
                       foreground=dict(executable_name=RULE, process_id=7),
                       created_at=datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"))
        item = dict(inventoryRow=1, inventoryColumn=1, width=2, height=3, fingerprint="a"*64)
        req = dict(capture=capture, item=item, confirmation="QUICK_PLACE_ONCE", modifier="CTRL")
        with tempfile.TemporaryDirectory() as tmp, patch("poe2_merchant.state_root", return_value=Path(tmp)), \
             patch.object(q, "check_catalog"), patch.object(q.stream, "invoke") as invoke:
            with self.assertRaises(q.StateError):
                q.run(dict(req, confirmation="LIST_ONE_AT_PRICE"))
            invoke.side_effect = OSError("lost")
            with self.assertRaises(OSError):
                q.run(req)
            with self.assertRaisesRegex(q.StateError, "ALREADY_RESERVED"):
                q.run(req)
            self.assertEqual(invoke.call_count, 1)
            capture["id"] = "cap_b"
            invoke.side_effect = None
            invoke.return_value = dict(invocationId="act_b", output=dict(
                processId=7, item=item, modifier="CTRL", result="INPUT_RELEASED", placement="UNVERIFIED"))
            self.assertEqual(q.run(req)["output"]["placement"], "UNVERIFIED")
