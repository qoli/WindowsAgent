"""Native F9 controller for a separately authorized Codex-compatible relay."""

import contextlib
from hashlib import sha256
import os
from pathlib import Path
import re
import sys
import termios
import time

from codex_rpc import AppServer, WRITES
from inbox import ID, UUID, require
from remote_access import RelayAccess
from remote_wire import CLIENT_NAME, RelayStream, encode


ROLLOUT = re.compile(
    r"rollout-[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}-[0-9]{2}-[0-9]{2}-"
    rf"({UUID.pattern})(?:_{UUID.pattern})?\.jsonl(?:\.zst)?"
)


def host_key(origin, client, environment):
    return sha256(encode([origin, client, environment]).encode()).hexdigest()[:32]


def read_pairing_code(origin):
    # No argument, environment, pipe, fallback to echoed input or code in logs.
    require(sys.stdin.isatty() and sys.stderr.isatty(), "local_terminal_required")
    fd = sys.stdin.fileno()
    saved = termios.tcgetattr(fd)
    private = termios.tcgetattr(fd)
    private[3] &= ~(termios.ECHO | termios.ECHONL)
    termios.tcsetattr(fd, termios.TCSAFLUSH, private)
    try:
        print(
            f"Pair with {origin} only. Enter its code (hidden) > ",
            file=sys.stderr,
            end="",
            flush=True,
        )
        data = sys.stdin.buffer.readline(64)
    finally:
        termios.tcsetattr(fd, termios.TCSAFLUSH, saved)
        print(file=sys.stderr, flush=True)
    require(data.endswith(b"\n") and data.isascii(), "invalid_pairing_code")
    compact = re.sub(rb"[ \t\r\n-]", b"", data)
    require(re.fullmatch(rb"[a-zA-Z0-9]{8}", compact), "invalid_pairing_code")
    return compact.decode("ascii").upper()


def verify_local_thread(thread, target):
    # Codex can create a separate rollout ID after the thread ID. The first
    # UUID always identifies the thread. Check only local filesystem metadata.
    home = Path(os.environ.get("CODEX_HOME") or Path.home() / ".codex")
    sessions = home.resolve() / "sessions"
    path = Path(thread.get("path") or "")
    match = ROLLOUT.fullmatch(path.name)
    require(
        thread.get("id") == target
        and match
        and match[1] == target
        and path.is_relative_to(sessions)
        and ".." not in path.parts
        and path.resolve().is_relative_to(sessions.resolve())
        and path.is_file(),
        "remote_local_thread_unverified",
    )


class RemoteClient(AppServer):
    """Pair or inspect before opening one pinned, already running local host."""

    transport = "remote"
    client_name = CLIENT_NAME

    def __init__(self, root, thread, host=None):
        require(UUID.fullmatch(thread), "invalid_thread")
        require(host is None or ID.fullmatch(host), "invalid_remote_host")
        super().__init__(thread, "steer")
        self.root = root
        self.remote_host = host
        self.ready = self.verified = False

        self.access = self.stream = None

    def __enter__(self):
        self.access = RelayAccess(self.root)
        try:
            if self.remote_host is not None:
                self._open()
            return self
        except BaseException:
            self.close()
            raise

    def list_hosts(self):
        hosts = self.access.list_hosts()
        result = {
            host_key(self.access.profile["origin"], self.access.client, k): v
            for k, v in hosts.items()
        }
        require(len(hosts) == len(result), "ambiguous_remote_host")
        return result

    def inspect(self, pair=False):
        require(self.remote_host is None, "remote_control_already_open")
        before = current = self.list_hosts()
        state = "listed"
        if pair:
            self.access.pair(read_pairing_code(self.access.profile["origin"]))
            try:
                current = self.list_hosts()
            except Exception:
                raise ValueError("remote_pair_unconfirmed") from None
            # An HTTP receipt cannot identify which device accepted a pairing.
            # Even a single new entry needs an explicit host selection.
            state = (
                "host_added"
                if len(current.keys() - before.keys()) == 1
                else "check_hosts"
            )
        self.access.record_listing(len(current))
        entries = []
        for key, h in current.items():
            label = h.get("display_name") or h.get("name") or h.get("host_name")
            if sys.stderr.isatty() and isinstance(label, str):
                print(key, ascii(label[:256]), file=sys.stderr)
            entries.append(dict(host=key, online=h["online"], added=key not in before))
        return dict(state=state, hosts=entries)

    def _open(self):
        entry = self.list_hosts().get(self.remote_host)
        require(entry, "remote_host_not_found")
        require(entry["online"], "remote_host_offline")
        owner = entry["env_id"]
        self.stream = RelayStream(self.access.client, owner)
        self.ws = self.access.connect()
        info = self._initialize()
        status = self._call("remoteControl/status/read")
        require(status.get("environmentId") == owner, "remote_host_mismatch")
        require(status.get("status") == "connected", "remote_host_offline")
        home = Path(os.environ.get("CODEX_HOME") or Path.home() / ".codex")
        require(
            info.get("platformOs") == "macos"
            and info.get("codexHome") in {str(home), str(home.resolve())},
            "remote_requires_same_mac",
        )
        self.ready = True

    def status(self):
        self.verified = False
        status = super().status()
        self.verified = True
        return status

    def call(self, method, **params):
        require(self.ready, "remote_host_unverified")
        if method in WRITES[self.mode]:
            require(self.verified, "remote_local_thread_unverified")
        result = super().call(method, **params)
        if method == "thread/read":
            verify_local_thread(result["thread"], self.thread)
        return result

    def _send(self, obj):
        require(len(encode(obj).encode()) < 256 << 10, "rpc_request_too_large")
        for packet in self.stream.send(obj):
            try:
                self.ws.send(packet)
            except Exception:
                raise ValueError("remote_connection_lost") from None

    def _receive(self, timeout):
        try:
            raw = self.ws.recv(timeout=timeout)
        except TimeoutError:
            raise
        except Exception:
            raise ValueError("remote_connection_lost") from None
        return self.stream.receive(raw)

    def _read(self, end):
        while time.monotonic() < end:
            try:
                message = self._receive(max(0, end - time.monotonic()))
            except TimeoutError:
                break
            if message is not None:
                return message
        raise ValueError("rpc_timeout")

    def drain(self):
        self.stream.check_deadline()
        for _ in range(64):
            try:
                message = self._receive(0)
            except TimeoutError:
                return
            # Leave all tool calls and approvals to Desktop.
            require(message is None or "method" in message, "rpc_response_mismatch")

    def close(self):
        self.ready = self.verified = False
        if self.ws is not None and self.stream is not None:
            with contextlib.suppress(Exception):
                self.ws.send(self.stream.closing())
        super().close()
        self.stream = self.access = None
