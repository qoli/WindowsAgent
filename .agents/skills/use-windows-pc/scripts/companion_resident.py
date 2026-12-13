"""On-demand discovery for the configured PC's trusted LAN Companion."""

import argparse
import http.client
import json
import os
import sys
from pathlib import Path

from companion_client import Client, run, state_directory


def execute(
    directory, origin, state, command, operation=None, payload=None, selector=None
):
    if selector is not None and command not in ("invoke", "guide", "discover"):
        raise SystemExit("Unsupported command for Skill selection")
    client = Client(origin, state)
    if command == "discover":
        catalog, _, skill = client.select(selector)
        return {
            "skills": catalog["skills"],
            "id": skill["id"],
            "version": skill["version"],
            "description": skill["description"],
            "operations": sorted(skill["operations"]),
            "guide": skill["SKILL.md"],
        }
    return run(client, directory, command, operation, payload, selector)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument(
        "command",
        nargs="?",
        default="discover",
        choices=[
            "catalog",
            "discover",
            "guide",
            "login",
            "status",
            "invoke",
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
    result = execute(
        env.parent / "companion",
        os.environ["WINDOWS_AGENT_HTTP_ORIGIN"],
        state_directory(),
        args.command,
        args.operation,
        payload,
        args.skill,
    )
    print(json.dumps(result, ensure_ascii=False))


if __name__ == "__main__":
    try:
        main()
    except (
        OSError,
        ValueError,
        KeyError,
        TypeError,
        http.client.HTTPException,
    ) as error:
        raise SystemExit(
            f"Companion configuration or transport failure ({type(error).__name__})"
        ) from None
