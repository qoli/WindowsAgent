"""Offline tests. No Arc connection or real model is used."""

import base64
from contextlib import ExitStack
import http.server
import io
import itertools
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import threading
import time
import unittest
from unittest.mock import Mock, patch

from PIL import Image

from arc import CaptureTimeout, Page
from bridge import Cancelled, Device, messages


class Surface(Page):
    w, h, changed, realm = 161, 97, False, 1

    def __init__(self):
        self.events = []
        self.times = []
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
        assert method in (
            "Input.dispatchMouseEvent",
            "Input.dispatchKeyEvent",
            "Input.insertText",
        )
        self.times.append(time.monotonic_ns())
        self.events.append(event)
        if event.get("type") == "mousePressed":
            self.pressed.set()
        if event.get("type") == "mouseReleased":
            self.released = True

    def frame(self, *, encode_png=False, wait=None):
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
    "approach": [[0, 80, 48], [8000, 52, 36], [16000, 0, 0]],
    "pressDelayMs": 40,
    "drag": [[0, 0, 0], [16000, 10, 8], [32000, 112, 68], [64000, 160, 96]],
    "releaseDelayMs": 16,
}


class FrameRecoveryTests(unittest.TestCase):
    def setUp(self):
        self.conn, self.peer = socket.socketpair()
        self.addCleanup(self.conn.close)
        self.addCleanup(self.peer.close)
        self.log = io.StringIO()
        self.page = Page.__new__(Page)
        self.page.ws = Mock()
        self.page.ids = itertools.count(1)
        self.page.changed = False
        self.page.guard = Mock()
        self.device = Device(self.page, log=self.log)

    def pull(self):
        self.device.frames(self.conn, [{"next": 1}], 15)

    def test_persistent_stall_exhausts_one_pull_without_a_frame(self):
        now = 10.0

        def stall(timeout):
            nonlocal now
            now += timeout
            raise TimeoutError()

        self.page.ws.recv.side_effect = stall
        with patch("time.monotonic", lambda: now):
            with self.assertRaisesRegex(CaptureTimeout, "Page.captureScreenshot"):
                self.pull()
        self.assertLess(now - 10, 6.2)
        self.assertEqual(self.device.seq, 0)
        self.assertEqual(self.page.ws.send.call_count, 2)
        attempts = [
            json.loads(line)["captureTimeout"]
            for line in self.log.getvalue().splitlines()
        ]
        self.assertEqual(
            [(r["sequence"], r["attempt"], r["retry"]) for r in attempts],
            [(1, 1, True), (1, 2, False)],
        )

    def test_client_disconnection_cancels_stalled_capture(self):
        def stop(timeout):
            self.peer.close()
            raise TimeoutError()

        self.page.ws.recv.side_effect = stop
        self.pull()
        self.assertEqual(self.device.seq, 0)
        self.page.ws.send.assert_called_once()
        self.assertFalse(self.log.getvalue())

    def test_recheck_binding_before_replacement_capture(self):
        self.page.guard.side_effect = [None, RuntimeError("geometry changed")]
        with (
            patch(
                "arc.FrameWait.receive",
                side_effect=CaptureTimeout("Page.captureScreenshot"),
            ),
            self.assertRaisesRegex(RuntimeError, "geometry changed"),
        ):
            self.pull()
        self.page.ws.send.assert_called_once()
        self.assertEqual(self.device.seq, 0)

    def test_cdp_error_and_input_timeout_are_not_retried(self):
        self.page.ws.recv.return_value = '{"id":1,"error":{"message":"failed"}}'
        with self.assertRaisesRegex(RuntimeError, "failed"):
            self.pull()
        self.page.ws.recv.side_effect = TimeoutError()
        with self.assertRaises(TimeoutError):
            self.page.call("Input.insertText", text="fixture")
        self.assertEqual(self.page.ws.send.call_count, 2)
        self.assertFalse(self.log.getvalue())


class KeyboardTests(unittest.TestCase):
    def test_press_cleanup(self):
        p = Surface()
        request = dict(type="dispatch", op="PRESS", key="Key_Enter", holdMs=60)

        def cancel():
            if p.events:
                raise Cancelled()

        with self.assertRaises(Cancelled):
            p.project(request, cancel)
        self.assertEqual([e["type"] for e in p.events], ["keyDown", "keyUp"])
        self.assertEqual(p.events[0]["text"], "\r")
        self.assertNotIn("text", p.events[1])
        self.assertIsNone(p.last_move)
        p.project(dict(request, key="Key_Backspace"), lambda: None)
        self.assertEqual(p.events[2]["type"], "rawKeyDown")
        self.assertEqual(p.events[3]["key"], "Backspace")
        self.assertGreaterEqual(p.times[3] - p.times[2], 60_000_000)

    def test_reject_before_input(self):
        p = Surface()
        log = io.StringIO()
        for keyboard, payload in [
            (False, dict(op="TEXT", text="private")),
            (True, dict(op="TEXT", text="private", approach=[])),
            (True, dict(op="PRESS", key="Key_A", holdMs=60)),
            (True, dict(op="PRESS", key="Key_Tab", holdMs=True)),
            *(
                (True, dict(op="TEXT", text=value))
                for value in ("", "a" * 257, "\0", "\ud800", 3, None)
            ),
        ]:
            d = Device(p, p, log, keyboard=keyboard)
            d.seq = 2
            pre = dict(type="preflight", id=1, epoch=1, sequence=1, op=payload["op"])
            req = dict(type="dispatch", id=2, epoch=1, sequence=2, **payload)
            a, b = socket.socketpair()
            with a, b, self.assertRaises(RuntimeError):
                d.actions(a, [pre, req])
        self.assertFalse(p.events)
        self.assertNotIn("private", log.getvalue())

    def test_child_navigation_does_not_rebind_the_tab(self):
        for kind, params, changed in [
            (
                "Page.navigatedWithinDocument",
                {"frameId": "child", "url": "about:blank#link"},
                False,
            ),
            ("Page.frameNavigated", {"frame": {"parentId": "top"}}, False),
            (
                "Page.navigatedWithinDocument",
                {"frameId": "top", "url": "https://winxp.si/#web=https://example.org"},
                False,
            ),
            (
                "Page.navigatedWithinDocument",
                {"frameId": "top", "url": "https://winxp.si/other#web=x"},
                True,
            ),
            (
                "Page.navigatedWithinDocument",
                {"frameId": "top", "url": "https://winxp.si/?new=1"},
                True,
            ),
            (
                "Page.navigatedWithinDocument",
                {"frameId": "top", "url": "https://example.org/#web=x"},
                True,
            ),
            ("Page.frameNavigated", {"frame": {"id": "top"}}, True),
        ]:
            page = Page.__new__(Page)
            page.ids, page.ws = itertools.count(1), Mock()
            page.binding, page.changed = ("top",), False
            page.ws.recv.side_effect = [
                json.dumps(dict(method=kind, params=params)),
                '{"id":1,"result":{}}',
            ]
            page.call("Page.getFrameTree")
            self.assertIs(page.changed, changed)


class PointerTests(unittest.TestCase):
    def test_reject_before_moving(self):
        p = Surface()
        for invalid in (
            {"from": [True, 10]},
            {"to": [0, 97]},
            {"drag": [[0, 0, 0], [31999, 160, 96]]},
            {"drag": [[0, 0, 0], [2_000_001, 160, 96]]},
            {"drag": [[0, 0, 0], [64000, 160, 95]]},
            {"drag": [[0, 1, 0], [64000, 160, 96]]},
            {"drag": [[0, 0, 0], [8000, 39, 37], [16000, 22, 70], [64000, 160, 96]]},
            {"approach": None},
            {"approach": [[0, 79, 48], [16000, 0, 0]]},
            {"approach": [[0, 80, 48], [8000, 1, 1], [8000, 0, 0]]},
            {"approach": [[0, 80, 48], [False, 0, 0]]},
            {"pressDelayMs": True},
            {"releaseDelayMs": -1},
            {"op": "PRESS"},
        ):
            with self.assertRaises(RuntimeError):
                p.project(DRAG | invalid, lambda: None)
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
            [e["type"] for e in p.events if e["type"] != "mouseMoved"],
            ["mousePressed", "mouseReleased"],
        )
        self.assertEqual(p.events[-1]["buttons"], 0)
        self.assertEqual(p.cursor, [0, 0])

    def test_stop_before_press(self):
        p = Surface()

        def stop():
            if p.events:
                raise Cancelled()

        with self.assertRaises(Cancelled):
            p.project(DRAG, stop)
        self.assertFalse(p.pressed.is_set())
        self.assertFalse(p.released)

    def test_literal_timing_and_continuity(self):
        p = Surface()
        clock = 0

        def advance(seconds):
            nonlocal clock
            clock += round(seconds * 1e9)

        with (
            patch("arc.time.monotonic_ns", side_effect=lambda: clock),
            patch("arc.time.sleep", side_effect=advance),
        ):
            p.project(DRAG, lambda: None)
            self.assertEqual(
                p.times, [n * 1_000_000 for n in (0, 8, 16, 56, 72, 88, 120, 136)]
            )
            self.assertEqual(
                [(e["x"], e["y"], e["buttons"]) for e in p.events],
                [
                    (80, 48, 0),
                    (52, 36, 0),
                    (0, 0, 0),
                    (0, 0, 1),
                    (10, 8, 1),
                    (112, 68, 1),
                    (160, 96, 1),
                    (160, 96, 0),
                ],
            )
            with self.assertRaisesRegex(RuntimeError, "path"):
                p.project(DRAG, lambda: None)  # stale origin
            click = {
                "type": "dispatch",
                "op": "CLICK",
                "from": [160, 96],
                "approach": [[0, 160, 96]],
                "pressDelayMs": 34,
                "releaseDelayMs": 73,
            }
            p.project(click, lambda: None)
            self.assertEqual(p.times[-2:], [170_000_000, 243_000_000])
            self.assertEqual(len(p.events), 10)

    def test_stalled_transport_skips_expired_samples(self):
        p = Surface()
        clock = 0

        def stall(seconds):
            nonlocal clock
            clock += 100_000_000

        with (
            patch("arc.time.monotonic_ns", side_effect=lambda: clock),
            patch("arc.time.sleep", side_effect=stall),
        ):
            p.project(DRAG, lambda: None)
        self.assertEqual(
            [(e["x"], e["y"]) for e in p.events if e["type"] == "mouseMoved"],
            [(80, 48), (0, 0), (160, 96)],
        )
        self.assertTrue(p.released)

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
            [first, dict(drag, durationMs=64, motion="spring")],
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

        def pointer(action, target, destination=None):
            request = dict(action=action, target=dict(tool="locate-vlm", target=target))
            if destination:
                request["destination"] = dict(tool="locate-vlm", target=destination)
            return json.dumps(request)

        answers = (
            [
                "WAIT",
                "READY",
                "before",
                pointer("drag", "source", "destination"),
                "0,0",
                "999,999",
                "READY",
                "after",
                '{"action":"handoff"}',
            ]
            if inputs
            else ["READY", "unchanged", '{"action":"handoff"}']
        )
        if mode == "sequence":
            answers[1:1] = [
                "READY",
                "start",
                pointer("move", "corner"),
                "999,0",
                "READY",
                "moved",
                pointer("click", "button"),
                "0,999",
            ]
        observed = []
        errors = []
        if mode == "keyboard":
            answers = [
                "READY",
                "field",
                '{"action":"text","text":"測試🌤"}',
                "READY",
                "filled",
                '{"action":"press","keys":["Key_Enter"]}',
                "READY",
                "submitted",
                '{"action":"handoff"}',
            ]

        class Model(http.server.BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_POST(self):
                data = json.loads(self.rfile.read(int(self.headers["content-length"])))
                images = []
                for piece in data["messages"][-1]["content"]:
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
            doc = dict(task=task, locators=["locate-vlm"])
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
            if inputs:
                self.assertEqual(
                    json.loads(check.stdout)["inputProtocol"], "input-action-v2"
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
                    Device(surface, surface, log, keyboard=mode == "keyboard").serve(
                        listener
                    )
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
            count = {"sequence": 3, "keyboard": 2}.get(mode, int(inputs))
            self.assertEqual((result["inputs"], result["receipts"]), (count, count))
            self.assertEqual(surface.tap, inputs)
            meta = json.loads((root / "journal/manifest.json").read_text())
            self.assertEqual(meta["device"]["name"], "arc-cdp")
            if mode == "keyboard":
                scope = meta["configuration"]["scope"]
                self.assertIn("Key_Enter", scope["keyboard"]["keys"])
                self.assertEqual(scope["keyboard"]["maxTextChars"], 256)
                self.assertEqual(
                    scope["operations"], ["CLICK", "MOVE", "DRAG", "TEXT", "PRESS"]
                )
                self.assertEqual([len(r) for r in observed], [4, 1, 1] * 3)
                self.assertEqual(surface.events[0], {"text": "測試🌤"})
                self.assertEqual(
                    [e["type"] for e in surface.events[1:]], ["keyDown", "keyUp"]
                )
                self.assertIsNone(surface.last_move)
                rows = [json.loads(line) for line in log.getvalue().splitlines()]
                self.assertNotIn("測試", json.dumps(rows, ensure_ascii=False))
                self.assertNotIn("測試", (root / "journal/events.jsonl").read_text())
                requests = [r["request"] for r in rows if "request" in r]
                self.assertEqual(requests[1]["characters"], 3)
                self.assertEqual(requests[3]["key"], "Key_Enter")
                self.assertTrue(
                    all("cursor" not in r["reply"] for r in rows if "reply" in r)
                )
                return
            if inputs:
                self.assertEqual(
                    meta["configuration"]["scope"]["operations"],
                    ["CLICK", "MOVE", "DRAG"],
                )
                self.assertEqual(meta["device"]["actions"], "input-action-v2")
                prefix = [4, 1, 1, 1] * 2 if mode == "sequence" else []
                self.assertEqual(
                    [len(r) for r in observed], [4, *prefix, 4, 1, 1, 1, 1, 4, 1, 1]
                )
                changed_at = 9 if mode == "sequence" else 6
                for i, images in enumerate(observed):
                    self.assertEqual(
                        set(images), {(200 if i >= changed_at else 1, 2, 3)}
                    )
                self.assertTrue(surface.released)
                self.assertEqual(
                    (surface.events[-1]["x"], surface.events[-1]["y"]), (160, 96)
                )
                rows = [json.loads(line) for line in log.getvalue().splitlines()]
                if mode == "sequence":
                    self.check_sequence(rows, surface)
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

    def check_sequence(self, rows, surface):
        dispatches = [
            row["request"]
            for row in rows
            if row.get("request", {}).get("type") == "dispatch"
        ]
        self.assertEqual([d["op"] for d in dispatches], ["MOVE", "CLICK", "DRAG"])
        cursors = [[80, 48], [160, 0], [0, 96]]
        self.assertEqual([r["reply"]["cursor"] for r in rows if "reply" in r], cursors)
        for d, origin in zip(dispatches, cursors):
            self.assertEqual(d["approach"][0], [0, *origin])
            self.assertGreater(len(d["approach"]), 2)
            self.assertEqual(d["approach"][-1][1:], d["from"])
        events, times = surface.events, surface.times
        down = [i for i, e in enumerate(events) if e["type"] == "mousePressed"]
        up = [i for i, e in enumerate(events) if e["type"] == "mouseReleased"]
        self.assertEqual((len(down), len(up)), (2, 2))
        self.assertEqual(up[0], down[0] + 1)
        self.assertGreaterEqual(times[up[0]] - times[down[0]], 60_000_000)
        for i in down:
            self.assertGreaterEqual(times[i] - times[i - 1], 40_000_000)
        self.assertGreaterEqual(times[up[1]] - times[up[1] - 1], 16_000_000)
        corner = next(i for i, e in enumerate(events) if (e["x"], e["y"]) == (160, 0))
        for phase in (
            events[:corner],
            events[corner + 1 : down[0]],
            events[up[0] + 1 : down[1]],
        ):
            self.assertGreater(len(phase), 1)
            self.assertTrue(
                all(e["type"] == "mouseMoved" and not e["buttons"] for e in phase)
            )
        held = events[down[1] + 1 : up[1]]
        self.assertGreater(len(held), 1)
        self.assertTrue(
            all(e["type"] == "mouseMoved" and e["buttons"] == 1 for e in held)
        )

    def test_move_click_drag_sequence(self):
        self.exercise("sequence")

    def test_unicode_then_press(self):
        self.exercise("keyboard")

    def test_production_runner(self):
        self.exercise("drag")

    def test_read_only(self):
        self.exercise("readonly")

    def test_cancel_while_pressed(self):
        self.exercise("stop")

    def test_scope_mismatch(self):
        self.exercise("unsupported")
