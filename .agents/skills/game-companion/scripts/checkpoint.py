#!/usr/bin/env python3
"""Keep small, private game goals across turns of the same Codex conversation."""

import argparse
from contextlib import closing
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import re
import sqlite3
import sys


REQUEST = {"goal", "done_when", "constraints"}
FIELDS = REQUEST | {
    "status",
    "authorization",
    "decisions",
    "confirmed",
    "gaps",
    "uncertain",
    "checks",
    "control",
    "work",
    "next",
    "outcome",
}
OPEN = {"active", "paused"}
LIMIT = 8192


def merge(previous, patch, amend):
    if not isinstance(patch, dict) or not patch or patch.keys() - FIELDS:
        raise ValueError("Expected a nonempty object with known checkpoint fields")
    if any(not isinstance(value, str) for value in patch.values()):
        raise ValueError("Checkpoint fields must be strings")
    patch = {key: value.strip() for key, value in patch.items()}
    if (
        previous
        and not amend
        and any(patch[key] != previous.get(key, "") for key in REQUEST & patch.keys())
    ):
        raise ValueError(
            "Original request changed. Use --amend only for a player correction"
        )
    data = {"status": "active", **previous, **patch}
    status = data["status"]
    if status not in OPEN | {"done", "cancelled"}:
        raise ValueError("Unknown status")
    for key in ("goal", "done_when", "next" if status in OPEN else "outcome"):
        if not data.get(key):
            raise ValueError(f"Missing {key}")
    if status == "done":
        pending = [
            key for key in ("gaps", "uncertain", "work", "checks") if data.get(key)
        ]
        if pending:
            raise ValueError("Unresolved checkpoint fields: " + ", ".join(pending))
    if status in OPEN:
        data.pop("outcome", None)
    else:
        data.pop("next", None)
    body = json.dumps(data, ensure_ascii=False)
    if len(body) > LIMIT:
        raise ValueError("Summarize the checkpoint and refer to evidence by location")
    return body


def run(args):
    thread = os.environ.get("CODEX_THREAD_ID", "").strip()
    if not thread:
        raise ValueError("CODEX_THREAD_ID unavailable. No checkpoint accessed")
    saving = args.command == "save"
    db = Path.home() / ".local" / "state" / "game-companion" / "progress.sqlite3"
    if saving:
        if not re.fullmatch(r"[a-z0-9][a-z0-9_-]{0,79}", args.slot):
            raise ValueError("Use a short lowercase game and objective alias")
        raw = sys.stdin.read(LIMIT + 1)
        if len(raw) > LIMIT:
            raise ValueError("Checkpoint patch too large")
        patch = json.loads(raw)
        db.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    elif not db.exists():
        return {"slot": args.slot, "rev": 0} if args.command == "read" else []

    uri = db.as_uri() + ("?mode=rwc" if saving else "?mode=ro")
    with closing(sqlite3.connect(uri, uri=True)) as conn, conn:
        if saving:
            conn.execute(
                "CREATE TABLE IF NOT EXISTS progress (thread TEXT, slot TEXT, rev INTEGER, "
                "updated TEXT, body TEXT, PRIMARY KEY (thread, slot))"
            )
            conn.execute("BEGIN IMMEDIATE")
        if args.command in ("list", "checks"):
            rows = conn.execute(
                "SELECT slot, rev, updated, body FROM progress WHERE thread=? ORDER BY updated DESC",
                (thread,),
            )
            result = []
            for slot, rev, updated, body in rows:
                data = json.loads(body)
                if args.command == "checks":
                    if data["status"] in OPEN and data.get("checks"):
                        result.append(
                            dict(
                                slot=slot,
                                rev=rev,
                                status=data["status"],
                                checks=data["checks"],
                            )
                        )
                elif args.all or data["status"] in OPEN:
                    result.append(
                        dict(
                            slot=slot,
                            rev=rev,
                            updated=updated,
                            status=data["status"],
                            goal=data["goal"],
                        )
                    )
            return result
        row = conn.execute(
            "SELECT rev, updated, body FROM progress WHERE thread=? AND slot=?",
            (thread, args.slot),
        ).fetchone()
        rev, updated, body = row or (0, None, "{}")
        previous = json.loads(body)
        if not saving:
            return {
                "slot": args.slot,
                "rev": rev,
                **({"updated": updated} if row else {}),
                **previous,
            }
        if args.rev != rev:
            raise ValueError(
                f"Revision conflict (current {rev}). Read again before merging"
            )
        body = merge(previous, patch, args.amend)
        updated = datetime.now(timezone.utc).isoformat(timespec="seconds")
        conn.execute(
            "INSERT OR REPLACE INTO progress VALUES (?, ?, ?, ?, ?)",
            (thread, args.slot, rev + 1, updated, body),
        )
        return {"slot": args.slot, "rev": rev + 1, "status": json.loads(body)["status"]}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("list").add_argument("--all", action="store_true")
    commands.add_parser(
        "checks", help="Show outstanding required PC checks in this conversation"
    )
    commands.add_parser("read").add_argument("slot")
    save = commands.add_parser(
        "save", help="Merge JSON from stdin at the observed revision"
    )
    save.add_argument("slot")
    save.add_argument("--rev", type=int, required=True)
    save.add_argument(
        "--amend", action="store_true", help="Apply the player's changed requirements"
    )
    args = parser.parse_args()
    os.umask(0o077)
    try:
        print(json.dumps(run(args), ensure_ascii=False))
    except (OSError, ValueError, sqlite3.Error) as error:
        parser.exit(1, f"checkpoint: {error}\n")


if __name__ == "__main__":
    main()
