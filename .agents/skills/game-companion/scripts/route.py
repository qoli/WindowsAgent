#!/usr/bin/env python3
"""Select a persistent development conversation or provision a new research conversation."""

import argparse
from contextlib import contextmanager
import fcntl
import json
import os
from pathlib import Path
import re
import tempfile

from threads import create_thread, first_turn_access, thread_id, verify_thread


@contextmanager
def locked_config(path):
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    with (path.parent / ".config.lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        config = {"version": 1, "games": {}}
        if path.exists():
            config = json.loads(path.read_text(encoding="utf-8"))
        if config["version"] != 1 or not isinstance(config["games"], dict):
            raise ValueError("Unrecognized game-companion config")
        yield config


def save(path, config):
    with tempfile.NamedTemporaryFile(
        mode="w", encoding="utf-8", dir=path.parent, delete=False
    ) as f:
        temp = Path(f.name)
        try:
            json.dump(config, f, ensure_ascii=False, indent=2)
            f.write("\n")
            f.flush()
            os.fsync(f.fileno())
            os.replace(temp, path)
        finally:
            temp.unlink(missing_ok=True)


def label(text):
    text = text.strip()
    if not text or not text.isprintable() or len(text) > 120:
        raise ValueError("Use a short, nonempty label on one line")
    return text


def route(args, path):
    cwd = Path.cwd().resolve()
    with locked_config(path) as config:
        games = config["games"]
        if not args.game:
            return {"games": list(games)}
        game = next(
            (g for g in games if g.casefold() == args.game.casefold()), args.game
        )
        entry = games.setdefault(game, {"development": {}, "research": []})
        lines, research = entry["development"], entry["research"]
        if not isinstance(lines, dict) or not isinstance(research, list):
            raise ValueError("Malformed game routing entry")
        if args.command == "show":
            return {"game": game, "development": lines, "researchCount": len(research)}

        kind = args.command
        created = False
        if kind == "access":
            uid = thread_id(args.uuid)
            if not any(
                ref["threadId"] == uid and ref["cwd"] == str(cwd)
                for ref in [*lines.values(), *research]
            ):
                raise ValueError("No matching conversation for this game and workspace")
            return {"threadId": uid, "firstTurnAccess": first_turn_access(uid, cwd)}
        if kind == "research":
            title = f"{game} · 研究 · {args.topic}"
            uid = create_thread(cwd, title)
            research.append({"threadId": uid, "topic": args.topic, "cwd": str(cwd)})
            created = True
        else:
            if not re.fullmatch(r"[a-z0-9][a-z0-9_-]{0,63}", args.line):
                raise ValueError("Expected a lowercase development line key")
            if args.line in lines:
                record = lines[args.line]
                uid = thread_id(record["threadId"])
                if record["cwd"] != str(cwd):
                    raise ValueError(
                        "Existing development line belongs to a different workspace"
                    )
                if kind == "bind" and args.uuid != uid:
                    raise ValueError("Development line already has a different UUID")
                verify_thread(uid, cwd)
                return {
                    "game": game,
                    "line": args.line,
                    "threadId": uid,
                    "created": False,
                }
            scope = args.scope
            if not scope and args.line != "main":
                raise ValueError(
                    "Describe the distinct scope of the new development line"
                )
            scope = scope or "Action"
            if kind == "bind":
                uid = thread_id(args.uuid)
                verify_thread(uid, cwd)
                if any(
                    uid == ref["threadId"]
                    for item in games.values()
                    for ref in [*item["development"].values(), *item["research"]]
                ):
                    raise ValueError("UUID already belongs to a different assignment")
            else:
                uid = create_thread(cwd, f"{game} · {args.line} · {scope}")
                created = True
            lines[args.line] = {"threadId": uid, "scope": scope, "cwd": str(cwd)}

        try:
            save(path, config)
        except OSError as error:
            raise OSError(f"Could not record {uid}. No task sent. {error}") from error
        result = {"game": game, "threadId": uid, "created": created}
        if kind != "research":
            result["line"] = args.line
        if created:
            result["access"] = "Full Access"
        return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("show").add_argument("game", type=label, nargs="?")
    access = commands.add_parser(
        "access", help="Read back first-turn permissions after dispatch"
    )
    access.add_argument("game", type=label)
    access.add_argument("uuid")
    for name in ("action", "bind", "research"):
        command = commands.add_parser(name)
        command.add_argument("game", type=label)
        if name == "research":
            command.add_argument("--topic", required=True, type=label)
        else:
            command.add_argument("--line", default="main")
            command.add_argument("--scope", type=label)
            if name == "bind":
                command.add_argument("uuid")
    args = parser.parse_args()
    os.umask(0o077)
    try:
        path = Path.home() / ".config" / "game-companion" / "config.json"
        print(json.dumps(route(args, path), ensure_ascii=False))
    except (ValueError, TypeError, KeyError, OSError) as error:
        parser.exit(1, f"route: {error}\n")


if __name__ == "__main__":
    main()
