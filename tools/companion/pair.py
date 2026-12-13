"""Start a verified resident on the resolved PC and pair one Harness directory."""

import argparse
import hashlib
import json
import os
import secrets
import socket
import subprocess
import sys
import tempfile
import time
from pathlib import Path, PureWindowsPath

ROOT = Path(__file__).resolve().parents[2]
SCRIPTS = ROOT / ".agents/skills/use-windows-pc/scripts"
BUILD = ROOT / ".build"

sys.path.insert(0, str(SCRIPTS))
from companion_client import validate_review  # noqa: E402


def fetch(remote, local, *, await_creation=False):
    source = "/" + remote.as_posix()
    for path in [source, str(local)]:
        if any(c in path for c in '"\r\n*?[]'):
            raise SystemExit("Unsupported SFTP path")
    # Only the just-started process may still be publishing its new file.
    # Missing-file replies can be polled. Transport and trust errors are final.
    deadline = time.monotonic() + 6
    while True:
        proc = subprocess.run(
            [SCRIPTS / "sftp.sh", "-q", "-b", "-"],
            input=f'get "{source}" "{local}"\n',
            capture_output=True,
            text=True,
            timeout=20,
            env={**os.environ, "LC_ALL": "C"},
        )
        if proc.returncode == 0:
            return
        if (
            not await_creation
            or time.monotonic() >= deadline
            or not any(
                msg in proc.stderr.lower() for msg in ("no such file", "not found")
            )
        ):
            raise SystemExit("Could not read back Companion artifact")
        time.sleep(0.25)


def pair(exe):
    origin = os.environ["WINDOWS_AGENT_HTTP_ORIGIN"]
    env = Path(
        os.environ.get("WINDOWS_AGENT_PC_ENV")
        or Path.home() / ".config/windowsagent/pc.env"
    )
    target = env.parent / "companion"
    if target.exists():
        raise SystemExit(
            "Pairing path exists. Stop the old resident and archive its directory first."
        )
    if (
        not exe.is_absolute()
        or len(exe.drive) != 2
        or ".." in exe.parts
        or exe.name != "windows-companion.exe"
    ):
        raise SystemExit("Expected the installed windows-companion.exe drive path")
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as probe:
        probe.connect((os.environ["WINDOWS_AGENT_HOST"], 8787))
        host = probe.getsockname()[0]
    with socket.create_server((host, 0)) as receiver:
        peer = f"{host}:{receiver.getsockname()[1]}"
    with tempfile.TemporaryDirectory() as tmp:
        check = Path(tmp) / "verify.exe"
        fetch(exe, check)
        if check.read_bytes() != (BUILD / exe.name).read_bytes():
            raise SystemExit(
                "Installed Companion binary differs from the reviewed Windows build"
            )
    bundle = subprocess.check_output(
        [BUILD / "companion", "--digest"], text=True
    ).strip()
    secret = secrets.token_hex(32)
    auth = hashlib.sha256(secret.encode()).hexdigest()
    ready = exe.with_name("ready-" + secrets.token_hex(12) + ".json")
    target.mkdir(mode=0o700)
    (target / "secret").write_text(secret)
    (target / "reviewed.sha256").write_text(bundle)
    report = json.loads(
        subprocess.check_output(
            [
                sys.executable,
                SCRIPTS / "windowsagent_client.py",
                "--url",
                origin,
                "exec",
                "start",
                "--executable",
                str(exe),
                "--arg=--resident",
                "--arg=--connect=" + peer,
                "--arg=--ready-file=" + str(ready),
                "--arg=--token-sha256=" + auth,
                "--window",
                "hidden",
            ],
            timeout=20,
        )
    )
    if report["state"] != "COMPLETED" or report["output"]["sessionId"] <= 0:
        raise SystemExit("Resident did not start in a signed-in session")
    print(
        json.dumps(
            {
                "launch": report["invocationId"],
                "pid": report["output"]["pid"],
                "session": report["output"]["sessionId"],
            }
        ),
        flush=True,
    )
    fetch(ready, target / "ready.json", await_creation=True)
    meta = json.loads((target / "ready.json").read_text())
    validate_review(meta, bundle)
    if (
        meta.get("resident") is not True
        or meta["address"] != peer
        or meta.get("reverse") is not True
    ):
        raise SystemExit("Resident metadata mismatch")
    (target / "pair.json").write_text(
        json.dumps(
            {
                "originSha256": hashlib.sha256(origin.encode()).hexdigest(),
                "executable": str(exe),
            }
        )
    )
    result = json.loads(
        subprocess.check_output([SCRIPTS / "companion.sh", "discover"], timeout=35)
    )
    print(
        json.dumps(
            {
                k: result[k]
                for k in ("wakeInvocation", "id", "version", "operations", "skills")
            }
        )
    )


if __name__ == "__main__":
    os.umask(0o077)
    parser = argparse.ArgumentParser()
    parser.add_argument("executable", type=PureWindowsPath)
    args = parser.parse_args()
    if not os.environ.get("WINDOWS_AGENT_HTTP_ORIGIN"):
        parser.error("Source the use-windows-pc resolver first")
    pair(args.executable)
