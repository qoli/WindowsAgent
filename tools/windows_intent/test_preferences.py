import json
import os
from pathlib import Path
import subprocess
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

import preferences as prefs

EXE = "Game.exe"


class PreferenceTests(unittest.TestCase):
    def setUp(self):
        tmp = TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.home = Path(tmp.name).resolve()
        self.checkout = self.home / "checkout"
        for name in (EXE, "Other.exe"):
            folder = self.checkout / "Rules" / name
            folder.mkdir(parents=True)
            (folder / "rule.json").write_text('{"schemaVersion":7}')
        for item in (
            patch.object(prefs, "ROOT", self.checkout),
            patch.dict(os.environ, XDG_STATE_HOME=str(self.home / "state")),
        ):
            item.start()
            self.addCleanup(item.stop)

    def test_lifecycle(self):
        self.assertEqual(prefs.manage(EXE, "show")["revision"], 0)
        self.assertFalse((self.home / "state").exists())
        text = "## 裝備\n先看抗性\n\n## 地圖\n標出入口"
        prefs.manage(EXE, "set", 0, text)
        self.assertEqual(prefs.location(EXE).stat().st_mode & 0o777, 0o600)
        self.assertEqual(prefs.for_batch(EXE)["markdown"], text)
        self.assertEqual(prefs.for_batch("Other.exe")["markdown"], "")
        prefs.manage(EXE, "pause", 1)
        self.assertEqual(prefs.for_batch(EXE)["markdown"], "")
        updated = prefs.manage(EXE, "show")["markdown"].replace("抗性", "生命")
        prefs.manage(EXE, "set", 2, updated)
        self.assertFalse(prefs.for_batch(EXE)["enabled"])
        prefs.manage(EXE, "resume", 3)
        self.assertEqual(prefs.for_batch(EXE)["markdown"], updated)
        self.assertEqual(prefs.manage(EXE, "set", 4, updated)["revision"], 4)
        prefs.manage(EXE, "reset", 4)
        self.assertEqual(
            prefs.manage(EXE, "show"), dict(enabled=True, revision=5, markdown="")
        )
        for stale in (0, 4):
            with self.assertRaisesRegex(ValueError, "f9_revision_conflict"):
                prefs.manage(EXE, "set", stale, text)
        self.assertNotIn("地圖", prefs.location(EXE).read_text())

    def test_reject_invalid_writes(self):
        for exe in ("../Game.exe", "game.exe", "Missing.exe"):
            with self.assertRaises(ValueError):
                prefs.manage(exe, "set", 0, "bad")
        for body in ("", " ", "a\x00b", "a" * prefs.LIMIT):
            with self.assertRaises(ValueError):
                prefs.manage(EXE, "set", 0, body)
        self.assertEqual(prefs.for_batch(EXE)["revision"], 0)

    def test_storage_boundaries(self):
        for bad in ("relative", str(self.checkout / "state")):
            with patch.dict(os.environ, XDG_STATE_HOME=bad):
                with self.assertRaisesRegex(ValueError, "unsafe_f9_directory"):
                    prefs.manage(EXE, "set", 0, "bad")
        path = prefs.location(EXE, create=True)
        path.symlink_to(self.home / "unrelated")
        with self.assertRaisesRegex(ValueError, "unsafe_f9_preferences"):
            prefs.manage(EXE, "set", 0, "bad")
        path.unlink()
        path.parent.rmdir()
        path.parent.symlink_to(self.home)
        with self.assertRaisesRegex(ValueError, "unsafe_f9_directory"):
            prefs.for_batch(EXE)

    def test_interrupted_update(self):
        prefs.manage(EXE, "set", 0, "original")
        with patch("os.replace", side_effect=OSError):
            with self.assertRaises(OSError):
                prefs.manage(EXE, "set", 1, "updated")
        self.assertEqual(prefs.for_batch(EXE)["markdown"], "original")

    def test_skill_entry_across_processes(self):
        root = Path(__file__).resolve().parents[2]
        script = root / ".agents/skills/use-windows-intent/scripts/preferences"

        def run(action, *args, body=None):
            out = subprocess.run(
                [script, action, "--exe", "PathOfExileSteam.exe", *args],
                input=body,
                text=True,
                capture_output=True,
            )
            self.assertEqual(out.returncode, 0, out.stdout + out.stderr)
            return json.loads(out.stdout)

        saved = run("set", "--revision", "0", body="## 地圖\n只標入口")
        self.assertEqual(saved, run("show"))
