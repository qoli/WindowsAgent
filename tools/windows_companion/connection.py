"""One outgoing, pinned WindowsAgent SFTP connection. No listener or remote commands."""

import contextlib
import json
import os
import re
import select
import subprocess
import sys
import tempfile
import time
import tty
from pathlib import Path, PureWindowsPath

from .artifacts import require

CLIENT = Path.home() / ".agents/skills/use-windows-pc/scripts/sftp.sh"


def pc(*args, quiet=False):
    result = json.loads(
        subprocess.check_output(
            [
                sys.executable,
                str(CLIENT.with_name("windowsagent_client.py")),
                "--url",
                os.environ["WINDOWS_AGENT_HTTP_ORIGIN"],
                *args,
            ]
        )
    )
    if args[0] == "health":
        require(result["status"] == "ok", "unhealthy")
        return
    if not quiet:
        print(result["invocationId"], result["state"])
    require(result["state"] == "COMPLETED", "execution_failed")
    return result["output"]


def app_data(quiet=False):
    out = pc(
        "exec",
        "run",
        "--executable",
        r"C:\Windows\System32\cmd.exe",
        "--arg",
        "/d",
        "--arg",
        "/c",
        "--arg",
        "set LOCALAPPDATA",
        quiet=quiet,
    )
    lines = [
        s.split("=", 1)[1]
        for s in out["stdout"]["text"].splitlines()
        if s.upper().startswith("LOCALAPPDATA=")
    ]
    require(out["exitCode"] == 0 and len(lines) == 1, "session_folder_unknown")
    return PureWindowsPath(lines[0])


class TransportError(Exception):
    pass


class SFTP:
    # Each client supplies its own allowed remote paths.
    directories: re.Pattern
    files: re.Pattern

    def __init__(self, directory, state):
        if not self.directories.fullmatch(directory) or ".." in directory.split("/"):
            raise ValueError("invalid companion folder")
        self.directory = directory
        self.tmp = tempfile.TemporaryDirectory(dir=state)
        self.dest = Path(self.tmp.name) / "frame"
        self.master, slave = os.openpty()
        try:
            tty.setraw(slave)
            self.proc = subprocess.Popen(
                [str(CLIENT), "-q", "-b", "-"],
                cwd=self.tmp.name,
                stdin=subprocess.PIPE,
                stdout=slave,
                stderr=slave,
                env={**os.environ, "LC_ALL": "C"},
            )
        except Exception:
            os.close(self.master)
            self.tmp.cleanup()
            raise
        finally:
            os.close(slave)

    def __enter__(self):
        return self

    def __exit__(self, *_):
        with contextlib.suppress(OSError):
            self.proc.stdin.close()
        try:
            self.proc.wait(2)
        except subprocess.TimeoutExpired:
            self.proc.kill()
            self.proc.wait()
        os.close(self.master)
        self.tmp.cleanup()

    def _send(self, command):
        data = bytearray()
        deadline = time.monotonic() + 12
        try:
            self.proc.stdin.write((command + "\n@pwd\n").encode("utf8"))
            self.proc.stdin.flush()
            while not (
                data.endswith(b"\n")
                and data.splitlines()[-1].startswith(b"Remote working directory: /")
            ):
                if (
                    len(data) > 32768
                    or not select.select(
                        [self.master], [], [], max(0, deadline - time.monotonic())
                    )[0]
                ):
                    raise TransportError("sftp_timeout")
                chunk = os.read(self.master, 8192)
                if not chunk:
                    raise TransportError("sftp_closed")
                data.extend(chunk)
        except OSError as exc:
            raise TransportError("sftp_disconnected") from exc
        return b"\n".join(data.splitlines()[:-1]).strip()

    def get(self, relative, limit):
        if not self.files.fullmatch(relative):
            raise ValueError("untrusted transfer path")
        path = self.directory + "/" + relative
        # Only fixed filenames and checked lowercase hex IDs ever enter SFTP.
        info = self._send(f'@ls -ln "{path}"')
        fields = info.split()
        if (
            not info.startswith(b"-")
            or len(fields) < 5
            or not fields[4].isdigit()
            or not 0 < int(fields[4]) <= limit
        ):
            raise TransportError("sftp_file_size")
        self.dest.unlink(missing_ok=True)
        try:
            self._send(f'@get "{path}" frame')
            with self.dest.open("rb") as stream:
                body = stream.read(limit + 1)
            if not 0 < len(body) <= limit:
                raise TransportError("sftp_length")
            return body
        finally:
            self.dest.unlink(missing_ok=True)
