"""Stage and start one finite map producer, using the use-windows-pc clients."""

import argparse
import hashlib
import ipaddress
import json
import os
from pathlib import Path, PureWindowsPath
import secrets
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request

GAME = "PathOfExileSteam.exe"


def run(*args, **kwargs):
    return subprocess.run(
        args, check=True, stdout=subprocess.PIPE, text=True, timeout=90, **kwargs
    ).stdout


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("key", type=Path)
    parser.add_argument("--port", type=int, default=8799)
    parser.add_argument("--seconds", type=int, default=86400)
    args = parser.parse_args()
    if not 10 <= args.seconds <= 86400 or not 1024 <= args.port <= 65535:
        parser.error("invalid duration or port")
    if not args.binary.is_file() or not args.key.is_file():
        raise SystemExit("build the producer and start the LAN viewer first")
    if args.key.stat().st_size != 32 or args.key.stat().st_mode & 0o077:
        parser.error("expected a private 32-byte producer key")
    scripts = (
        Path(
            os.environ.get(
                "WINDOWS_PC_SKILL", Path.home() / ".agents/skills/use-windows-pc"
            )
        )
        / "scripts"
    )
    origin = os.environ["WINDOWS_AGENT_HTTP_ORIGIN"]
    client = [
        sys.executable,
        scripts / "windowsagent_client.py",
        "--url",
        origin,
        "exec",
    ]
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as route:
        route.connect((os.environ["WINDOWS_AGENT_HOST"], 8787))
        ip = ipaddress.IPv4Address(route.getsockname()[0])
        if not any(
            ip in ipaddress.ip_network(cidr)
            for cidr in (
                "10.0.0.0/8",
                "172.16.0.0/12",
                "192.168.0.0/16",
                "100.64.0.0/10",
            )
        ):
            raise SystemExit("expected a private route to the configured Windows PC")
        receiver = f"{ip}:{args.port}"

    local = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    state_url = "http://127.0.0.1:%d/api/state" % args.port

    def fetch(url):
        with local.open(url, timeout=5) as response:
            return json.load(response)

    if fetch(origin + "/healthz")["status"] != "ok":
        raise SystemExit("Capture unavailable")
    current = fetch(state_url)
    if current.get("version") != "poe2-map-v9/1":
        raise SystemExit("incompatible viewer")
    if current["status"] not in (
        "offline",
        "ended",
    ):
        raise SystemExit("Viewer already has a producer")
    temp = json.loads(
        run(
            *client,
            "run",
            "--executable",
            r"C:\Windows\System32\cmd.exe",
            "--arg",
            "/d",
            "--arg",
            "/c",
            "--arg",
            "set TEMP",
        )
    )
    if temp["state"] != "COMPLETED" or temp["output"]["exitCode"]:
        raise SystemExit("TEMP query failed")
    [folder] = [
        s[5:]
        for s in temp["output"]["stdout"]["text"].splitlines()
        if s.upper().startswith("TEMP=")
    ]
    dest = PureWindowsPath(folder, "poe2-map-" + secrets.token_hex(8) + ".exe")
    if not dest.is_absolute() or len(dest.drive) != 2:
        raise SystemExit("invalid TEMP")
    remote = "/" + dest.as_posix()

    def quote(value):
        if any(c in str(value) for c in '\r\n"*?[]\\'):
            raise SystemExit("unsafe batch path")
        return f'"{value}"'

    def transfer(commands):
        run(scripts / "sftp.sh", "-q", "-b", "-", input=commands)

    # No log, shot, endpoint or credential is written to the checkout.
    with tempfile.TemporaryDirectory(dir=args.key.parent) as tmp:
        copy = Path(tmp, "check.exe")
        transfer(
            f"put {quote(args.binary.resolve())} {quote(remote)}\nget {quote(remote)} {quote(copy)}\n"
        )
        try:
            digest = hashlib.sha256(copy.read_bytes()).hexdigest()
            if digest != hashlib.sha256(args.binary.read_bytes()).hexdigest():
                raise SystemExit("producer digest mismatch")
            capture = json.loads(
                run(scripts / "capture.sh", "--output-dir", tmp, "--no-cursor")
            )
            fg, rule = capture["foreground"], capture["rule"]
            if (
                fg["executable_name"] != GAME
                or not fg["process_id"]
                or rule["id"] != GAME
                or rule["status"] != "matched"
                or rule["schemaVersion"] != 7
                or (capture["width"], capture["height"]) != (2560, 1440)
            ):
                raise SystemExit(
                    "expected the foreground POE2 Steam session at 2560x1440"
                )
            if (
                fetch(origin + rule["actions"]["url"])["generation"]
                != rule["generation"]
            ):
                raise SystemExit("rule generation mismatch")
            transfer(f"put {quote(args.key.resolve())} {quote(remote + '.key')}\n")
        except BaseException:
            transfer(f"-rm {quote(remote + '.key')}\n-rm {quote(remote)}\n")
            raise
        try:
            receipt = json.loads(
                run(
                    *client,
                    "start",
                    "--executable",
                    str(dest),
                    "--arg",
                    str(fg["process_id"]),
                    "--arg",
                    receiver,
                    "--arg",
                    str(args.seconds),
                    "--window",
                    "hidden",
                )
            )
        except BaseException:
            # A lost creation receipt is ambiguous. Remove only the temporary
            # key. Never issue a second start or kill an unverified process.
            transfer(f"-rm {quote(remote + '.key')}\n")
            raise
        print(
            json.dumps(
                {
                    "capture": capture["id"],
                    "game": fg["executable_name"],
                    "generation": rule["generation"],
                    "file": dest.name,
                    "sha256": digest,
                    "state": receipt.get("state"),
                    "pid": receipt.get("output", {}).get("pid"),
                    "invocationId": receipt.get("invocationId"),
                }
            )
        )
        if receipt.get("state") != "COMPLETED":
            transfer(f"-rm {quote(remote + '.key')}\n")
            raise SystemExit("inspect producer creation receipt")
        deadline = time.monotonic() + 25
        while time.monotonic() < deadline:
            state = fetch(state_url)
            if state["at"] > current["at"] and state["status"] not in (
                "offline",
                "starting",
            ):
                if state["status"] not in ("live", "hidden", "paused"):
                    raise SystemExit("producer stopped: " + state["status"])
                print(
                    json.dumps(
                        {
                            "viewer": f"http://{receiver}/",
                            "status": state["status"],
                            "area": state.get("area"),
                            "mode": state.get("mode"),
                            "seconds": args.seconds,
                        }
                    )
                )
                return
            time.sleep(0.35)
        transfer(f"-rm {quote(remote + '.key')}\n")
        raise SystemExit("process launched but no signed frame arrived")


if __name__ == "__main__":
    main()
