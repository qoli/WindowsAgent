"""Scoped Codex App Server calls. Never load or resume a thread."""

import contextlib
import json
import os
from pathlib import Path
import select
import shutil
import stat
import subprocess
import time

from inbox import decode, require


LIMIT = 16 << 20
TIMEOUT = 8
READS = {"thread/read", "thread/turns/list", "thread/items/list"}
WRITES = {
    "queue": {"thread/queue/add", "thread/queue/list", "thread/queue/delete"},
    "steer": {"turn/start", "turn/steer"},
}


def shared_socket(cli, env):
    # Ask the installed CLI for its own managed, local control endpoint.
    # Never start a daemon or attach to a Desktop-private transport.
    result = subprocess.run(
        [cli, "app-server", "daemon", "version"],
        env=env,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
        timeout=TIMEOUT,
    )
    require(result.returncode == 0, "shared_server_unavailable")
    info = decode(result.stdout)
    require(info.get("status") == "running", "shared_server_unavailable")
    path = Path(info["socketPath"])
    # The CLI may provide a user-owned symlink to a shorter socket path
    # on macOS. Pin the validated destination instead of reopening the link.
    require(
        path.is_absolute() and path.lstat().st_uid == os.getuid(),
        "private_control_socket_required",
    )
    path = path.resolve(strict=True)
    meta = path.lstat()
    require(
        stat.S_ISSOCK(meta.st_mode)
        and meta.st_uid == os.getuid()
        and not meta.st_mode & 0o077,
        "private_control_socket_required",
    )
    return path


class AppServer:
    """One target per connection. Don't grant server-initiated tool requests."""

    transport = "direct"
    client_name = "windows_intent"
    remote_host = None

    def __init__(self, thread, mode):
        require(mode in WRITES, "invalid_delivery_mode")
        self.mode = mode
        self.thread = thread
        self.proc = self.ws = None
        self.seq = 0
        self.buffer = bytearray()

    def __enter__(self):
        env = {
            k: v
            for k, v in os.environ.items()
            if k not in ("CODEX_THREAD_ID", "CODEX_TURN_ID")
        }
        cli = shutil.which("codex")
        require(cli, "codex_missing")
        try:
            if self.mode == "steer":
                path = shared_socket(cli, env)
                try:
                    from websockets.sync.client import unix_connect
                except ImportError:
                    raise ValueError("websockets_required") from None
                self.ws = unix_connect(
                    str(path), open_timeout=TIMEOUT, close_timeout=1, max_size=LIMIT
                )
            else:
                self.proc = subprocess.Popen(
                    [cli, "app-server", "--listen", "stdio://"],
                    env=env,
                    stdin=subprocess.PIPE,
                    stdout=subprocess.PIPE,
                    stderr=subprocess.DEVNULL,
                    bufsize=0,
                )
            self._initialize()
            return self
        except BaseException:
            self.close()
            raise

    def _initialize(self):
        info = self._call(
            "initialize",
            clientInfo={"name": self.client_name, "version": "1.0.0"},
            capabilities={"experimentalApi": True},
        )
        self._send({"method": "initialized"})
        return info

    def __exit__(self, *_):
        self.close()

    def close(self):
        if self.ws:
            with contextlib.suppress(Exception):
                self.ws.close()
            self.ws = None
        if self.proc:
            with self.proc as child:
                child.stdin.close()
                try:
                    child.wait(2)
                except subprocess.TimeoutExpired:
                    child.kill()
            self.proc = None

    def _send(self, obj):
        text = json.dumps(obj, ensure_ascii=False, allow_nan=False)
        require(len(text.encode()) < 256 << 10, "rpc_request_too_large")
        if self.ws:
            self.ws.send(text)
            return
        end = time.monotonic() + TIMEOUT
        data = memoryview((text + "\n").encode())
        fd = self.proc.stdin.fileno()
        while data:
            remain = end - time.monotonic()
            require(
                remain > 0 and select.select([], [fd], [], remain)[1], "rpc_timeout"
            )
            n = os.write(fd, data[:4096])
            require(n, "rpc_closed")
            data = data[n:]

    def _read(self, end):
        if self.ws:
            return decode(self.ws.recv(timeout=max(0, end - time.monotonic())))
        fd = self.proc.stdout.fileno()
        while True:
            size = self.buffer.find(b"\n")
            if size >= 0:
                require(size <= LIMIT, "rpc_response_too_large")
                data = self.buffer[:size]
                del self.buffer[: size + 1]
                message = decode(data)
                require(isinstance(message, dict), "invalid_rpc_message")
                return message
            require(len(self.buffer) <= LIMIT, "rpc_response_too_large")
            remain = end - time.monotonic()
            require(
                remain > 0 and select.select([fd], [], [], remain)[0], "rpc_timeout"
            )
            chunk = os.read(fd, min(65536, LIMIT + 1 - len(self.buffer)))
            require(chunk, "rpc_closed")
            self.buffer.extend(chunk)

    def _call(self, method, **params):
        self.seq += 1
        self._send(dict(id=self.seq, method=method, params=params))
        end = time.monotonic() + TIMEOUT
        while time.monotonic() < end:
            msg = self._read(end)
            if "method" in msg:
                # On a shared owner even a negative reply can resolve another
                # client's approval. Only our isolated queue process gets one.
                if "id" in msg and self.mode == "queue":
                    self._send(
                        dict(
                            id=msg["id"], error=dict(code=-32601, message="unsupported")
                        )
                    )
                continue
            require(
                type(msg.get("id")) is int and msg["id"] == self.seq,
                "rpc_response_mismatch",
            )
            # Never propagate arbitrary server error text or tool output to logs.
            require("result" in msg, "codex_" + method.replace("/", "_") + "_failed")
            return msg["result"]
        raise ValueError("rpc_timeout")

    def call(self, method, **params):
        require(method in READS | WRITES[self.mode], "unsupported_codex_method")
        return self._call(method, threadId=self.thread, **params)

    def status(self):
        t = self.call("thread/read", includeTurns=False)["thread"]
        require(
            t["id"] == self.thread
            and not t.get("ephemeral")
            and t.get("canAcceptDirectInput") is not False
            and t.get("threadSource") in (None, "user")
            and not t.get("parentThreadId"),
            "invalid_codex_destination",
        )
        status = t["status"]["type"]
        if self.mode == "steer":
            require(status in ("active", "idle"), "shared_target_not_loaded")
        return status

    def turns(self, limit=4):
        return self.call(
            "thread/turns/list",
            limit=limit,
            sortDirection="desc",
            itemsView="summary",
            deferImages=True,
        )["data"]

    def items(self, turn, *, tail=False):
        page = self.call(
            "thread/items/list",
            turnId=turn,
            limit=100 if tail else 12,
            sortDirection="desc" if tail else "asc",
            deferImages=True,
            deferOutput={"commandExecution": True, "mcpToolCall": True},
        )
        require(all(i["turnId"] == turn for i in page["data"]), "unexpected_turn")
        rows = [i["item"] for i in page["data"]]
        return rows[::-1] if tail else rows

    def queued(self):
        page = self.call("thread/queue/list", limit=100)
        require(not page.get("nextCursor"), "queue_too_large")
        return page["data"]
