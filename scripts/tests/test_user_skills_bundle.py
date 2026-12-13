import importlib.util
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import unittest
import zipfile


ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "scripts" / "build-user-skills-bundle.py"
SPEC = importlib.util.spec_from_file_location("build_user_skills_bundle", SCRIPT)
MODULE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(MODULE)


class UserSkillsBundleTests(unittest.TestCase):
    def test_portable_pc_skill_has_no_game_workflows(self):
        with tempfile.TemporaryDirectory() as temporary:
            folder = Path(temporary)
            package = folder / "skills.zip"
            MODULE.build(ROOT / ".agents" / "skills", package)
            with zipfile.ZipFile(package) as archive:
                for name in archive.namelist():
                    if not name.startswith("use-windows-pc/"):
                        continue
                    content = name.encode() + b"\n" + archive.read(name)
                    self.assertNotRegex(
                        content.lower(),
                        rb"poe-?2|pathofexile|account:characters|\bggg\b|player-state|"
                        rb"ice[-_ ]shot|currency-scan|get-profile|list-characters|"
                        rb"get-skill-links|harnesscompositions",
                        name,
                    )
                    archive.extract(name, folder)
            scripts = folder / "use-windows-pc/scripts"
            command = [sys.executable, "-E", "-S", str(scripts / "companion_resident.py"), "--help"]
            help_text = subprocess.check_output(command, cwd=folder, text=True)
            self.assertIn("discover", help_text)
            self.assertIn("invoke", help_text)
            (scripts / "companion_trust.json").unlink()
            failed = subprocess.run(command, cwd=folder, capture_output=True, text=True)
            self.assertNotEqual(failed.returncode, 0)
            self.assertIn("Invalid Companion release pins", failed.stderr)

    def test_tailscale_skill_uses_a_portable_browser_contract(self):
        contents = (ROOT / ".agents" / "skills" / "tailscale-one-off-auth-key" / "SKILL.md").read_text(encoding="utf-8")
        self.assertNotIn("$arc-cdp-browser", contents)
        self.assertIn("interactive browser capability", contents)
        self.assertIn("Single-use", contents)
        self.assertIn("Ephemeral", contents)
        self.assertIn("local clipboard", contents)
        self.assertIn("Generating the key and enrolling the device are separate actions", contents)

    def test_bundle_contains_only_complete_stable_skills(self):
        with tempfile.TemporaryDirectory() as temporary:
            archive_path = Path(temporary) / "windowsagent-user-skills.zip"
            MODULE.build(ROOT / ".agents" / "skills", archive_path)
            with zipfile.ZipFile(archive_path) as archive:
                names = archive.namelist()
                top_level = {Path(name).parts[0] for name in names}
                self.assertEqual(top_level, set(MODULE.STABLE_SKILLS))
                for skill in MODULE.STABLE_SKILLS:
                    self.assertIn(f"{skill}/SKILL.md", names)
                self.assertIn("use-windows-pc/scripts/windowsagent_client.py", names)
                self.assertIn("use-windows-pc/references/setup.md", names)
                self.assertIn("use-visual-log/scripts/read-config.ps1", names)
                for forbidden in MODULE.FORBIDDEN_SKILLS:
                    self.assertFalse(any(name.startswith(forbidden + "/") for name in names))

    def test_bundled_markdown_links_resolve_inside_the_bundle(self):
        with tempfile.TemporaryDirectory() as temporary:
            archive_path = Path(temporary) / "windowsagent-user-skills.zip"
            MODULE.build(ROOT / ".agents" / "skills", archive_path)
            extract_root = Path(temporary) / "skills"
            with zipfile.ZipFile(archive_path) as archive:
                archive.extractall(extract_root)
            for markdown in extract_root.rglob("*.md"):
                contents = markdown.read_text(encoding="utf-8")
                for target in re.findall(r"\[[^]]+\]\(([^)]+)\)", contents):
                    if "://" in target or target.startswith("#"):
                        continue
                    resolved = (markdown.parent / target.split("#", 1)[0]).resolve()
                    self.assertTrue(resolved.exists(), f"unresolved bundle link {target} in {markdown}")

    def test_build_is_deterministic(self):
        with tempfile.TemporaryDirectory() as temporary:
            first = Path(temporary) / "first.zip"
            second = Path(temporary) / "second.zip"
            MODULE.build(ROOT / ".agents" / "skills", first)
            MODULE.build(ROOT / ".agents" / "skills", second)
            self.assertEqual(first.read_bytes(), second.read_bytes())

    def test_windows_checkout_preserves_portable_script_contract(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            sources = root / "skills"
            shutil.copytree(ROOT / ".agents" / "skills", sources)
            # Local development caches can still contain removed modules.
            scripts = sources / "use-windows-pc/scripts"
            for cache in (".ruff_cache", ".pytest_cache", "__pycache__"):
                (scripts / cache).mkdir(exist_ok=True)
                (scripts / cache / "fixture").write_bytes(b"local cache")
            (scripts / "orphan.pyc").write_bytes(b"stale bytecode")
            for skill in MODULE.STABLE_SKILLS:
                for path in (sources / skill).rglob("*"):
                    if path.is_file() and path.suffix in {".md", ".sh", ".py", ".ps1", ".yaml", ".yml", ".json"}:
                        path.write_bytes(path.read_bytes().replace(b"\r\n", b"\n").replace(b"\n", b"\r\n"))
                        path.chmod(0o644)
            windows_zip = root / "windows.zip"
            native_zip = root / "native.zip"
            MODULE.build(sources, windows_zip)
            MODULE.build(ROOT / ".agents" / "skills", native_zip)
            self.assertEqual(windows_zip.read_bytes(), native_zip.read_bytes())
            with zipfile.ZipFile(windows_zip) as archive:
                script = archive.getinfo("use-windows-pc/scripts/ps1.sh")
                self.assertEqual(script.create_system, 3)
                self.assertEqual((script.external_attr >> 16) & 0o777, 0o755)
                self.assertNotIn(b"\r\n", archive.read(script))


if __name__ == "__main__":
    unittest.main()
