"""Synthetic images and a deterministic action event stream, with no PC access."""

import hashlib
import io
import json
import os
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock, patch

from PIL import Image

ROOT = Path(__file__).resolve().parents[2]
sys.path[:0] = [
    str(ROOT / "Rules/PathOfExileSteam.exe/Skills/poe2-snapshot/scripts"),
    str(ROOT / "Rules/PathOfExileSteam.exe/Tools"),
    str(ROOT / ".agents/skills/use-windows-pc/scripts"),
]
import poe2_snapshot as snapshot  # noqa: E402


def stamp(seconds):
    return f"2026-01-01T00:00:{seconds:02d}Z"


class Snapshot(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.folder = Path(work.name)
        self.frame = {
            "source": "resident-wgc",
            "processId": 7,
            "openedAt": stamp(1),
            "crop": {"left": 0, "top": 0, "width": 888, "height": 1148},
        }
        slots = [
            {"name": str(i), "x": 62 + 81 * (i % 9), "y": 70 + 90 * (i // 9)}
            for i in range(33)
        ]
        slots += [{"name": str(33 + i), "x": 287 + 90 * i, "y": 601} for i in range(4)]
        self.stash = {
            "schemaVersion": 1,
            "source": "resident-wgc",
            "processId": 7,
            "verifiedAt": stamp(12),
            "result": "COMPLETE",
            "tabCount": 2,
            "tabs": [
                {
                    "index": 1,
                    "layout": "QUAD",
                    "result": "COMPLETE",
                    "items": [{"name": "Example"}],
                },
                {"index": 2, "layout": "CURRENCY", "result": "IMAGE"},
            ],
            "currencyTab": 2,
            "currencyImage": {
                "schemaVersion": 1,
                "source": "resident-wgc",
                "processId": 7,
                "hud": "KEYBOARD",
                "capturedAt": stamp(11),
                "slots": slots,
                "crop": {"left": 22, "top": 169, "width": 840, "height": 648},
            },
        }
        self.ref = "act_test"
        self.count = 0
        self.inputs = {"modifier": "CTRL"}
        self.bad = None

    def capture(self, folder):
        self.count += 1
        panel = self.count == 1
        pic = Image.new("RGB", (2560, 1440), "red")
        if panel and self.bad != "title":
            pic.paste((255, 224, 125), (396, 76, 492, 78))
            for y in [90, 102]:
                pic.paste("black", (418, y, 439, y + 1))
        if not panel and self.bad != "rails":
            for n in range(4):
                pic.putpixel((309 + 90 * n, 733), (192, 192, 192))
                pic.putpixel((309 + 90 * n, 735), (0, 0, 0))
        path = Path(folder) / "capture.png"
        pic.save(path)
        at = 3 if panel else 13
        if self.bad == "late" and panel:
            at = 8
        if self.bad == "stale" and not panel:
            at = 9
        return {
            "id": f"cap_{self.count}",
            "foreground": {
                "executable_name": snapshot.RULE,
                "process_id": 8 if self.bad == "pid" else 7,
            },
            "rule": {
                "status": "matched",
                "id": snapshot.RULE,
                "generation": "a" * 64,
                "schemaVersion": 7,
            },
            "profile": "native-png",
            "include_cursor": False,
            "width": 2560,
            "height": 1440,
            "created_at": stamp(at),
            "image_path": str(path),
            "sha256": "bad"
            if self.bad == "digest"
            else hashlib.sha256(path.read_bytes()).hexdigest(),
        }

    def run_action(self, inputs, on_character):
        self.assertEqual(inputs, self.inputs)
        if self.bad != "missing":
            on_character(self.frame, self.ref)
        if self.bad == "duplicate":
            on_character(self.frame, self.ref)
        return {
            "invocationId": self.ref,
            "ruleVersion": {"generation": "a" * 64},
            "output": {
                "characterImage": {**self.frame, "verifiedAt": stamp(5)},
                "stash": self.stash,
            },
        }

    def run_snapshot(self):
        with patch.object(tempfile, "tempdir", str(self.folder)):
            return snapshot.snapshot(
                self.inputs, run=self.run_action, capture=self.capture
            )

    def test_two_crops_and_only_stash_json(self):
        result = self.run_snapshot()
        self.assertEqual(self.count, 2)
        char, stash = result["characterImage"], result["stash"]
        self.assertNotIn("level", char)
        report = Path(stash["json_path"])
        self.assertEqual(
            {p.name for p in report.parent.iterdir()},
            {"stash.json", "character.png", "currency.png"},
        )
        self.assertEqual(json.loads(report.read_text())["tabs"], self.stash["tabs"])
        for meta, size in [(char, (888, 1148)), (stash["currencyImage"], (840, 648))]:
            path = Path(meta["image_path"])
            self.assertEqual(
                meta["sha256"], hashlib.sha256(path.read_bytes()).hexdigest()
            )
            with Image.open(path) as pic:
                self.assertEqual(pic.size, size)
                if path.name == "currency.png":
                    self.assertEqual(pic.getpixel((422, 480)), (0, 0, 0))
        self.assertFalse(list(self.folder.rglob("capture.png")))

    def test_missing_currency_is_an_explicit_partial_with_no_second_capture(self):
        self.stash.update(
            result="PARTIAL",
            tabs=self.stash["tabs"][:1],
            tabCount=1,
            currencyTab=None,
            currencyImage=None,
        )
        result = self.run_snapshot()
        self.assertEqual(self.count, 1)
        self.assertIsNone(result["stash"]["currencyImage"])
        folder = Path(result["stash"]["json_path"]).parent
        self.assertEqual(
            {p.name for p in folder.iterdir()}, {"character.png", "stash.json"}
        )

    def test_contradictory_coverage_does_not_publish(self):
        self.stash["tabs"][0]["result"] = "PARTIAL"
        with self.assertRaisesRegex(snapshot.StateError, "SNAPSHOT_TAB_RESULTS"):
            self.run_snapshot()
        self.assertEqual(self.count, 1)
        self.assertFalse(list(self.folder.iterdir()))

    def test_watch_failure_stops_once_and_keeps_the_original_error(self):
        path = "/v1/action-invocations/" + self.ref
        accepted = io.BytesIO(
            json.dumps(
                {
                    "invocationId": self.ref,
                    "actionId": snapshot.ACTION,
                    "ruleId": snapshot.RULE,
                    "ruleVersion": {"generation": "a" * 64},
                    "runtime": snapshot.RUNTIME,
                    "watch": {"afterCursor": 0, "url": path + "/events?after=0"},
                    "stop": {"method": "POST", "url": path + "/stop"},
                }
            ).encode()
        )
        accepted.headers = {"Location": path}
        accepted.status = 202
        origin = "http://localhost"
        with (
            patch.dict(os.environ, WINDOWS_AGENT_HTTP_ORIGIN=origin),
            patch.object(snapshot.agent, "health"),
            patch.object(
                snapshot.agent,
                "request",
                side_effect=[
                    io.BytesIO(
                        json.dumps(
                            dict(
                                ruleId=snapshot.RULE,
                                schemaVersion=7,
                                generation="a" * 64,
                                supportsExpectedRule=True,
                            )
                        ).encode()
                    ),
                    accepted,
                    io.BytesIO(),
                    snapshot.agent.ClientError("connection lost"),
                ],
            ) as request,
            patch("sys.stderr", new_callable=io.StringIO) as error,
            self.assertRaisesRegex(snapshot.StateError, "SNAPSHOT_MISSING_TERMINAL"),
        ):
            snapshot.invoke(self.inputs, Mock())
        self.assertIn(self.ref, error.getvalue())
        self.assertEqual(
            [c.args[1:3] for c in request.call_args_list],
            [
                ("GET", origin + "/v1/rules/" + snapshot.RULE + "/status"),
                ("POST", origin + "/v1/actions/invoke"),
                ("GET", origin + path + "/events?after=0"),
                ("POST", origin + path + "/stop"),
            ],
        )

    def test_must_match_window_title_pid_and_layout(self):
        for bad in (
            "late",
            "stale",
            "missing",
            "duplicate",
            "title",
            "pid",
            "digest",
            "rails",
        ):
            with self.subTest(bad=bad), self.assertRaises(snapshot.StateError):
                self.bad = bad
                self.count = 0
                self.run_snapshot()
        self.assertFalse(list(self.folder.iterdir()))

    def test_watch_is_bound_to_invocation(self):
        def line(n, typ, ref=self.ref):
            return json.dumps(
                {
                    "sessionId": ref,
                    "correlationId": ref,
                    "source": {
                        "instanceId": ref,
                        "moduleId": snapshot.ACTION,
                        "runtime": snapshot.RUNTIME,
                    },
                    "sequence": n,
                    "eventId": str(n),
                    "causationId": str(n - 1) if n > 1 else None,
                    "type": typ,
                    "payload": self.frame,
                }
            ).encode()

        start = line(1, "action.started")
        ready = line(2, "action.poe2.character-frame")
        done = line(3, "action.completed")
        fn = Mock()
        snapshot.watch([start, ready, done], self.ref, 0, fn)
        fn.assert_called_once_with(self.frame, self.ref)
        for rows in [
            [ready, done],
            [start, ready],
            [start, ready, done, done],
            [start, ready, ready, done],
            [start, line(2, "action.completed", "foreign")],
        ]:
            with self.assertRaises(snapshot.StateError):
                snapshot.watch(rows, self.ref, 0, fn)

    def test_no_implicit_binding_or_invocation(self):
        with patch.object(snapshot.agent, "request") as request:
            for v in [{}, {"modifier": "other"}, {"modifier": "CTRL", "click": True}]:
                with self.assertRaises(snapshot.StateError):
                    snapshot.invoke(v, Mock())
            request.assert_not_called()
