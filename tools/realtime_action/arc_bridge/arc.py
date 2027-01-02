"""Capture one existing Arc tab and deliver literal page-local input via CDP."""

import base64
import io
import itertools
import json
import secrets
import time
import urllib.request
from urllib.parse import urlparse

from PIL import Image
from websockets.sync.client import connect


def check(ok, msg):
    if not ok:
        raise RuntimeError(msg)


TARGET_URL = "https://winxp.si/"
POINTER_OPS = ["CLICK", "MOVE", "DRAG"]
MAX_TEXT_CHARS = 256
# Canonical physical names -> DOM key, Windows virtual key. Printable
# strings use insertText independently of the keyboard layout.
PRESS_KEYS = {
    "Key_Enter": ("Enter", 13),
    "Key_Backspace": ("Backspace", 8),
    "Key_Tab": ("Tab", 9),
    "Key_Escape": ("Escape", 27),
    "Key_Delete": ("Delete", 46),
    "Key_Home": ("Home", 36),
    "Key_End": ("End", 35),
    "Key_PageUp": ("PageUp", 33),
    "Key_PageDown": ("PageDown", 34),
    "Key_Left": ("ArrowLeft", 37),
    "Key_Up": ("ArrowUp", 38),
    "Key_Right": ("ArrowRight", 39),
    "Key_Down": ("ArrowDown", 40),
}


def tab_url(url):
    # XP encodes the virtual browser's location after "#".
    return url.partition("#")[0] == TARGET_URL


def address(target):
    with urllib.request.urlopen("http://localhost:9222/json/list", timeout=3) as res:
        entries = json.load(res)
    t = next(
        x
        for x in entries
        if x.get("id") == target and x["type"] == "page" and tab_url(x["url"])
    )
    ws = t["webSocketDebuggerUrl"]
    u = urlparse(ws)
    check(
        u.scheme == "ws"
        and u.hostname in ("localhost", "127.0.0.1", "::1")
        and u.port == 9222
        and u.path == "/devtools/page/" + target,
        "unexpected CDP endpoint",
    )
    return ws


# Passive diagnostic only. Do not use the event stream to gate, retry, or
# infer success of a dispatch. A canceled pointerdown can suppress MouseEvents.
EVENT_TAP = r"""target => {
    const stop = new AbortController();
    const options = {capture:true, passive:true, signal:stop.signal};
    // Allow both motion phases plus button and capture events.
    let active = false, mouse = [], pointers = [], dropped = 0;
    const reset = () => {mouse = []; pointers = []; dropped = 0};
    for (const type of ["mousemove", "mousedown", "mouseup", "click"]) {
        target.addEventListener(type, e => {
            if (!active) return;
            if (mouse.length >= 512) {dropped++; return}
            mouse.push([e.type, e.clientX, e.clientY, e.buttons, e.isTrusted]);
        }, options);
    }
    for (const type of ["pointerdown", "pointermove", "pointerup", "pointercancel",
                        "gotpointercapture", "lostpointercapture"]) {
        target.addEventListener(type, e => {
            if (!active) return;
            if (pointers.length >= 512) {dropped++; return}
            // Read defaultPrevented at drain time, after target handlers ran.
            pointers.push(e);
        }, options);
    }
    return {
        begin() {reset(); active = true; return true},
        finish() {
            active = false;
            const pointerEvents = pointers.map(e => ({
                type:e.type, x:e.clientX, y:e.clientY, buttons:e.buttons,
                pointerId:e.pointerId, pointerType:e.pointerType,
                trusted:e.isTrusted, defaultPrevented:e.defaultPrevented, timeMs:e.timeStamp
            }));
            const trace = {events:mouse, pointerEvents, droppedEvents:dropped};
            reset();
            return trace;
        },
        close() {active = false; stop.abort(); reset(); return true}
    };
}"""


class CaptureTimeout(TimeoutError):
    def __init__(self, method):
        super().__init__(f"Arc frame capture timed out during {method}")
        self.method = method


class FrameWait:
    """One deadline shared by the binding checks and screenshot of one attempt."""

    def __init__(self, deadline, check_active):
        self.deadline = deadline
        self.check_active = check_active

    def receive(self, ws, method):
        while True:
            self.check_active()
            remaining = self.deadline - time.monotonic()
            if remaining <= 0:
                raise CaptureTimeout(method)
            try:
                return ws.recv(timeout=min(remaining, 0.2))
            except TimeoutError:
                # Poll for cancellation without sending another CDP command.
                continue


class Page:
    def __init__(self, stack, addr):
        self.ws = stack.enter_context(
            connect(
                addr,
                compression=None,
                max_size=64 << 20,
                open_timeout=4,
                close_timeout=1,
            )
        )
        self.ids = itertools.count(1)
        self.changed = False
        self.call("Page.enable")
        self.binding = self.current()
        self.w, self.h, self.ratio = self.binding[-3:]

    def call(self, method, *, wait=None, **params):
        i = next(self.ids)
        self.ws.send(json.dumps(dict(id=i, method=method, params=params)))
        while True:
            raw = wait.receive(self.ws, method) if wait else self.ws.recv(timeout=5)
            v = json.loads(raw)
            method_name = v.get("method")
            if method_name == "Page.frameNavigated":
                self.changed |= "parentId" not in v["params"]["frame"]
            elif method_name == "Page.navigatedWithinDocument":
                # Same-document history in an embedded browser is visible content.
                # Keep rejecting top-level path or query changes, including A-B-A.
                params = v["params"]
                binding = getattr(self, "binding", None)
                if binding is None or params["frameId"] == binding[0]:
                    self.changed |= not tab_url(params["url"])
            elif method_name in ("Inspector.detached", "Inspector.targetCrashed"):
                self.changed = True
            # A timed-out capture can still reply during the next guard.
            # Process navigation events above, but only accept our own reply.
            if v.get("id") == i:
                check("error" not in v, str(v.get("error")))
                return v["result"]

    def js(self, expr, **args):
        v = self.call("Runtime.evaluate", expression=expr, returnByValue=True, **args)
        check("exceptionDetails" not in v, "page diagnostic unavailable")
        return v["result"]["value"]

    def current(self, *, wait=None):
        f = self.call("Page.getFrameTree", wait=wait)["frameTree"]["frame"]
        v = self.call("Page.getLayoutMetrics", wait=wait)["cssVisualViewport"]
        check(
            tab_url(f["url"]) and f["securityOrigin"] == "https://winxp.si",
            "tab identity changed",
        )
        check(
            v["scale"] == 1 and not v["offsetX"] and not v["offsetY"],
            "unexpected visual offset",
        )
        return (
            f["id"],
            f["loaderId"],
            f["url"].partition("#")[0],
            int(v["clientWidth"]),
            int(v["clientHeight"]),
            self.js("window.devicePixelRatio", wait=wait),
        )

    def guard(self, *, wait=None):
        check(
            self.current(wait=wait) == self.binding and not self.changed,
            "Arc document or geometry changed",
        )

    def frame(self, *, encode_png=True, wait=None):
        self.guard(wait=wait)
        start = time.time_ns()
        # Supplying clip (even for the full viewport) lets Chromium resize the
        # live render view. Capture the current surface, then resample locally.
        result = self.call(
            "Page.captureScreenshot",
            wait=wait,
            format="png",
            fromSurface=True,
            optimizeForSpeed=True,
            captureBeyondViewport=False,
        )
        self.guard(wait=wait)
        data = base64.b64decode(result["data"], validate=True)
        check(data.startswith(b"\x89PNG\r\n\x1a\n"), "empty or invalid viewport PNG")
        css = (self.w, self.h)
        check(self.ratio > 0 and min(css) > 0, "invalid viewport geometry")
        with Image.open(io.BytesIO(data)) as image:
            # Fractional device scales can round a CSS edge by less than a pixel.
            check(
                all(
                    abs(actual - edge * self.ratio) < 1
                    for actual, edge in zip(image.size, css)
                ),
                f"unexpected surface {image.size} for viewport {css} at DPR {self.ratio}",
            )
            out = image if image.mode == "RGB" else image.convert("RGB")
            if image.size != css:
                factor = int(self.ratio)
                if factor == self.ratio and factor > 1:
                    out = out.reduce(factor)
                else:
                    out = out.resize(css, Image.Resampling.BOX)
                if encode_png:
                    buf = io.BytesIO()
                    out.save(buf, format="PNG", compress_level=1)
                    data = buf.getvalue()
            check(out.size == css, "capture is not 1:1 with viewport")
            body = out.tobytes("raw", "BGRX", 0, -1)
        return start, data if encode_png else None, body

    def event_tap(self):
        self.realm = self.call(
            "Page.createIsolatedWorld",
            frameId=self.binding[0],
            worldName="arc-proof-" + secrets.token_hex(6),
        )["executionContextId"]
        self.js(
            "globalThis.tap=(" + EVENT_TAP + ")(globalThis);true", contextId=self.realm
        )

    def point(self, p):
        check(isinstance(p, list) and len(p) == 2, "missing native point")
        x, y = p
        check(
            type(x) is int and type(y) is int and 0 <= x < self.w and 0 <= y < self.h,
            "invalid native point",
        )
        return x, y

    # CDP injects page-local events without controlling the Mac cursor. Keep
    # this virtual position separate from the passive DOM event diagnostics.
    last_move = None

    @property
    def cursor(self):
        if self.last_move is None:
            return [self.w // 2, self.h // 2]
        return list(self.last_move)

    def validate_path(self, path, origin, target, *, held=False):
        check(isinstance(path, list) and 1 <= len(path) <= 192, "invalid path")
        last = -1
        previous = origin
        for step in path:
            check(isinstance(step, list) and len(step) == 3, "invalid path sample")
            us = step[0]
            check(type(us) is int and last < us <= 2_000_000, "invalid sample time")
            point = step[1:]
            self.point(point)
            check(
                all(
                    min(a, b) <= v <= max(a, b)
                    for a, b, v in zip(previous, target, point)
                ),
                "path reverses or overshoots",
            )
            last, previous = us, point
        check(path[0] == [0, *origin] and previous == target, "path endpoint mismatch")
        if held:
            check(last >= 32_000, "invalid drag duration")

    def validate(self, c):
        check(c["op"] in (*POINTER_OPS, "TEXT", "PRESS"), "unsupported operation")
        self.guard()
        if c["type"] == "preflight":
            return
        check(c["type"] == "dispatch", "invalid request")
        if c["op"] == "TEXT":
            text = c.get("text")
            check(
                isinstance(text, str)
                and 1 <= len(text) <= MAX_TEXT_CHARS
                and "\0" not in text
                and not any(0xD800 <= ord(ch) <= 0xDFFF for ch in text),
                "invalid text",
            )
            return
        if c["op"] == "PRESS":
            check(
                isinstance(c.get("key"), str)
                and c["key"] in PRESS_KEYS
                and type(c.get("holdMs")) is int
                and c["holdMs"] == 60,
                "invalid key press",
            )
            return
        self.point(c.get("from"))
        self.validate_path(c.get("approach"), self.cursor, c["from"])
        if c["op"] != "MOVE":
            for field in ("pressDelayMs", "releaseDelayMs"):
                delay = c.get(field)
                check(type(delay) is int and 1 <= delay <= 1000, "invalid button delay")
        if c["op"] == "DRAG":
            self.point(c.get("to"))
            self.validate_path(c.get("drag"), c["from"], c["to"], held=True)

    def wait_until(self, deadline, check_active):
        while True:
            check_active()
            check(not self.changed, "document changed during gesture")
            remaining = deadline - time.monotonic_ns()
            if remaining <= 0:
                return
            time.sleep(min(remaining, 8_000_000) / 1e9)

    def play(self, path, check_active, *, held=False):
        # The zero sample establishes the starting point, already occupied
        # except on the first use of a new virtual device.
        i = 0 if self.last_move is None else 1
        start = time.monotonic_ns()
        while i < len(path):
            self.wait_until(start + path[i][0] * 1000, check_active)
            elapsed = (time.monotonic_ns() - start) // 1000
            # Late CDP replies can skip intermediate samples, never the endpoint.
            while i + 1 < len(path) and path[i + 1][0] <= elapsed:
                i += 1
            _, x, y = path[i]
            self.call(
                "Input.dispatchMouseEvent",
                type="mouseMoved",
                x=x,
                y=y,
                button="left" if held else "none",
                buttons=int(held),
            )
            self.last_move = (x, y)
            i += 1

    def keyboard(self, c, check_active):
        check_active()
        if c["op"] == "TEXT":
            self.call("Input.insertText", text=c["text"])
            result = {"characters": len(c["text"])}
        else:
            key, vk = PRESS_KEYS[c["key"]]
            fields = dict(key=key, code=key, windowsVirtualKeyCode=vk)
            down = (
                dict(type="keyDown", text="\r")
                if key == "Enter"
                else dict(type="rawKeyDown")
            )
            try:
                self.call("Input.dispatchKeyEvent", **down, **fields)
                self.wait_until(
                    time.monotonic_ns() + c["holdMs"] * 1_000_000, check_active
                )
            finally:
                self.call("Input.dispatchKeyEvent", type="keyUp", **fields)
            result = {"key": c["key"]}
        self.guard()
        check_active()
        return result

    def project(self, c, check_active):
        """Play one validated dispatch. Events are recorded for diagnostics only."""
        check(c["type"] == "dispatch", "not a dispatch")
        self.validate(c)
        if c["op"] in ("TEXT", "PRESS"):
            return self.keyboard(c, check_active)
        self.js("tap.begin()", contextId=self.realm)
        check_active()
        self.play(c["approach"], check_active)
        if c["op"] != "MOVE":
            self.wait_until(
                time.monotonic_ns() + c["pressDelayMs"] * 1_000_000, check_active
            )
            self.guard()
            check_active()
            x, y = c["from"]
            try:
                self.call(
                    "Input.dispatchMouseEvent",
                    type="mousePressed",
                    x=x,
                    y=y,
                    button="left",
                    buttons=1,
                    clickCount=1,
                )
                if c["op"] == "DRAG":
                    self.play(c["drag"], check_active, held=True)
                self.wait_until(
                    time.monotonic_ns() + c["releaseDelayMs"] * 1_000_000, check_active
                )
            finally:
                x, y = self.cursor
                self.call(
                    "Input.dispatchMouseEvent",
                    type="mouseReleased",
                    x=x,
                    y=y,
                    button="left",
                    buttons=0,
                    clickCount=1,
                )
        self.guard()
        return self.js("tap.finish()", contextId=self.realm)
