"""One-shot Unix socket device. This program does not launch the inference client."""

import argparse
from contextlib import ExitStack
import errno
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import select
import socket
import threading
import time

from arc import (
    MAX_TEXT_CHARS,
    POINTER_OPS,
    PRESS_KEYS,
    CaptureTimeout,
    FrameWait,
    Page,
    address,
    check,
)

FRAMES = "frame-stream-v1"
ACTIONS = "input-action-v2"
FORMAT = "BGRX32-bottom-up"
LIMIT = 16384
# Leave room for pixel conversion and delivery inside the Go feed's 6.2s pull.
# Both attempts share this window, including any frame pacing.
FRAME_WINDOW = 5.6
FIRST_ATTEMPT = 2.5


def unique(fields):
    obj = dict(fields)
    check(len(obj) == len(fields), "duplicate field")
    return obj


def messages(stream):
    while line := stream.readline(LIMIT + 1):
        check(len(line) <= LIMIT and line.endswith(b"\n"), "invalid record length")
        obj = json.loads(line.decode("utf-8"), object_pairs_hook=unique)
        check(isinstance(obj, dict), "object required")
        yield obj


def send(conn, **fields):
    conn.sendall(json.dumps(fields, separators=(",", ":")).encode() + b"\n")


def trace(file, **fields):
    if file is not None:
        print(json.dumps(dict(timeNs=time.time_ns(), **fields)), file=file, flush=True)


def shutdown(conn, direction):
    # macOS reports ENOTCONN when the peer has already disconnected.
    try:
        conn.shutdown(direction)
    except OSError as exc:
        if exc.errno != errno.ENOTCONN:
            raise


class Cancelled(Exception):
    pass


class Device:
    def __init__(self, video, mouse=None, log=None, *, keyboard=False):
        self.video = video
        self.mouse = mouse
        self.operations = list(POINTER_OPS)
        self.capabilities = dict(operations=self.operations)
        if keyboard:
            check(mouse is not None, "keyboard requires input")
            self.operations.extend(("TEXT", "PRESS"))
            self.capabilities.update(
                pressKeys=list(PRESS_KEYS), maxTextChars=MAX_TEXT_CHARS
            )
        self.log = log
        self.reader = secrets.token_hex(16)
        self.seq = 0
        self.stopping = threading.Event()

    def check_active(self, conn):
        # Neither channel permits pipelining. Detect EOF without reading ahead.
        if self.stopping.is_set() or select.select([conn], [], [], 0)[0]:
            raise Cancelled()

    def capture(self, conn, deadline):
        first = min(time.monotonic() + FIRST_ATTEMPT, deadline)
        for attempt, end in enumerate((first, deadline), 1):
            self.check_active(conn)
            started = time.monotonic()
            try:
                wait = FrameWait(end, lambda: self.check_active(conn))
                frame = self.video.frame(encode_png=False, wait=wait)
                self.check_active(conn)
                return frame
            except CaptureTimeout as exc:
                now = time.monotonic()
                retry = attempt == 1 and now < deadline and not self.video.changed
                trace(
                    self.log,
                    captureTimeout=dict(
                        sequence=self.seq + 1,
                        attempt=attempt,
                        method=exc.method,
                        elapsedMs=round((now - started) * 1000),
                        retry=retry,
                    ),
                )
                if not retry:
                    raise

    def frames(self, conn, requests, fps):
        last = 0
        for req in requests:
            deadline = time.monotonic() + FRAME_WINDOW
            check(
                set(req) == {"next"}
                and type(req["next"]) is int
                and req["next"] == self.seq + 1,
                "bad frame cursor",
            )
            if self.stopping.wait(max(0, last + 1 / fps - time.monotonic())):
                return
            last = time.monotonic()
            try:
                start, _, pixels = self.capture(conn, deadline)
            except Cancelled:
                return
            self.seq += 1
            frame = dict(
                sequence=self.seq,
                epoch=1,
                width=self.video.w,
                height=self.video.h,
                capturedNs=start,
                sha256=hashlib.sha256(pixels).hexdigest(),
            )
            send(conn, **frame)
            conn.sendall(pixels)
            trace(self.log, frame=frame)

    def actions(self, conn, requests):
        pending = None
        for index, req in enumerate(requests, 1):
            check(
                type(req.get("id")) is int and req["id"] == index, "invalid action ID"
            )
            try:
                check(req.get("op") in self.operations, "unsupported operation")
                check(
                    type(req.get("epoch")) is int and req["epoch"] == 1,
                    "invalid binding",
                )
                seq = req.get("sequence")
                check(type(seq) is int and 0 < seq <= self.seq, "unknown frame")
                fields = {"type", "op", "id", "epoch", "sequence"}
                if req["type"] == "dispatch" and req["op"] == "TEXT":
                    fields.add("text")
                elif req["type"] == "dispatch" and req["op"] == "PRESS":
                    fields.update(("key", "holdMs"))
                elif req["type"] == "dispatch":
                    fields.update(("from", "approach"))
                    if req["op"] != "MOVE":
                        fields.update(("pressDelayMs", "releaseDelayMs"))
                    if req["op"] == "DRAG":
                        fields.update(("to", "drag"))
                check(set(req) == fields, "unexpected action fields")
                self.mouse.validate(req)
                metadata = req.copy()
                if "text" in metadata:
                    metadata["characters"] = len(metadata.pop("text"))
                trace(self.log, request=metadata)
                if req["type"] == "preflight":
                    pending = (req["op"], seq)
                    ready = dict(id=index, state="READY")
                    if req["op"] in POINTER_OPS:
                        ready.update(cursor=self.mouse.cursor, cursorSource="virtual")
                    trace(self.log, reply=ready)
                    send(conn, **ready)
                    continue
                check(
                    pending and req["op"] == pending[0] and seq > pending[1],
                    "missing matching preflight or fresh guard",
                )
                pending = None
                self.check_active(conn)
                send(conn, id=index, state="ACCEPTED")
                observed = self.mouse.project(req, lambda: self.check_active(conn))
                trace(self.log, id=index, observed=observed)
                send(conn, id=index, state="COMPLETED")
            except Cancelled:
                trace(self.log, id=index, state="CANCELLED")
                send(conn, id=index, state="CANCELLED")
                return
            except Exception:
                trace(self.log, id=index, state="FAILED", code="ACTION_FAILED")
                send(conn, id=index, state="FAILED", code="ACTION_FAILED")
                raise

    def serve(self, listener):
        with ExitStack() as stack:

            def accept():
                conn = stack.enter_context(listener.accept()[0])
                conn.settimeout(6)
                records = messages(stack.enter_context(conn.makefile("rb")))
                hello = next(records, None)
                check(hello is not None, "peer disconnected before handshake")
                conn.settimeout(None)
                return conn, records, hello

            fc, frames, hello = accept()
            check(
                hello.get("protocol") == FRAMES
                and set(hello) <= {"protocol", "session", "input", "fps"},
                "bad frame handshake",
            )
            session = hello.get("session")
            check(
                isinstance(session, str)
                and re.fullmatch(r"[A-Za-z0-9_-]{1,96}", session),
                "invalid session",
            )
            fps = hello.get("fps")
            check(type(fps) is int and 1 <= fps <= 30, "invalid fps")
            enabled = hello.get("input", False)
            check(
                type(enabled) is bool and (not enabled or self.mouse is not None),
                "input unavailable",
            )
            identity = dict(session=session, device="arc-cdp", readerId=self.reader)
            send(fc, protocol=FRAMES, format=FORMAT, **identity)
            errors = []
            if enabled:
                listener.settimeout(6)
                ic, actions, other = accept()
                check(
                    other
                    == dict(protocol=ACTIONS, session=session, readerId=self.reader),
                    "unpaired input connection",
                )
                self.mouse.guard()
                self.mouse.event_tap()
                stack.callback(
                    lambda: self.mouse.js("tap.close()", contextId=self.mouse.realm)
                )
                send(ic, protocol=ACTIONS, **self.capabilities, **identity)

                def work():
                    try:
                        self.actions(ic, actions)
                    except Exception as exc:
                        errors.append(exc)
                        self.stopping.set()
                        shutdown(fc, socket.SHUT_RDWR)
                        shutdown(ic, socket.SHUT_RDWR)

                worker = threading.Thread(target=work)
                worker.start()
            listener.close()
            try:
                self.frames(fc, frames, fps)
            except (ConnectionResetError, BrokenPipeError):
                # A cancelled pull may have already started sending its pixels.
                pass
            finally:
                self.stopping.set()
                if enabled:
                    shutdown(ic, socket.SHUT_RD)
                    worker.join()
            if errors:
                raise errors[0]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--target", required=True, help="existing WinXP.si Arc tab ID")
    parser.add_argument(
        "--socket",
        type=Path,
        help="new socket in a private directory, omit for snapshot only",
    )
    parser.add_argument(
        "--output",
        type=Path,
        required=True,
        help="new private folder for snapshot and diagnostics",
    )
    parser.add_argument(
        "--binding", type=Path, help="binding.json from the reviewed snapshot"
    )
    parser.add_argument(
        "--enable-input",
        action="store_true",
        help="allow a client to negotiate pointer input",
    )
    parser.add_argument(
        "--enable-keyboard",
        action="store_true",
        help="also advertise Unicode text and editing/navigation keys",
    )
    args = parser.parse_args()
    os.umask(0o077)
    check(not args.enable_input or args.socket, "input requires socket")
    check(not args.enable_keyboard or args.enable_input, "keyboard requires input")
    root = (
        Path(os.environ.get("XDG_STATE_HOME", Path.home() / ".local/state"))
        / "windowsagent/Tools/realtime-action"
    )
    out = args.output.resolve()
    check(
        any(out.is_relative_to((root / k).resolve()) for k in ("tmp", "data")),
        "use a private realtime-action output directory",
    )
    path = args.socket
    if path:
        check(
            path.is_absolute()
            and path.parent.stat().st_mode & 0o077 == 0
            and path.parent.stat().st_uid == os.getuid(),
            "use an owner-only socket directory",
        )
    addr = address(args.target)
    with ExitStack() as stack:
        video = Page(stack, addr)
        if args.binding:
            check(
                list(video.binding) == json.loads(args.binding.read_bytes()),
                "reviewed document or viewport changed",
            )
        mouse = None
        if args.enable_input:
            mouse = Page(stack, addr)
            check(video.binding == mouse.binding, "mixed document bindings")
        _, png, _ = video.frame()
        out.mkdir(mode=0o700, parents=True, exist_ok=False)
        (out / "first.png").write_bytes(png)
        (out / "binding.json").write_text(json.dumps(video.binding) + "\n")
        if not path:
            print(
                json.dumps(
                    dict(snapshot=str(out / "first.png"), width=video.w, height=video.h)
                )
            )
            return
        log = stack.enter_context((out / "device.jsonl").open("x"))
        listener = stack.enter_context(
            socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        )
        listener.bind(str(path))
        stat = path.lstat()
        try:
            path.chmod(0o600)
            listener.listen(2)
            print(
                json.dumps(
                    dict(
                        event="listening",
                        frames=FRAMES,
                        actions=ACTIONS if mouse else None,
                    )
                ),
                flush=True,
            )
            Device(video, mouse, log, keyboard=args.enable_keyboard).serve(listener)
        finally:
            if path.exists() and path.lstat().st_ino == stat.st_ino:
                path.unlink()


if __name__ == "__main__":
    main()
