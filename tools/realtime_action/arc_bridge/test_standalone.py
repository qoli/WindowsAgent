"""Run the bridge in its own process with synthetic CDP and a non-Go client."""

import base64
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


def cdp(ws):
    data = io.BytesIO()
    Image.new("RGB", (6, 4), (11, 22, 33)).save(data, "PNG")
    frame = dict(
        id="tab",
        loaderId="loader",
        url="https://winxp.si/",
        securityOrigin="https://winxp.si",
    )
    viewport = dict(scale=1, offsetX=0, offsetY=0, clientWidth=3, clientHeight=2)
    replies = {
        "Page.enable": {},
        "Page.getFrameTree": {"frameTree": {"frame": frame}},
        "Page.getLayoutMetrics": {"cssVisualViewport": viewport},
        "Runtime.evaluate": {"result": {"value": 2}},
        "Page.captureScreenshot": {"data": base64.b64encode(data.getvalue()).decode()},
    }
    for msg in ws:
        req = json.loads(msg)
        ws.send(json.dumps(dict(id=req["id"], result=replies[req["method"]])))


class StandaloneTests(unittest.TestCase):
    def test_independent_read_only_client(self):
        with (
            tempfile.TemporaryDirectory() as folder,
            serve(cdp, "127.0.0.1", 0) as server,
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
                    self.assertIsNone(json.loads(ready)["actions"])
                    self.assertEqual(path.stat().st_mode & 0o777, 0o600)
                    with socket.socket(socket.AF_UNIX) as client:
                        client.settimeout(3)
                        client.connect(str(path))
                        with client.makefile("rb") as reader:
                            client.sendall(
                                b'{"protocol":"frame-stream-v1","session":"fixture","fps":15}\n'
                            )
                            hello = json.loads(reader.readline())
                            self.assertEqual(hello["format"], "BGRX32-bottom-up")
                            for n in (1, 2):
                                client.sendall(json.dumps({"next": n}).encode() + b"\n")
                                header = json.loads(reader.readline())
                                self.assertEqual(
                                    [
                                        header[k]
                                        for k in ("sequence", "width", "height")
                                    ],
                                    [n, 3, 2],
                                )
                                frame = reader.read(24)
                                self.assertEqual(frame[:3], bytes([33, 22, 11]))
                                self.assertEqual(
                                    hashlib.sha256(frame).hexdigest(), header["sha256"]
                                )
                    _, err = proc.communicate(timeout=5)
                    self.assertEqual(proc.returncode, 0, err)
                    self.assertFalse(path.exists())
                    self.assertTrue((out / "first.png").exists())
                finally:
                    if proc.poll() is None:
                        proc.kill()
                    server.shutdown()
                    thread.join(2)
