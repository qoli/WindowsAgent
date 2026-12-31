"""Offline EXE authoring and private Windows F9 profile operations."""

import argparse
import json
from pathlib import Path
import tempfile
import unittest
from unittest import mock

import pc


class IntentRuleTests(unittest.TestCase):
    exe = "Demo Client.exe"

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name) / "Rules"
        self.root.mkdir()
        self.folder = self.root / self.exe
        self.config = self.folder / "Intent" / "config.json"

    def test_new_identity_only_then_existing_workspace(self):
        with self.assertRaisesRegex(ValueError, "invalid_rule_owner"):
            pc.init_rule(self.exe, self.root)
        self.assertFalse(self.folder.exists())
        pc.init_rule(self.exe, self.root, new_workspace=True)
        original = (self.folder / "rule.json").read_bytes()
        manifest = json.loads(original)
        self.assertEqual(manifest["schemaVersion"], 7)
        for key in ("runtimeProfiles", "actions", "registrations"):
            self.assertEqual(manifest[key], {})
        self.assertEqual(manifest["ephemeralActionSequence"]["allowedActions"], [])
        self.assertTrue((self.folder / "AGENTS.md").is_file())
        self.config.unlink()
        self.config.parent.rmdir()
        pc.init_rule(self.exe, self.root)
        self.assertEqual((self.folder / "rule.json").read_bytes(), original)
        rule = pc.intent_rule(self.exe, self.root)
        self.assertEqual(rule["targetExecutable"], self.exe)
        self.assertFalse(rule["visualLog"])
        self.assertEqual(rule["osd"], {"preferredPosition": [12, 82], "maxTags": 3})

    def test_no_overwrite_or_case_collision(self):
        pc.init_rule(self.exe, self.root, new_workspace=True)
        self.config.write_text("local changes")
        with self.assertRaisesRegex(ValueError, "intent_rule_exists"):
            pc.init_rule(self.exe, self.root)
        for name in (self.exe, self.exe.upper()):
            with self.assertRaisesRegex(ValueError, "rule_workspace_exists"):
                pc.init_rule(name, self.root, new_workspace=True)
        with self.assertRaisesRegex(ValueError, "invalid_rule_owner"):
            pc.init_rule(self.exe.lower(), self.root)
        self.assertEqual(self.config.read_text(), "local changes")

    def test_reject_paths_devices_and_wrong_owners(self):
        for exe in (
            "../A.exe",
            "X:\\A.exe",
            "CON.exe",
            "LPT1.exe",
            "a",
            "字" * 100 + ".exe",
        ):
            with (
                self.subTest(exe=exe),
                self.assertRaisesRegex(ValueError, "invalid_executable"),
            ):
                pc.init_rule(exe, self.root, new_workspace=True)
        self.folder.mkdir()
        manifest = self.folder / "rule.json"
        for value in (6, 7.0, None):
            manifest.write_text(json.dumps({"schemaVersion": value}))
            with self.assertRaisesRegex(ValueError, "invalid_rule_owner"):
                pc.init_rule(self.exe, self.root)
        self.assertFalse(self.config.parent.exists())

    def test_never_follow_links_or_write_through_them(self):
        outside = self.root.parent / "unrelated"
        outside.mkdir()
        owner = outside / "rule.json"
        owner.write_text('{"schemaVersion":7}')
        self.folder.symlink_to(outside)
        with self.assertRaisesRegex(ValueError, "invalid_rule_owner"):
            pc.init_rule(self.exe, self.root)
        self.folder.unlink()
        self.folder.mkdir()
        manifest = self.folder / "rule.json"
        manifest.symlink_to(owner)
        with self.assertRaisesRegex(ValueError, "invalid_rule_owner"):
            pc.init_rule(self.exe, self.root)
        manifest.unlink()
        manifest.write_bytes(owner.read_bytes())
        self.config.parent.symlink_to(outside)
        with self.assertRaisesRegex(ValueError, "invalid_intent_directory"):
            pc.init_rule(self.exe, self.root)
        self.config.parent.unlink()
        self.config.parent.mkdir()
        self.config.symlink_to(owner)
        with self.assertRaisesRegex(ValueError, "intent_rule_exists"):
            pc.init_rule(self.exe, self.root)
        with self.assertRaisesRegex(ValueError, "missing_intent_rule"):
            pc.intent_rule(self.exe, self.root)
        self.assertEqual(list(outside.iterdir()), [owner])
        self.assertEqual(owner.read_text(), '{"schemaVersion":7}')

    def test_only_reviewable_f9_configuration(self):
        pc.init_rule(self.exe, self.root, new_workspace=True)
        rule = pc.intent_rule(self.exe, self.root)
        for change in (
            {"hotkey": "F8"},
            {"schemaVersion": True},
            {"targetExecutable": "Another.exe"},
            {"threadId": "not-a-destination"},
            {"defaultPrompt": "legacy question"},
            {"visualLog": 1},
            {"osd": dict(pc.DEFAULT_OSD, maxTags=4)},
            {"osd": dict(pc.DEFAULT_OSD, preferredPosition=[-1, 1000])},
        ):
            with self.subTest(change=change), self.assertRaises(ValueError):
                self.config.write_text(json.dumps({**rule, **change}))
                pc.intent_rule(self.exe, self.root)


class ProfileOperationTests(unittest.TestCase):
    exe = "Second.exe"

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        pc.init_rule(self.exe, self.root, new_workspace=True)
        self.path = r"C:\Private Folder\Second.exe"
        # Previously bound profiles must survive operations on another EXE.
        self.primary = dict(
            version=1,
            enabled=True,
            route="a" * 32,
            executable="First.exe",
            path=r"C:\Private Folder\First.exe",
            prompt="private question",
            osd=pc.DEFAULT_OSD,
            visualLog=False,
        )
        self.data = {"additional": [], **self.primary}

    def apply(self, action, exe, active=False):
        args = argparse.Namespace(action=action, exe=exe)
        resolve = pc.intent_rule
        with (
            mock.patch.object(pc, "require_stopped") as stopped,
            mock.patch.object(pc, "existing", return_value=self.data),
            mock.patch.object(pc, "SFTP") as transfer,
            mock.patch.object(pc, "foreground", return_value=self.path) as foreground,
            mock.patch.object(
                pc, "intent_rule", side_effect=lambda e: resolve(e, self.root)
            ),
            mock.patch.object(pc, "replace") as replace,
            mock.patch("builtins.print"),
        ):
            inactive = transfer.return_value.__enter__.return_value.require_inactive
            if active:
                inactive.side_effect = ValueError("active_batches")
            try:
                pc.deploy("folder", self.root, args)
            except ValueError:
                replace.assert_not_called()
                raise
            stopped.assert_called_once()
            inactive.assert_called_once()
            if action == "add-exe":
                foreground.assert_called_once_with(self.exe)
            else:
                foreground.assert_not_called()
            replace.assert_called_once()
            _, _, name, payload, new = replace.call_args.args
            self.assertEqual((name, new), ("F9/profile.json", False))
            self.data = json.loads(payload)
            self.assertEqual(pc.profiles(self.data)[0], self.primary)

    def test_add_refresh_remove_and_redacted_readback(self):
        self.apply("add-exe", self.exe)
        added = self.data["additional"][0]
        self.assertEqual(added["path"], self.path)
        self.assertFalse(added["visualLog"])
        rows = pc.describe_profiles(self.data, self.root)
        self.assertEqual([row["primary"] for row in rows], [True, False])
        self.assertEqual(
            [row["workspace"] for row in rows], ["invalid_rule_owner", "matches"]
        )
        for secret in (
            added["route"],
            self.primary["route"],
            "Private Folder",
            "private question",
        ):
            self.assertNotIn(secret, json.dumps(rows))
        with self.assertRaisesRegex(ValueError, "duplicate_executable"):
            self.apply("add-exe", self.exe.lower())
        added["enabled"] = False
        added["prompt"] = "old question"
        self.assertEqual(
            pc.describe_profiles(self.data, self.root)[1]["workspace"], "matches"
        )
        self.assertEqual(added["prompt"], "old question")
        config = self.root / self.exe / "Intent/config.json"
        rule = json.loads(config.read_text())
        self.assertNotIn("defaultPrompt", rule)
        rule["osd"]["maxTags"] = 1
        config.write_text(json.dumps(rule))
        self.assertEqual(
            pc.describe_profiles(self.data, self.root)[1]["workspace"], "different"
        )
        self.apply("refresh-rule", self.exe)
        updated = self.data["additional"][0]
        self.assertFalse(updated["enabled"])
        self.assertEqual(updated["path"], self.path)
        self.assertNotEqual(updated["route"], added["route"])
        self.assertEqual(updated["prompt"], "F9")
        self.assertEqual(updated["osd"], rule["osd"])
        self.assertFalse(updated["visualLog"])
        self.assertEqual(
            pc.describe_profiles(self.data, self.root)[1]["workspace"], "matches"
        )
        self.apply("remove-exe", self.exe)
        self.assertEqual(self.data["additional"], [])

    def test_no_writes_if_active_wrong_foreground_or_removing_primary(self):
        with self.assertRaisesRegex(ValueError, "active_batches"):
            self.apply("add-exe", self.exe, active=True)
        with self.assertRaisesRegex(ValueError, "secondary_not_found"):
            self.apply("remove-exe", self.primary["executable"])
        with self.assertRaisesRegex(ValueError, "unknown_executable"):
            self.apply("refresh-rule", self.exe)
        self.path = r"C:\Private Folder\Wrong.exe"
        with self.assertRaisesRegex(ValueError, "wrong_foreground"):
            self.apply("add-exe", self.exe)
