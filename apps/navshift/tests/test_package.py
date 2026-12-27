"""Run from the WindowsAgent repository root with unittest discovery."""

import json
import os
import re
import shutil
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from apps.navshift.tools import package_windows as package


class NavshiftPackageTests(unittest.TestCase):
    def test_profile_matches_hud_class_ids(self):
        profile = package.manifest()
        self.assertEqual(profile["targetExecutable"], "navshift.exe")
        self.assertEqual(profile["inference"]["device"], "directml:0")
        self.assertEqual(profile["model"]["precision"], "fp16")
        # The HUD ranks controls by numeric class ID. Reordering labels needs review.
        source = (package.ROOT / "src/screen_parser.cpp").read_text(encoding="utf-8")
        table = source.split("labels[] = {", 1)[1].split("};", 1)[0]
        self.assertEqual(re.findall(r'L"([^"]+)"', table), profile["model"]["labels"])

    def test_profile_drift_is_rejected(self):
        with tempfile.TemporaryDirectory() as tmp:
            profile = json.loads(package.PROFILE.read_text(encoding="utf-8"))
            profile["model"]["sha256"] = "0" * 64
            altered = Path(tmp) / "altered.json"
            altered.write_text(json.dumps(profile), encoding="utf-8")
            with patch.object(package, "PROFILE", altered), self.assertRaisesRegex(ValueError, "pinned artifact"):
                package.manifest()

    def test_wrong_model_cannot_overwrite_release(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            archive = root / package.ARCHIVE
            archive.write_bytes(b"previous release")
            with self.assertRaisesRegex(ValueError, "SHA-256"):
                package.package(root, archive, root)
            self.assertEqual(archive.read_bytes(), b"previous release")
            self.assertEqual(list(root.iterdir()), [archive])

    def test_only_reviewed_profiles_and_app_are_installed(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "navshift.exe").touch()
            profiles = root / "profiles"
            profiles.mkdir()
            for name in ("app.ini", "default.ini", "RelicCoH3.exe.ini", "wasd.example.ini", "macros.example.ini", "xbox.example.ini"):
                shutil.copy2(package.ROOT / "profiles" / name, profiles)
            package.check_install(root)
            extra = profiles / "personal.ini"
            extra.touch()
            with self.assertRaisesRegex(ValueError, "install contents"):
                package.check_install(root)
            extra.unlink()
            (profiles / "app.ini").write_text("TaskSwitcher=None", encoding="utf-8")
            with self.assertRaisesRegex(ValueError, "differs from source"):
                package.check_install(root)

    def test_wrong_target_or_incomplete_publish_is_rejected(self):
        with self.assertRaisesRegex(ValueError, "win-x64"):
            package.worker_files({"runtimeTarget": {"name": "net8.0/win-arm64"}})
        target = "net8.0/win-x64"
        with self.assertRaisesRegex(ValueError, "Missing worker dependencies"):
            package.worker_files({"runtimeTarget": {"name": target}, "targets": {target: {}}})

    def test_directml_build_package_not_required_in_runtime_deps(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            restore = root / "worker/obj"
            restore.mkdir(parents=True)
            licenses = root / "licenses"
            licenses.mkdir()
            names = ["Microsoft.ML.OnnxRuntime.DirectML", "Microsoft.ML.OnnxRuntime.Managed",
                     "Microsoft.AI.DirectML", "Microsoft.NETCore.App.Runtime.win-x64"]
            libraries = {}
            for name in names:
                key = name + "/1.2.3"
                directory = root / key.lower()
                directory.mkdir(parents=True)
                (directory / "LICENSE").write_text(name, encoding="utf-8")
                if name != names[-1]:
                    libraries[key] = {"type": "package", "path": key.lower()}
            assets = {"libraries": libraries, "packageFolders": {str(root): {}}}
            (restore / "project.assets.json").write_text(json.dumps(assets), encoding="utf-8")
            framework = {"name": "Microsoft.NETCore.App", "version": "1.2.3"}
            runtime = {"runtimeOptions": {"includedFrameworks": [framework]}}
            (root / "Navshift.Parser.runtimeconfig.json").write_text(json.dumps(runtime), encoding="utf-8")
            with patch.object(package, "ROOT", root):
                package.copy_notices(licenses, root)
            self.assertEqual((licenses / "microsoft.ai.directml-LICENSE").read_text(), "Microsoft.AI.DirectML")

    @unittest.skipUnless(os.getenv("NAVSHIFT_TEST_PUBLISH"), "set NAVSHIFT_TEST_PUBLISH to a win-x64 publish")
    def test_real_worker_and_licenses(self):
        folder = Path(os.environ["NAVSHIFT_TEST_PUBLISH"])
        deps = json.loads((folder / "Navshift.Parser.deps.json").read_text(encoding="utf-8-sig"))
        files = package.worker_files(deps)
        self.assertEqual({name for name in files if name.lower().endswith(".exe")}, {"Navshift.Parser.exe"})
        self.assertTrue({"Navshift.Parser.dll", "ScreenParser.DirectML.dll", "DirectML.dll"} <= files)
        self.assertNotIn("DirectML.Debug.dll", files)
        for name in files:
            self.assertTrue((folder / name).is_file(), name)
        with tempfile.TemporaryDirectory() as tmp:
            package.copy_notices(Path(tmp), folder)
            self.assertTrue(list(Path(tmp).glob("microsoft.ai.directml-LICENSE*")))
