"""On-demand discovery for the configured PC's explicitly paired resident."""

import argparse
import hashlib
import http.client
import ipaddress
import json
import os
import re
import socket
import subprocess
import sys
from pathlib import Path, PureWindowsPath

import poe2_player_state as player_state
from companion_client import PROFILE, Client, run, validate_review


def signal(origin, executable, pin, operation):
    if not re.fullmatch("[0-9a-f]{64}", pin) or operation not in {"wake", "stop"}:
        raise SystemExit("Invalid Companion signal")
    path = PureWindowsPath(executable)
    if (
        not path.is_absolute()
        or not re.fullmatch("[a-zA-Z]:", path.drive)
        or ".." in path.parts
        or path.name != "windows-companion.exe"
    ):
        raise SystemExit("Invalid paired executable")
    client = Path(__file__).with_name("windowsagent_client.py")
    proc = subprocess.run(
        [
            sys.executable,
            str(client),
            "--url",
            origin,
            "exec",
            "run",
            "--executable",
            executable,
            "--arg=--" + operation + "=" + pin,
            "--window",
            "hidden",
            "--execution-timeout",
            "5",
        ],
        capture_output=True,
        timeout=15,
    )
    if proc.returncode:
        raise SystemExit("Companion signal transport failed")
    report = json.loads(proc.stdout)
    if report.get("state") != "COMPLETED" or report["output"].get("exitCode") != 0:
        raise SystemExit("RESIDENT_UNAVAILABLE " + report["invocationId"])
    return report["invocationId"]


def paired(directory, origin, command, operation=None, payload=None, selector=PROFILE):
    if selector != PROFILE and command not in ("invoke", "guide", "discover"):
        raise SystemExit("Unsupported command for Skill selection")
    if not (directory / "pair.json").is_file():
        raise SystemExit("COMPANION_NOT_PAIRED")
    pair = json.loads((directory / "pair.json").read_text())
    if pair["originSha256"] != hashlib.sha256(origin.encode()).hexdigest():
        raise SystemExit("Pairing belongs to another configured PC")
    meta = json.loads((directory / "ready.json").read_text())
    host, port = meta["address"].rsplit(":", 1)
    address = ipaddress.IPv4Address(host)
    if (
        not meta.get("resident")
        or not meta["reverse"]
        or not 1024 <= int(port) <= 65535
        or not any(
            address in ipaddress.ip_network(block)
            for block in (
                "127.0.0.0/8",
                "10.0.0.0/8",
                "172.16.0.0/12",
                "192.168.0.0/16",
                "100.64.0.0/10",
            )
        )
    ):
        raise SystemExit("Invalid receiver metadata")
    validate_review(meta, (directory / "reviewed.sha256").read_text().strip())
    pin = meta["certificateSha256"]
    if command == "stop":
        return {"stopRequested": signal(origin, pair["executable"], pin, "stop")}
    with socket.create_server((host, int(port)), backlog=1) as listener:
        listener.settimeout(10)
        invocation = signal(origin, pair["executable"], pin, "wake")
        accepted, _ = listener.accept()
    with accepted:
        client = Client(directory, accepted)
        try:
            if command == "player-state":
                return player_state.compose(client, payload)
            if command == "discover":
                catalog, _, skill = client.select(selector)
                return {
                    "wakeInvocation": invocation,
                    "skills": catalog["skills"],
                    "id": skill["id"],
                    "version": skill["version"],
                    "description": skill["description"],
                    "operations": sorted(skill["operations"]),
                    "harnessCompositions": [player_state.CAPABILITY]
                    if skill["id"] == player_state.PROFILE
                    and skill["version"] == "1.0.0"
                    else [],
                    "guide": skill["SKILL.md"],
                }
            return run(client, directory, command, operation, payload, selector)
        finally:
            if client.connection:
                client.connection.close()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument(
        "command",
        nargs="?",
        default="discover",
        choices=[
            "player-state",
            "catalog",
            "discover",
            "guide",
            "login",
            "status",
            "invoke",
            "stop",
        ],
    )
    parser.add_argument("operation", nargs="?")
    parser.add_argument("--skill", metavar="ID@VERSION")
    args = parser.parse_args()
    if args.skill is not None and (
        not args.skill or args.command not in ("guide", "discover", "invoke")
    ):
        parser.error("--skill requires guide, discover or invoke")
    if (args.command == "invoke") != bool(args.operation):
        parser.error("invoke requires one operation, other commands take no arguments")
    env = Path(
        os.environ.get("WINDOWS_AGENT_PC_ENV")
        or Path.home() / ".config/windowsagent/pc.env"
    )
    payload = json.load(sys.stdin) if args.command == "invoke" else None
    if args.command == "player-state":
        payload = player_state.read_input(sys.stdin.buffer)
    result = paired(
        env.parent / "companion",
        os.environ["WINDOWS_AGENT_HTTP_ORIGIN"],
        args.command,
        args.operation,
        payload,
        args.skill or PROFILE,
    )
    print(json.dumps(result, ensure_ascii=False))


if __name__ == "__main__":
    try:
        main()
    except player_state.StateError as error:
        raise SystemExit(json.dumps({"error": error.detail})) from None
    except (
        OSError,
        ValueError,
        KeyError,
        TypeError,
        subprocess.TimeoutExpired,
        http.client.HTTPException,
    ) as error:
        raise SystemExit(
            f"Companion configuration or transport failure ({type(error).__name__})"
        ) from None
