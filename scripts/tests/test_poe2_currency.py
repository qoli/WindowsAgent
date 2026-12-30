"""Local, synthetic PNGs only. No Windows or account access."""

import hashlib
import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock

from PIL import Image

ROOT = Path(__file__).resolve().parents[2]
sys.path[:0] = [
    str(ROOT / "Rules/PathOfExileSteam.exe/Skills/poe2-snapshot/scripts"),
    str(ROOT / "Rules/PathOfExileSteam.exe/Tools"),
    str(ROOT / ".agents/skills/use-windows-pc/scripts"),
]
import poe2_currency as currency  # noqa: E402


class CurrencyPage(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.path = Path(folder.name) / "frame.png"
        self.capture = {
            "id": "cap_sample",
            "profile": "native-png",
            "include_cursor": False,
            "width": 2560,
            "height": 1440,
            "image_path": str(self.path),
            "created_at": "2026-01-01T00:00:01Z",
            "rule": {
                "id": currency.RULE,
                "status": "matched",
                "schemaVersion": 7,
                "generation": "a" * 64,
            },
            "foreground": {"executable_name": currency.RULE, "process_id": 7},
        }
        slots = [
            {"name": str(i), "x": 62 + 81 * (i % 9), "y": 70 + 90 * (i // 9)}
            for i in range(33)
        ]
        slots.extend(
            {"name": str(i + 33), "x": 287 + i * 90, "y": 601} for i in range(4)
        )
        self.out = {
            "schemaVersion": 1,
            "source": "resident-wgc",
            "hud": "CONTROLLER",
            "processId": 7,
            "capturedAt": "2026-01-01T00:00:02Z",
            "crop": {"left": 320, "top": 224, "width": 840, "height": 648},
            "slots": slots,
        }
        self.report = {
            "invocationId": "act_sample",
            "runtime": "windows-observation-v1",
            "ruleId": currency.RULE,
            "ruleVersion": {"generation": "a" * 64},
            "actionId": currency.ACTION,
            "state": "COMPLETED",
            "output": self.out,
        }
        self.invoke = Mock(return_value=self.report)

    def frame(self, visible=True, flat=False):
        image = Image.new("RGB", (2560, 1440), "red")
        if visible:
            for cx in (62, 143, 224, 512):
                for dx in range(-12, 12):
                    for y in range(67, 71):
                        image.putpixel((320 + cx + dx, 224 + y), (30, 40 if flat or dx >= 0 else 80, 120))
        image.save(self.path)
        self.capture["sha256"] = hashlib.sha256(self.path.read_bytes()).hexdigest()

    def test_handoff(self):
        self.frame()
        sheet, data = currency.read_page(self.capture, self.invoke)
        self.invoke.assert_called_once_with(self.capture["rule"])
        self.assertEqual(data["captureId"], "cap_sample")
        self.assertEqual(len(data["slots"]), 37)
        self.assertEqual(sheet.size, (840, 648))
        self.assertEqual(sheet.getpixel((62, 70)), (30, 40, 120))
        self.assertEqual(sheet.getpixel((422, 480)), (0, 0, 0))
        self.assertNotIn("quantity", data["slots"][0])

    def test_currency_cli_checks_foreground_before_connecting(self):
        folder = self.path.parent
        config = folder / "pc.env"
        config.write_text("WINDOWS_AGENT_HOST=127.0.0.1\n")
        result = subprocess.run(
            [str(ROOT / "Rules/PathOfExileSteam.exe/Tools/harness.sh"), "currency"],
            cwd=folder,
            env={
                **os.environ,
                "WINDOWS_AGENT_PC_ENV": str(config),
                "XDG_STATE_HOME": str(folder),
            },
            text=True,
            capture_output=True,
            input='{"foreground":{"executable_name":"Other.exe"}}',
            timeout=10,
        )
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(json.loads(result.stderr), {"code": "CURRENCY_CAPTURE"})
        self.assertFalse((folder / "windowsagent").exists())

    def test_flat_colours_are_not_artwork(self):
        self.frame(flat=True)
        with self.assertRaisesRegex(currency.StateError, "CURRENCY_PAGE_CHANGED"):
            currency.read_page(self.capture, self.invoke)

    def test_wrong_image(self):
        self.frame(False)
        with self.assertRaisesRegex(currency.StateError, "CURRENCY_PAGE_CHANGED"):
            currency.read_page(self.capture, self.invoke)

    def test_reject_invalid_evidence(self):
        self.frame()
        for target, key, value in [
            (self.capture, "sha256", "invalid"),
            (self.capture, "profile", "native-jpeg"),
            (self.capture["rule"], "status", "unmatched"),
            (self.out, "processId", 8),
            (self.report, "state", "FAILED"),
            (self.report["ruleVersion"], "generation", "b" * 64),
            (self.capture["rule"], "generation", None),
            (self.out, "capturedAt", "2026-01-01T00:00:12Z"),
            (self.out, "slots", self.out["slots"][:-1]),
            (self.out["crop"], "top", 169),
        ]:
            with self.subTest(key=key):
                old = target[key]
                target[key] = value
                with self.assertRaises(currency.StateError):
                    currency.read_page(self.capture, self.invoke)
                target[key] = old
