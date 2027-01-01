"""Offline tests. No Arc connection or real model is used."""

import base64
from contextlib import ExitStack
import http.server
import io
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import threading
import time
import unittest

from PIL import Image

from arc import Page
from bridge import Cancelled, Device, messages


class Surface(Page):
    w, h, changed, realm = 161, 97, False, 1

    def __init__(self):
        self.events = []
        self.pressed = threading.Event()
        self.released = False
        self.tap = False

    def guard(self):
        if self.changed:
            raise RuntimeError("document changed")

    def event_tap(self):
        self.tap = True

    def js(self, expr, **kw):
        return {}

    def call(self, method, **event):
        assert method == "Input.dispatchMouseEvent"
        self.events.append(event)
        if event["type"] == "mousePressed":
            self.pressed.set()
        if event["type"] == "mouseReleased":
            self.released = True

    def frame(self, *, encode_png=False):
        # The pixels change only once a release is actually observed.
        return (
            time.time_ns(),
            None,
            bytes([3, 2, 200 if self.released else 1, 0]) * (self.w * self.h),
        )


DRAG = {
    "type": "dispatch",
    "op": "DRAG",
    "from": [0, 0],
    "to": [160, 96],
    "durationMs": 64,
    "motion": "spring",
}


class PointerTests(unittest.TestCase):
    def test_reject_before_moving(self):
        p = Surface()
        for patch in (
            {"from": [True, 10]},
            {"to": [0, 97]},
            {"durationMs": 31},
            {"durationMs": 2001},
            {"motion": "unknown"},
            {"op": "PRESS"},
        ):
            with self.assertRaises(RuntimeError):
                p.project(DRAG | patch, lambda: None)
        p.changed = True
        with self.assertRaises(RuntimeError):
            p.project(DRAG, lambda: None)
        self.assertFalse(p.events)

    def test_stop_releases(self):
        p = Surface()

        def stop():
            if p.pressed.is_set():
                raise Cancelled()

        with self.assertRaises(Cancelled):
            p.project(DRAG, stop)
        self.assertEqual(
            [e["type"] for e in p.events],
            ["mouseMoved", "mousePressed", "mouseReleased"],
        )
        self.assertEqual(p.events[-1]["buttons"], 0)

    def test_literal_inputs(self):
        for op, n in (("CLICK", 3), ("MOVE", 1)):
            p = Surface()
            p.project({"type": "dispatch", "op": op, "from": [23, 65]}, lambda: None)
            self.assertEqual(len(p.events), n)
            self.assertTrue(all((e["x"], e["y"]) == (23, 65) for e in p.events))
        for motion in ("spring", "linear"):
            p = Surface()
            t = time.monotonic()
            p.project(DRAG | {"motion": motion}, lambda: None)
            self.assertGreaterEqual(time.monotonic() - t, 0.079)
            self.assertTrue(p.released)
            self.assertEqual((p.events[-1]["x"], p.events[-1]["y"]), (160, 96))

    def test_reject_malformed_records(self):
        for b in (b'{"op":1,"op":2}\n', b"{}", b"[]\n", b" " * 17000 + b"{}\n"):
            with self.assertRaises(RuntimeError):
                list(messages(io.BytesIO(b)))

    def test_no_unguarded_dispatch_or_replay(self):
        p = Surface()
        device = Device(p, p)
        device.seq = 4
        first = dict(type="preflight", id=1, sequence=2, epoch=1, op="DRAG")
        drag = dict(DRAG, id=2, sequence=3, epoch=1)
        for records in (
            [dict(drag, id=1)],
            [first, dict(drag, sequence=2)],
            [first, dict(drag, epoch=2)],
            [first, dict(drag, id=1)],
            [first, dict(drag, sequence=5)],
        ):
            a, b = socket.socketpair()
            with a, b, self.assertRaises(RuntimeError):
                device.actions(a, records)
        self.assertFalse(p.events)


@unittest.skipUnless(
    os.getenv("REALTIME_ACTION"), "set REALTIME_ACTION to the regular Go binary"
)
class BinaryTests(unittest.TestCase):
    def exercise(self, mode):
        surface = Surface()
        inputs = mode != "readonly"
        answers = (
            [
                "WAIT",
                "READY",
                "before",
                "DRAG source | destination",
                "0,0",
                "999,999",
                "READY",
                "after",
                "HANDOFF",
            ]
            if inputs
            else ["READY", "unchanged", "HANDOFF"]
        )
        observed = []
        errors = []

        class Model(http.server.BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_POST(self):
                data = json.loads(self.rfile.read(int(self.headers["content-length"])))
                images = []
                for piece in data["messages"][0]["content"]:
                    if piece["type"] == "image_url":
                        raw = base64.b64decode(piece["image_url"]["url"].split(",")[1])
                        with Image.open(io.BytesIO(raw)) as im:
                            images.append(im.getpixel((0, 0)))
                observed.append(images)
                msg = dict(role="assistant", content=answers.pop(0))
                obj = dict(
                    model=data["model"],
                    choices=[dict(index=0, message=msg, finish_reason="stop")],
                    usage=dict(prompt_tokens=10, completion_tokens=3),
                )
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(json.dumps(obj).encode())

        with ExitStack() as stack:
            root = Path(stack.enter_context(tempfile.TemporaryDirectory())).resolve()
            path = root / "dev"
            server = stack.enter_context(
                http.server.HTTPServer(("127.0.0.1", 0), Model)
            )
            thread = threading.Thread(
                target=server.serve_forever, args=(0.02,), daemon=True
            )
            thread.start()
            stack.callback(thread.join, 2)
            stack.callback(server.shutdown)
            config = dict(
                api="openai-chat-completions",
                model="fixture",
                apiKeyEnv="FIXTURE_ONLY",
                width=surface.w,
                height=surface.h,
                endpoint=f"http://127.0.0.1:{server.server_port}/v1/chat/completions",
            )
            (root / "config.json").write_text(json.dumps(config))
            task = dict(
                goal="Test fixture",
                observePrompt="Read color",
                guide="Inspect\nObserve the fixture.",
                condition="Changed",
            )
            doc = dict(task=task)
            if mode == "stop":
                doc["dragDurationMs"] = 2000
            if mode == "unsupported":
                doc["scope"] = dict(fullScreen=True, operations=["RIGHT"])
            (root / "task.json").write_text(json.dumps(doc))
            env = dict(
                os.environ, XDG_STATE_HOME=str(root / "state"), FIXTURE_ONLY="fixture"
            )
            args = [
                env["REALTIME_ACTION"],
                "--config",
                root / "config.json",
                "--episode",
                root / "task.json",
                "--out",
                root / "journal",
                "--task-name",
                "device fixture",
                "--device-socket",
                path,
                "--fps",
                "30",
            ]
            if inputs:
                args.append("--enable-input")
            check = subprocess.run(
                args + ["--check"], env=env, capture_output=True, timeout=10
            )
            self.assertEqual(check.returncode, 0, check.stderr)
            self.assertEqual(
                json.loads(check.stdout)["frameProtocol"], "frame-stream-v1"
            )
            self.assertFalse(observed)
            self.assertFalse((root / "journal").exists())
            conflict = subprocess.run(
                args + ["--check", "--origin", "http://localhost"],
                env=env,
                capture_output=True,
                timeout=10,
            )
            self.assertNotEqual(conflict.returncode, 0)
            listener = stack.enter_context(socket.socket(socket.AF_UNIX))
            listener.bind(str(path))
            path.chmod(0o600)
            listener.listen(2)
            listener.settimeout(6)
            log = io.StringIO()

            def serve():
                try:
                    Device(surface, surface, log).serve(listener)
                except Exception as e:
                    errors.append(e)

            bridge = threading.Thread(target=serve, daemon=True)
            bridge.start()
            with subprocess.Popen(
                args, env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE
            ) as proc:
                try:
                    if mode == "stop":
                        self.assertTrue(surface.pressed.wait(4))
                        (root / "journal/STOP").touch()
                    stdout, stderr = proc.communicate(timeout=12)
                finally:
                    if proc.poll() is None:
                        proc.kill()
            bridge.join(3)
            self.assertFalse(bridge.is_alive())
            self.assertFalse(errors, errors)
            result = json.loads(stdout.splitlines()[-1])
            self.assertTrue(
                json.loads((root / "journal/journal.json").read_text())["closed"]
            )
            if mode == "unsupported":
                self.assertNotEqual(proc.returncode, 0)
                self.assertFalse(observed or surface.events)
                return
            if mode == "stop":
                self.assertNotEqual(proc.returncode, 0)
                self.assertEqual(result["end"], "halt")
                self.assertTrue(surface.released)
                self.assertLess(surface.events[-1]["x"], 160)
                self.assertEqual(
                    sum(e["type"] == "mousePressed" for e in surface.events), 1
                )
                return
            self.assertEqual(proc.returncode, 0, stderr)
            self.assertFalse(answers)
            self.assertEqual(result["end"], "handoff")
            self.assertEqual(
                (result["inputs"], result["receipts"]), (int(inputs), int(inputs))
            )
            self.assertEqual(surface.tap, inputs)
            meta = json.loads((root / "journal/manifest.json").read_text())
            self.assertEqual(meta["device"]["name"], "arc-cdp")
            if inputs:
                self.assertEqual(
                    meta["configuration"]["scope"]["operations"],
                    ["CLICK", "MOVE", "DRAG"],
                )
                self.assertEqual(
                    [len(r) for r in observed], [4, 4, 1, 1, 1, 1, 4, 1, 1]
                )
                for i, images in enumerate(observed):
                    self.assertEqual(set(images), {(200 if i >= 6 else 1, 2, 3)})
                self.assertTrue(surface.released)
                self.assertEqual(
                    (surface.events[-1]["x"], surface.events[-1]["y"]), (160, 96)
                )
                rows = [json.loads(line) for line in log.getvalue().splitlines()]
                start = next(
                    i
                    for i, row in enumerate(rows)
                    if row.get("request", {}).get("type") == "dispatch"
                )
                end = next(i for i, row in enumerate(rows) if "observed" in row)
                self.assertTrue(any("frame" in row for row in rows[start + 1 : end]))
            else:
                self.assertFalse(surface.events)
                self.assertNotIn("actions", meta["device"])

    def test_production_runner(self):
        self.exercise("drag")

    def test_read_only(self):
        self.exercise("readonly")

    def test_cancel_while_pressed(self):
        self.exercise("stop")

    def test_scope_mismatch(self):
        self.exercise("unsupported")
