"""On-demand discovery for the configured PC's trusted LAN Companion."""

import argparse
import http.client
import json
import os
import sys
from pathlib import Path

import poe2_player_state as player_state
from companion_client import PROFILE, Client, run


def execute(
    directory, origin, state, command, operation=None, payload=None, selector=PROFILE
):
    if selector != PROFILE and command not in ("invoke", "guide", "discover"):
        raise SystemExit("Unsupported command for Skill selection")
    client = Client(origin, state)
    if command == "player-state":
        return player_state.compose(client, payload)
    if command == "discover":
        catalog, _, skill = client.select(selector)
        return {
            "skills": catalog["skills"],
            "id": skill["id"],
            "version": skill["version"],
            "description": skill["description"],
            "operations": sorted(skill["operations"]),
            "harnessCompositions": [player_state.CAPABILITY]
            if skill["id"] == player_state.PROFILE and skill["version"] == "1.0.0"
            else [],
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
            "player-state",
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
    if args.command == "player-state":
        payload = player_state.read_input(sys.stdin.buffer)
    state = Path(os.environ.get("XDG_STATE_HOME") or Path.home() / ".local/state")
    result = execute(
        env.parent / "companion",
        os.environ["WINDOWS_AGENT_HTTP_ORIGIN"],
        state / "windowsagent" / "companion",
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
        http.client.HTTPException,
    ) as error:
        raise SystemExit(
            f"Companion configuration or transport failure ({type(error).__name__})"
        ) from None
