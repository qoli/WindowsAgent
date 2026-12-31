"""Exercise the skill CLI with an isolated, no-turn Codex App Server double."""

from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
import uuid


SCRIPT = (
    Path(__file__).resolve().parents[2]
    / ".agents/skills/game-companion/scripts/route.py"
)

SERVER = r"""#!/usr/bin/env python3
import json, os, sys, uuid
from pathlib import Path

assert sys.argv[1:] == ["app-server", "--stdio"]
home = Path.home()
fault = os.getenv("FIXTURE_FAULT")
cwd = os.getcwd()
for line in sys.stdin:
    request = json.loads(line)
    method = request["method"]
    p = request.get("params", {})
    with (home / "calls").open("a") as calls:
        print(method, file=calls)
    result = {}
    if method == "initialized":
        continue
    if method == "config/read":
        result["config"] = {"approval_policy": "on-request" if fault == "prompt" else "never",
                             "sandbox_mode": "danger-full-access"}
    elif method == "thread/start":
        assert p == {"cwd":cwd,"ephemeral":False,"sandbox":"danger-full-access","approvalPolicy":"never"}
        uid = str(uuid.uuid4())
    elif method in ("thread/resume", "thread/read"):
        uid = p["threadId"]
        assert (home / uid).is_file()
    elif method == "thread/name/set":
        assert p["name"]
        (home / p["threadId"]).touch()
    else:
        assert method == "initialize", method
    if method in ("thread/start", "thread/resume", "thread/read"):
        result["thread"] = {"cwd":cwd,"id":uid,"ephemeral":False,"source":"vscode"}
        result["thread"]["path"] = str(home / ".codex" / "sessions" / (uid + ".jsonl"))
        if fault == "archived":
            result["thread"]["path"] = "/archived_sessions/offline"
        if fault == "subagent":
            result["thread"]["parentThreadId"] = "parent"
        if fault == "mismatch":
            result["thread"]["id"] = str(uuid.uuid4())
        if method != "thread/read":
            result.update(cwd=cwd, approvalPolicy="never",
                          sandbox={"type":"workspaceWrite" if fault == method else "dangerFullAccess"})
    print(json.dumps({"id":request["id"],"result":result}),flush=True)
"""


@unittest.skipUnless(
    os.name == "posix", "Game Companion local harness uses POSIX locks"
)
class ThreadRoutingTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.home = Path(temporary.name).resolve()
        self.config = self.home / ".config/game-companion/config.json"
        executable = self.home / "codex"
        executable.write_text(SERVER)
        executable.chmod(0o700)

    def run_route(self, *args, fail=False, fault="", cwd=None, owner="synthetic-main"):
        result = subprocess.run(
            [sys.executable, "-B", str(SCRIPT), *args],
            cwd=cwd or self.home,
            env=dict(
                os.environ,
                HOME=str(self.home),
                CODEX_HOME=str(self.home / ".codex"),
                CODEX_THREAD_ID=owner,
                FIXTURE_FAULT=fault,
                PATH=str(self.home) + os.pathsep + os.environ["PATH"],
            ),
            text=True,
            capture_output=True,
            timeout=20,
        )
        if fail:
            self.assertNotEqual(result.returncode, 0)
            self.assertNotIn("Traceback", result.stderr)
            return result.stderr
        self.assertEqual(result.returncode, 0, result.stderr)
        return json.loads(result.stdout)

    def calls(self):
        return (self.home / "calls").read_text().splitlines()

    def test_no_preallocation_and_concurrent_same_line(self):
        self.assertEqual(self.run_route("show", "Game.exe")["development"], {})
        self.assertFalse((self.home / "calls").exists())
        with ThreadPoolExecutor(max_workers=2) as pool:
            pair = list(
                pool.map(
                    lambda key: self.run_route("action", key), ("Game.exe", "game.exe")
                )
            )
        self.assertEqual(pair[0]["threadId"], pair[1]["threadId"])
        self.assertEqual(sum(task["created"] for task in pair), 1)
        self.assertEqual(self.calls().count("thread/start"), 1)
        self.assertNotIn("turn/start", self.calls())
        self.assertEqual(self.config.stat().st_mode & 0o077, 0)
        self.assertEqual(self.config.parent.stat().st_mode & 0o077, 0)

    def test_multiple_lines_and_exploration_use_separate_uuids(self):
        uid = self.run_route("action", "Game", "--scope", "交易")["threadId"]
        nav = self.run_route("action", "Game", "--line", "nav", "--scope", "導航")[
            "threadId"
        ]
        other = self.run_route("action", "Another")["threadId"]
        research = [
            self.run_route("research", "Game", "--topic", "評估路線")["threadId"]
            for _ in range(2)
        ]
        self.assertEqual(len({uid, nav, other, *research}), 5)
        self.assertEqual(self.run_route("action", "Game")["threadId"], uid)
        self.assertEqual(
            self.run_route("action", "Game", "--line", "nav")["threadId"], nav
        )
        entry = self.run_route("show", "Game")
        self.assertEqual(entry["development"]["nav"]["scope"], "導航")
        self.assertEqual(entry["researchCount"], 2)
        self.assertEqual(self.calls().count("thread/start"), 5)
        self.assertEqual(self.calls().count("thread/resume"), 5)

    def test_bind_only_reuses_an_existing_assigned_conversation(self):
        uid = str(uuid.uuid4())
        (self.home / uid).touch()
        self.run_route("bind", "Game", uid, "--scope", "物品操作")
        self.assertEqual(
            self.run_route("action", "Game", owner="different-main")["threadId"], uid
        )
        self.run_route("bind", "Game", str(uuid.uuid4()), fail=True)
        self.run_route("bind", "Other", uid, fail=True)
        self.run_route("action", "Game", fail=True, owner=uid)
        self.assertNotIn("thread/start", self.calls())

    def test_effective_permissions_before_and_after_reopening(self):
        for fault in ("prompt", "thread/start", "thread/resume"):
            with self.subTest(fault=fault):
                message = self.run_route("action", "Game", fail=True, fault=fault)
                self.assertIn("Full Access", message)
                self.assertFalse(self.config.exists())
        self.assertEqual(self.calls().count("thread/start"), 2)
        self.assertNotIn("turn/start", self.calls())

    def test_activated_turn_is_checked_separately_from_provisioning(self):
        uid = self.run_route("research", "Game", "--topic", "航線")["threadId"]
        path = self.home / ".codex" / "sessions" / (uid + ".jsonl")
        path.parent.mkdir(parents=True)
        meta = {"type": "session_meta", "payload": {"id": uid}}
        path.write_text(json.dumps(meta) + "\n")
        self.assertEqual(
            self.run_route("access", "Game", uid)["firstTurnAccess"], "pending"
        )
        self.run_route("access", "Other", uid, fail=True)
        for policy, sandbox, ok in (
            ("on-request", "danger-full-access", False),
            ("never", "workspace-write", False),
            ("never", "danger-full-access", True),
        ):
            turn = {
                "type": "turn_context",
                "payload": {
                    "cwd": str(self.home),
                    "approval_policy": policy,
                    "sandbox_policy": {"type": sandbox},
                },
            }
            path.write_text(json.dumps(meta) + "\n" + json.dumps(turn) + "\n")
            result = self.run_route("access", "Game", uid, fail=not ok)
            if ok:
                self.assertEqual(result["firstTurnAccess"], "Full Access")
        self.assertNotIn("turn/start", self.calls())

    def test_invalid_existing_route_never_creates_a_replacement(self):
        self.run_route("action", "Game")
        original = self.config.read_bytes()
        for fault in ("mismatch", "archived", "subagent"):
            self.run_route("action", "Game", fail=True, fault=fault)
        another = self.home / "other"
        another.mkdir()
        self.run_route("action", "Game", fail=True, cwd=another)
        self.assertEqual(self.config.read_bytes(), original)
        self.assertEqual(self.calls().count("thread/start"), 1)

    def test_bad_config_is_preserved(self):
        self.config.parent.mkdir(parents=True)
        self.config.write_text("{")
        self.run_route("research", "Game", "--topic", "新機制", fail=True)
        self.assertEqual(self.config.read_text(), "{")
        self.assertFalse((self.home / "calls").exists())


if __name__ == "__main__":
    unittest.main()
