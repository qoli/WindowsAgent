"""Run the bridge in its own process with synthetic CDP and a non-Go client."""

import base64
from contextlib import ExitStack
import hashlib
import io
import json
import os
from pathlib import Path
import select
import socket
import subprocess
import sys
import tempfile
import threading
import unittest

from PIL import Image
from websockets.sync.server import serve


def screenshot(color):
    data = io.BytesIO()
    Image.new("RGB", (6, 4), color).save(data, "PNG")
    return {"data": base64.b64encode(data.getvalue()).decode()}


def cdp(ws, events, *, stall=False):
    frame = dict(
        id="tab",
        loaderId="loader",
        url="https://winxp.si/",
        securityOrigin="https://winxp.si",
    )
    viewport = dict(scale=1, offsetX=0, offsetY=0, clientWidth=3, clientHeight=2)
    replies = {
        "Page.enable": {},
        "Page.createIsolatedWorld": {"executionContextId": 5},
        "Input.dispatchMouseEvent": {},
        "Page.getFrameTree": {"frameTree": {"frame": frame}},
        "Page.getLayoutMetrics": {"cssVisualViewport": viewport},
        "Runtime.evaluate": {"result": {"value": 2}},
        "Page.captureScreenshot": screenshot((11, 22, 33)),
    }
    captures = 0
    pending = None
    for msg in ws:
        req = json.loads(msg)
        if pending is not None:
            # Deliver the old pixels as the next CDP call starts.
            ws.send(
                json.dumps(dict(id=pending, result=replies["Page.captureScreenshot"]))
            )
            replies["Page.captureScreenshot"] = screenshot((44, 55, 66))
            pending = None
        if req["method"] == "Page.captureScreenshot":
            captures += 1
            if stall and captures == 3:  # snapshot, first frame, then drag guard
                pending = req["id"]
                continue
        if req["method"] == "Input.dispatchMouseEvent":
            events.append(req["params"])
        ws.send(json.dumps(dict(id=req["id"], result=replies[req["method"]])))


def connect(stack, path):
    sock = stack.enter_context(socket.socket(socket.AF_UNIX))
    sock.settimeout(6.2)
    sock.connect(str(path))
    reader = stack.enter_context(sock.makefile("rb"))

    def request(**data):
        sock.sendall(json.dumps(data).encode() + b"\n")
        return json.loads(reader.readline())

    return request, reader


class StandaloneTests(unittest.TestCase):
    def test_independent_read_only_client(self):
        self.run_client(False)

    def test_independent_input_client(self):
        self.run_client(True)

    def test_late_screenshot_does_not_break_pending_drag(self):
        self.run_client(True, stall=True)

    def run_client(self, enable_input, *, stall=False):
        events = []
        with (
            tempfile.TemporaryDirectory() as folder,
            serve(lambda ws: cdp(ws, events, stall=stall), "127.0.0.1", 0) as server,
        ):
            root = Path(folder).resolve()
            path = root / "s"
            out = root / "windowsagent/Tools/realtime-action/tmp/device"
            ws = f"ws://127.0.0.1:{server.socket.getsockname()[1]}"
            # Replace only the local Arc discovery step. No real browser needed.
            driver = f"import bridge\nbridge.address=lambda _: {ws!r}\nbridge.main()"
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            args = [
                sys.executable,
                "-B",
                "-c",
                driver,
                "--target",
                "tab",
                "--socket",
                path,
                "--output",
                out,
            ]
            if enable_input:
                args.append("--enable-input")
            with subprocess.Popen(
                args,
                cwd=Path(__file__).parent,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                env=dict(os.environ, XDG_STATE_HOME=str(root)),
            ) as proc:
                try:
                    self.assertTrue(select.select([proc.stdout], [], [], 6)[0])
                    ready = proc.stdout.readline()
                    self.assertTrue(ready, proc.stderr.read() if not ready else "")
                    self.assertEqual(
                        json.loads(ready)["actions"],
                        "input-action-v2" if enable_input else None,
                    )
                    self.assertEqual(path.stat().st_mode & 0o777, 0o600)
                    with ExitStack() as stack:
                        self.exchange(stack, path, enable_input, events, stall)
                    _, err = proc.communicate(timeout=5)
                    self.assertEqual(proc.returncode, 0, err)
                    self.assertFalse(path.exists())
                    self.assertTrue((out / "first.png").exists())
                    if stall:
                        log = (out / "device.jsonl").read_text().splitlines()
                        records = [json.loads(line) for line in log]
                        retries = [r for r in records if "captureTimeout" in r]
                        self.assertEqual(len(retries), 1)
                        timeout = retries[0]["captureTimeout"]
                        self.assertEqual(timeout["method"], "Page.captureScreenshot")
                        self.assertEqual(timeout["sequence"], 2)
                        self.assertTrue(timeout["retry"])
                        frames = [r["frame"] for r in records if "frame" in r]
                        self.assertEqual([f["sequence"] for f in frames], [1, 2])
                        self.assertGreater(
                            frames[1]["capturedNs"], retries[0]["timeNs"]
                        )
                finally:
                    if proc.poll() is None:
                        proc.kill()
                    server.shutdown()
                    thread.join(2)

    def exchange(self, stack, path, enable_input, events, stall):
        video, frames = connect(stack, path)
        hello = video(
            protocol="frame-stream-v1",
            session="fixture",
            fps=15,
            input=enable_input,
        )
        self.assertEqual(hello["format"], "BGRX32-bottom-up")
        if enable_input:
            mouse, receipts = connect(stack, path)
            actions = mouse(
                protocol="input-action-v2",
                session="fixture",
                readerId=hello["readerId"],
            )
            self.assertEqual(actions["protocol"], "input-action-v2")
            self.assertIn("DRAG", actions["operations"])
        for n in (1, 2):
            header = video(next=n)
            self.assertEqual(
                [header[k] for k in ("sequence", "width", "height")],
                [n, 3, 2],
            )
            frame = frames.read(24)
            expected = [66, 55, 44] if stall and n == 2 else [33, 22, 11]
            self.assertEqual(frame[:3], bytes(expected))
            self.assertEqual(hashlib.sha256(frame).hexdigest(), header["sha256"])
            if enable_input and n == 1:
                reply = mouse(
                    type="preflight",
                    id=1,
                    op="DRAG",
                    epoch=1,
                    sequence=1,
                )
                self.assertEqual(
                    reply,
                    dict(
                        id=1,
                        state="READY",
                        cursor=[1, 1],
                        cursorSource="virtual",
                    ),
                )
                self.assertFalse(events)
        if enable_input:
            reply = mouse(
                type="dispatch",
                id=2,
                op="DRAG",
                epoch=1,
                sequence=2,
                approach=[[0, 1, 1], [16000, 0, 0]],
                pressDelayMs=40,
                drag=[[0, 0, 0], [32000, 2, 1]],
                releaseDelayMs=16,
                to=[2, 1],
                **{"from": [0, 0]},
            )
            self.assertEqual(reply, dict(id=2, state="ACCEPTED"))
            self.assertEqual(
                json.loads(receipts.readline()),
                dict(id=2, state="COMPLETED"),
            )
            self.assertEqual(
                [(e["type"], e["x"], e["y"], e["buttons"]) for e in events],
                [
                    ("mouseMoved", 1, 1, 0),
                    ("mouseMoved", 0, 0, 0),
                    ("mousePressed", 0, 0, 1),
                    ("mouseMoved", 2, 1, 1),
                    ("mouseReleased", 2, 1, 0),
                ],
            )
        else:
            self.assertFalse(events)
