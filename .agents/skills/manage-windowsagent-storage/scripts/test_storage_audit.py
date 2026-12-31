"""Run with python3 -B from a checkout."""
import runpy
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve()
audit = runpy.run_path(str(HERE.with_name("storage-audit.py")))
inventory = audit["inventory"]


class AuditTest(unittest.TestCase):
    def setUp(self):
        scratch = HERE.parents[4] / ".scratch"
        scratch.mkdir(exist_ok=True)
        work = tempfile.TemporaryDirectory(dir=scratch, prefix="storage-audit-")
        self.addCleanup(work.cleanup)
        self.home = Path(work.name)
        self.repo = self.home / "repo"
        for name in ("Rules/Game.exe", "apps/viewer", "tools/my_tool"):
            (self.repo / name).mkdir(parents=True)
        self.root = self.home / ".local/state/windowsagent"

    def test_missing_is_read_only(self):
        rows = inventory(self.home, {}, self.repo)
        self.assertTrue(all(r["status"] == "missing" for r in rows))
        self.assertEqual(list(self.home.iterdir()), [self.repo])

    def test_ownership_links_and_totals(self):
        for folder in ("Core/data", "Rules/Game.exe/data", "Apps/viewer/state",
                       "Tools/my-tool/tmp", "Apps/unknown/logs", "Core/experiment",
                       "poe2/test-20261231", "poe2/userProfile"):
            path = self.root / folder
            path.mkdir(parents=True)
            (path / "fixture").write_bytes(b"abc")
        (self.root / "Core/link").symlink_to(self.home)
        (self.root / "Core/loose").write_bytes(b"x")
        before = {p: p.lstat().st_mtime_ns for p in self.root.rglob("*")}
        row = inventory(self.home, {}, self.repo, details=True)[0]
        self.assertEqual(before, {p: p.lstat().st_mtime_ns for p in self.root.rglob("*")})
        self.assertEqual((row["bytes"], row["symlinks"], row["errors"]), (25, 1, 0))
        self.assertEqual(row["folders"]["poe2"]["bytes"], 6)
        self.assertEqual(row["folders"]["poe2/test-20261231"]["bytes"], 3)
        self.assertEqual(row["groups"]["category/data"]["bytes"], 6)
        for key in ("unknown-owner", "outside-category", "category/tmp", "category/state",
                    "misplaced-file", "legacy/poe2/task-like", "legacy/poe2/userProfile"):
            self.assertEqual(row["groups"][key]["files"], 1)

    def test_override_and_linked_base(self):
        base = self.home / "alt"
        base.symlink_to(self.repo)
        rows = inventory(self.home, {"XDG_STATE_HOME": str(base)}, self.repo)
        self.assertEqual(rows[0]["status"], "symlink")
        self.assertEqual(rows[1]["root"], str(self.root))
        with self.assertRaises(ValueError):
            inventory(self.home, {"XDG_STATE_HOME": "relative"}, self.repo)


if __name__ == "__main__":
    unittest.main()
