from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / ".agents/skills/game-companion/scripts/checkpoint.py"
REQUEST = {
    "goal": "完成三站補給",
    "done_when": "三站都已入艙",
    "constraints": "保留回程燃料",
    "next": "核對第一站",
}


class GameCompanionTest(unittest.TestCase):
    def setUp(self):
        home = tempfile.TemporaryDirectory()
        self.addCleanup(home.cleanup)
        self.home = Path(home.name)
        self.db = self.home / ".local/state/game-companion/progress.sqlite3"

    def invoke(self, *argv, data=None, thread="voyager"):
        return subprocess.run(
            [sys.executable, str(SCRIPT), *argv],
            cwd=self.home,
            env=dict(
                os.environ,
                HOME=str(self.home),
                USERPROFILE=str(self.home),
                CODEX_THREAD_ID=thread,
            ),
            input=json.dumps(data, ensure_ascii=False) if data is not None else "",
            text=True,
            capture_output=True,
            timeout=15,
        )

    def ok(self, *args, **kwargs):
        completed = self.invoke(*args, **kwargs)
        self.assertEqual(completed.returncode, 0, completed.stderr)
        return json.loads(completed.stdout)

    def test_empty_lookup_does_not_create_private_state(self):
        self.assertEqual(self.ok("list"), [])
        self.assertEqual(self.ok("read", "trip"), {"slot": "trip", "rev": 0})
        self.assertNotEqual(
            self.invoke(
                "save", "trip", "--rev", "0", data=REQUEST, thread=""
            ).returncode,
            0,
        )
        self.assertFalse(self.db.exists())

    def test_failed_first_save_leaves_a_readable_empty_store(self):
        for bad in ({"goal": "unfinished"}, {"unknown": 3}, {"goal": "x" * 9000}):
            self.assertNotEqual(
                self.invoke("save", "trip", "--rev", "0", data=bad).returncode, 0
            )
            self.assertEqual(self.ok("list"), [])
        self.assertEqual(self.ok("save", "trip", "--rev", "0", data=REQUEST)["rev"], 1)
        if os.name == "posix":
            self.assertEqual(self.db.stat().st_mode & 0o077, 0)
            self.assertEqual(self.db.parent.stat().st_mode & 0o077, 0)

    def test_progress_does_not_replace_the_request(self):
        self.ok("save", "trip", "--rev", "0", data=REQUEST)
        self.ok(
            "save",
            "trip",
            "--rev",
            "1",
            data={"confirmed": "第一站已入艙", "next": "第二站"},
        )
        for field in ("goal", "done_when", "constraints"):
            result = self.invoke(
                "save", "trip", "--rev", "2", data={field: "修好讀取工具"}
            )
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(self.ok("read", "trip")[field], REQUEST[field])
        self.ok(
            "save",
            "trip",
            "--rev",
            "2",
            "--amend",
            data={"constraints": "保留雙倍燃料"},
        )
        saved = self.ok("read", "trip")
        self.assertEqual(saved["confirmed"], "第一站已入艙")
        self.assertEqual(saved["constraints"], "保留雙倍燃料")
        self.assertEqual(saved["rev"], 3)

    def test_repair_is_not_completion(self):
        self.ok(
            "save",
            "trip",
            "--rev",
            "0",
            data={**REQUEST, "work": "維修", "uncertain": "已發出訂單"},
        )
        finish = {"status": "done", "outcome": "三站均已核對入艙"}
        for patch in (
            {"status": "done"},
            {**finish, "work": ""},
            {**finish, "uncertain": ""},
        ):
            self.assertNotEqual(
                self.invoke("save", "trip", "--rev", "1", data=patch).returncode, 0
            )
        self.ok("save", "trip", "--rev", "1", data={"work": "", "status": "paused"})
        self.assertEqual(self.ok("read", "trip")["uncertain"], "已發出訂單")
        self.assertEqual(self.ok("list")[0]["status"], "paused")
        self.ok("save", "trip", "--rev", "2", data={**finish, "uncertain": ""})
        self.assertEqual(self.ok("list"), [])
        self.assertEqual(self.ok("list", "--all")[0]["status"], "done")
        self.assertNotIn("next", self.ok("read", "trip"))

    def test_cancel_keeps_unconfirmed_effect(self):
        self.ok("save", "trip", "--rev", "0", data={**REQUEST, "uncertain": "T6"})
        self.ok(
            "save",
            "trip",
            "--rev",
            "1",
            data={"status": "cancelled", "outcome": "玩家接手"},
        )
        self.assertEqual(self.ok("list"), [])
        self.assertEqual(self.ok("read", "trip")["uncertain"], "T6")

    def test_player_control_and_pending_checks_outlive_a_repair(self):
        self.ok(
            "save",
            "trip",
            "--rev",
            "0",
            data={
                **REQUEST,
                "checks": "停靠後核對貨艙與補給數量",
                "work": "維修組查回執",
                "control": "玩家",
            },
        )
        self.ok("save", "trip", "--rev", "1", data={"work": "", "next": "核對貨艙"})
        self.assertEqual(self.ok("list")[0]["status"], "active")
        self.assertEqual(self.ok("checks")[0]["checks"], "停靠後核對貨艙與補給數量")
        self.assertEqual(self.ok("checks", thread="other"), [])
        self.assertNotEqual(
            self.invoke(
                "save",
                "trip",
                "--rev",
                "2",
                data={"status": "done", "outcome": "只有離線測試"},
            ).returncode,
            0,
        )
        self.ok(
            "save",
            "trip",
            "--rev",
            "2",
            data={"status": "done", "outcome": "三站的貨艙數量均已核對", "checks": ""},
        )
        record = self.ok("read", "trip")
        self.assertEqual(record["control"], "玩家")
        self.assertEqual(self.ok("checks"), [])
        self.assertEqual(record["status"], "done")

    def test_conversation_and_slot_isolation(self):
        self.ok("save", "trip", "--rev", "0", data=REQUEST)
        self.ok("save", "campaign", "--rev", "0", data={**REQUEST, "goal": "探索"})
        self.assertEqual(self.ok("list", "--all", thread="other"), [])
        self.ok(
            "save",
            "trip",
            "--rev",
            "0",
            data={**REQUEST, "goal": "建城"},
            thread="other",
        )
        self.assertEqual(self.ok("read", "trip")["goal"], REQUEST["goal"])
        self.assertEqual(self.ok("read", "campaign")["goal"], "探索")
        self.assertEqual(self.ok("read", "trip", thread="other")["goal"], "建城")

    def test_new_game_can_hand_off_a_stage_without_inheriting_a_team(self):
        self.ok(
            "save",
            "other-game",
            "--rev",
            "0",
            data={**REQUEST, "checks": "上一款遊戲的驗收", "control": "玩家"},
        )
        self.ok("save", "trip", "--rev", "0", data=REQUEST)
        fresh = self.ok("read", "trip")
        for key in ("checks", "work", "control"):
            self.assertNotIn(key, fresh)
        self.ok(
            "save",
            "trip",
            "--rev",
            "1",
            data={"work": "操作子代理 核對第二站", "control": "操作子代理"},
        )
        self.ok(
            "save",
            "trip",
            "--rev",
            "2",
            data={
                "confirmed": "第一站完成",
                "uncertain": "第二站回執不明",
                "work": "交回航行開發線維修回執",
                "control": "已釋放",
                "next": "修復後重新核對第二站",
            },
        )
        self.ok(
            "save",
            "trip",
            "--rev",
            "3",
            data={"work": "操作子代理 接回補給任務", "control": "操作子代理"},
        )
        resumed = self.ok("read", "trip")
        self.assertEqual(resumed["goal"], REQUEST["goal"])
        self.assertEqual(resumed["uncertain"], "第二站回執不明")
        self.assertNotIn("checks", resumed)
        self.assertEqual(self.ok("read", "other-game")["rev"], 1)

    def test_concurrent_writes_cannot_lose_a_revision(self):
        self.ok("save", "trip", "--rev", "0", data=REQUEST)

        def update(note):
            return self.invoke("save", "trip", "--rev", "1", data={"next": note})

        with ThreadPoolExecutor(max_workers=2) as pool:
            attempts = list(pool.map(update, ("a", "b")))
        self.assertEqual(sorted(p.returncode for p in attempts), [0, 1])
        winning = "a" if attempts[0].returncode == 0 else "b"
        record = self.ok("read", "trip")
        self.assertEqual((record["rev"], record["next"]), (2, winning))


if __name__ == "__main__":
    unittest.main()
