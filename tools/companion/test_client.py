"""Exercise the standalone binary and bundled client. No Capture, account or game."""

import io
import json
import os
from pathlib import Path
import socket
import stat
import subprocess
import sys
import tempfile
import time
import unittest
from unittest import mock
import zipfile

ROOT = Path(__file__).resolve().parents[2]
SCRIPTS = ROOT / ".agents/skills/use-windows-pc/scripts"
sys.path.insert(0, str(SCRIPTS))
import companion_client as api  # noqa: E402


def port():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


class DirectCompanion(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        binary = os.environ.get("COMPANION_BIN")
        if not binary:
            work = tempfile.TemporaryDirectory()
            cls.addClassCleanup(work.cleanup)
            binary = Path(work.name) / "companion"
            subprocess.run(
                ["go", "build", "-o", binary, "./cmd/windows-companion"],
                cwd=ROOT,
                check=True,
            )
        cls.binary = Path(binary).resolve()

    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        self.cache = self.root / "cache"
        self.rule = "Sample Game.exe"
        self.skill = "analyze"
        self.rules = self.root / "Rules"
        self.folder = self.rules / self.rule / "Skills" / self.skill
        self.helper = self.folder / "scripts" / "read.py"
        self.helper.parent.mkdir(parents=True)
        self.helper.write_text("raise RuntimeError('never execute this file')\n")
        self.guide = "---\nname: analyze\ndescription: 分析指定檔案。\n---\nRead this file first.\n"
        (self.folder / "SKILL.md").write_text(self.guide)
        (self.rules / self.rule / "rule.json").write_text(
            json.dumps(
                {
                    "schemaVersion": 6,
                    "description": "Test",
                    "skills": ["Skills/analyze"],
                    "actions": {},
                    "registrations": {},
                    "runtimeProfiles": {},
                    "ephemeralActionSequence": {"allowedActions": []},
                }
            )
        )
        (self.rules / self.rule / "AGENTS.md").write_text("fixture")
        self.command = [self.binary, "--data-dir", self.root]
        self.port = port()
        health = port()
        while health == self.port:
            health = port()
        self.addr = f"http://127.0.0.1:{self.port}"
        self.client = api.Client(self.addr)
        self.service = subprocess.Popen(
            [
                *self.command,
                "--listen",
                f"127.0.0.1:{self.port}",
                "--health-listen",
                f"127.0.0.1:{health}",
            ]
        )
        self.addCleanup(self.stop)
        end = time.monotonic() + 10
        while True:
            self.assertIsNone(self.service.poll())
            try:
                self.client.get("/healthz")
                break
            except ConnectionRefusedError:
                if time.monotonic() >= end:
                    self.fail("Companion did not start")
                time.sleep(0.03)

    def stop(self):
        if self.service.poll() is None:
            self.service.terminate()
        self.service.wait(5)

    def offline(self):
        return json.loads(subprocess.check_output([*self.command, "--catalog"]))

    def test_download_cache_and_hot_reload(self):
        catalog = self.offline()
        self.assertEqual(catalog, self.client.catalog())
        self.assertEqual(catalog["rules"][0], self.client.catalog(self.rule))
        entry = catalog["rules"][0]["skills"][0]

        def fetch():
            return self.client.fetch(self.rule, self.skill, entry["sha256"], self.cache)

        self.assertEqual(self.client.get(entry["entry"]).decode(), self.guide)
        files, parent = fetch()
        self.assertEqual(files["scripts/read.py"], self.helper.read_bytes())
        folder = api.materialize(files, parent, self.skill)
        self.assertEqual((folder / "SKILL.md").read_text(), self.guide)
        with mock.patch.object(self.client, "get", wraps=self.client.get) as get:
            self.assertEqual(fetch(), (files, parent))
            get.assert_called_once_with("/v1/skills/Sample%20Game.exe")
        self.helper.write_text("# changed")
        with self.assertRaisesRegex(ValueError, "revision changed"):
            fetch()
        with self.assertRaisesRegex(ValueError, "revision changed"):
            self.client.get(entry["download"], entry["sha256"])
        new = self.offline()["rules"][0]["skills"][0]
        self.assertNotEqual(entry["sha256"], new["sha256"])
        newfiles, newparent = self.client.fetch(
            self.rule, self.skill, new["sha256"], self.cache
        )
        self.assertNotEqual(newparent, parent)
        self.assertEqual(newfiles["scripts/read.py"], b"# changed")
        self.assertEqual(
            (folder / "scripts/read.py").read_bytes(), files["scripts/read.py"]
        )
        self.assertIsNone(self.service.poll())

    def test_trust_boundaries(self):
        with self.assertRaisesRegex(ValueError, "Invalid Companion origin"):
            api.Client("https://127.0.0.1:8797")
        with self.assertRaisesRegex(ValueError, "trusted LAN"):
            api.Client("http://203.0.113.1:8797").catalog()
        with self.assertRaisesRegex(ValueError, "revision changed"):
            self.client.fetch(self.rule, self.skill, "0" * 64, self.cache)
        self.assertFalse(self.cache.exists())
        with self.assertRaisesRegex(ValueError, "Unreviewed"):
            self.client.get("/healthz", "0" * 64)
        entry = self.offline()["rules"][0]["skills"][0]
        files, parent = self.client.fetch(
            self.rule, self.skill, entry["sha256"], self.cache
        )
        folder = api.materialize(files, parent, self.skill)
        (folder / "scripts/read.py").write_text("# untrusted")
        with self.assertRaisesRegex(ValueError, "cache changed"):
            api.materialize(files, parent, self.skill)
        (parent / "package.zip").write_bytes(b"bad")
        with self.assertRaisesRegex(ValueError, "archive changed"):
            self.client.fetch(self.rule, self.skill, entry["sha256"], self.cache)

    def test_cli(self):
        def run(*args):
            return subprocess.check_output(
                [sys.executable, "-E", "-S", SCRIPTS / "companion_client.py", *args],
                text=True,
                env={
                    **os.environ,
                    "WINDOWS_AGENT_PC_ENV": str(self.root / "pc.env"),
                    "WINDOWS_AGENT_COMPANION_ORIGIN": self.addr,
                    "XDG_CACHE_HOME": str(self.cache),
                },
            )

        self.assertEqual(json.loads(run("catalog")), self.offline())
        entry = self.offline()["rules"][0]["skills"][0]
        flags = (
            "--rule",
            self.rule,
            "--skill",
            self.skill,
            "--sha256",
            entry["sha256"],
        )
        self.assertEqual(run("guide", *flags), self.guide)
        folder = Path(run("download", *flags).strip())
        self.assertEqual((folder / "SKILL.md").read_text(), self.guide)


class PackageTest(unittest.TestCase):
    def test_unsafe_archives(self):
        for path in (
            "../a",
            "analyze/../a",
            "other/SKILL.md",
            "analyze/.env",
            "analyze/C:/a",
            "analyze/a\\b",
            "analyze/link",
        ):
            with self.subTest(path=path):
                data = io.BytesIO()
                with zipfile.ZipFile(data, "w") as z:
                    for key in ("analyze/SKILL.md", path):
                        item = zipfile.ZipInfo(key)
                        item.external_attr = (
                            stat.S_IFLNK if key == "analyze/link" else stat.S_IFREG
                        ) << 16
                        z.writestr(item, b"contents")
                with self.assertRaisesRegex(ValueError, "Unsafe"):
                    api.members(data.getvalue(), "analyze")

    def test_catalog_cannot_choose_a_host(self):
        entry = {
            "name": "analyze",
            "description": "Test",
            "entry": "https://other.invalid",
            "download": "/v1/skills/Game.exe/analyze.zip",
            "sha256": "1" * 64,
        }
        with self.assertRaisesRegex(ValueError, "navigation"):
            api.validate_catalog([{"id": "Game.exe", "skills": [entry]}])
        for rule in ("..", "../Game.exe", "C:\\Game.exe", "https://host/game.exe"):
            with self.assertRaises(ValueError):
                api.rule_path(rule)
