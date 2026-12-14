"""Check local PoE2 Skill ownership and launcher isolation without game access."""

import ast
import json
import os
import re
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

WORKSPACE = Path(__file__).resolve().parents[2] / "Rules/PathOfExileSteam.exe"
SKILLS = WORKSPACE / "Skills"
TOOLS = WORKSPACE / "Tools"


def imports(path):
    names = set()
    for node in ast.walk(ast.parse(path.read_text(encoding="utf-8"))):
        if isinstance(node, ast.ImportFrom):
            names.add(node.module)
        elif isinstance(node, ast.Import):
            names.update(a.name for a in node.names)
    return names


class SkillBoundaryTests(unittest.TestCase):
    def test_local_routes_and_owned_assets(self):
        guide = (WORKSPACE / "AGENTS.md").read_text(encoding="utf-8")
        entries = set(SKILLS.glob("*/SKILL.md"))
        self.assertEqual(
            {p.relative_to(WORKSPACE).as_posix() for p in entries},
            set(re.findall(r"\]\((Skills/[^/]+/SKILL\.md)\)", guide)),
        )
        for entry in entries:
            self.assertIn(
                f"[{entry.parent.name}]({entry.relative_to(WORKSPACE).as_posix()})",
                guide,
            )
            text = entry.read_text(encoding="utf-8")
            self.assertIn(f"\nname: {entry.parent.name}\n", text)
            for path in re.findall(r"\]\(([^)]+)\)", text):
                if path.startswith("https://"):
                    continue
                target = (entry.parent / path.split("#")[0]).resolve()
                self.assertTrue(target.is_relative_to(WORKSPACE), path)
                self.assertTrue(target.is_file(), target)
            for part in ("scripts", "assets"):
                for owned in (entry.parent / part).glob("*"):
                    if owned.is_file() and not owned.name.startswith("."):
                        self.assertIn(f"]({part}/{owned.name})", text)

    def test_transport_and_offline_analysis_are_independent(self):
        owners = {p.stem for p in SKILLS.glob("*/scripts/*.py")}
        for src in TOOLS.glob("*.py"):
            if src.name != "poe2_offline.py":  # The offline CLI composes two Skills.
                self.assertFalse(imports(src) & owners, src)
        for src in SKILLS.glob("*/scripts/*.py"):
            names = imports(src)
            if src.name not in {
                "poe2_snapshot.py",
                "poe2_currency.py",
                "poe2_cleanup.py",
            }:
                self.assertFalse(
                    names & {"windowsagent_client", "poe2_rule", "poe2_stream"}, src
                )
        policy = SKILLS / "poe2-stash-cleanup/scripts/poe2_cleanup_policy.py"
        self.assertFalse(imports(policy) & owners)
        profile = SKILLS / "poe2-player-profile/scripts/poe2_player_state.py"
        self.assertNotIn("poe2_build_progress", imports(profile))

    def test_shared_tools_have_documented_owners(self):
        index = (TOOLS / "README.md").read_text(encoding="utf-8")
        for helper in TOOLS.iterdir():
            if helper.suffix in (".py", ".sh"):
                self.assertIn(f"]({helper.name})", index)

    def test_profile_only_needs_its_owner_and_common_tools(self):
        # Exercise a minimal checkout. There is no PC configuration, build
        # checklist, client, link reader or sibling workflow to import.
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            shutil.copytree(TOOLS, root / "Tools")
            profile = root / "Skills/poe2-player-profile"
            shutil.copytree(SKILLS / profile.name, profile)
            result = subprocess.run(
                [str(root / "Tools/harness.sh"), "player-state"],
                cwd=root,
                env={**os.environ, "WINDOWS_AGENT_PC_ENV": str(root / "absent")},
                text=True,
                input=(profile / "references/evidence.json").read_text(),
                capture_output=True,
                timeout=10,
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertNotIn("build", json.loads(result.stdout))

    def test_live_commands_reject_invalid_requests_before_connecting(self):
        with tempfile.TemporaryDirectory() as tmp:
            config = Path(tmp) / "pc.env"
            config.write_text("WINDOWS_AGENT_HOST=127.0.0.1\n")
            for command in ("snapshot", "cleanup"):
                with self.subTest(command=command):
                    result = subprocess.run(
                        [str(TOOLS / "harness.sh"), command],
                        cwd=tmp,
                        env={**os.environ, "WINDOWS_AGENT_PC_ENV": str(config)},
                        text=True,
                        input="{}",
                        capture_output=True,
                        timeout=10,
                    )
                    self.assertNotEqual(result.returncode, 0)
                    self.assertEqual(
                        json.loads(result.stderr)["code"], "INVALID_STATE_INPUT"
                    )
                    self.assertFalse(result.stdout)
