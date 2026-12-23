"""Bind selected map coordinates to a personal snapshot and a single fresh capture."""

import hashlib
import json
import os
import re
import sys
from http.client import HTTPException
from pathlib import Path

import windowsagent_client as agent
import poe2_stream as stream
from poe2_evidence import StateError, fields, number, read_input, require
from poe2_paths import state_root
from poe2_snapshot import copy_modifier
from poe2_ui import bind_capture, check_catalog

ACTION = "poe2/withdraw-waystones"
KEYS = ("tier", "page", "row", "column", "fingerprint")


def plan(snapshot, maps):
    count = snapshot["tabCount"]
    tabs = [t for t in snapshot["tabs"] if t["layout"] == "WAYSTONES"]
    require(snapshot.get("stashKind", "PERSONAL") == "PERSONAL" and len(tabs) == 1
            and number(count, 1, 24) and number(tabs[0]["index"], 1, count), "WAYSTONE_TAB")
    require(isinstance(maps, list) and 1 <= len(maps) <= 24, "WAYSTONE_MAPS")
    seen = set()
    for item in maps:
        fields(item, KEYS)
        pos = tuple(item[k] for k in KEYS[:-1])
        require(all(number(v, 1, limit) for v, limit in zip(pos, (16, 6, 8, 12)))
                and pos not in seen and re.fullmatch("[0-9a-f]{64}", item["fingerprint"]), "WAYSTONE_PLAN")
        seen.add(pos)
        hits = [x for x in tabs[0]["items"] if tuple(x.get(k) for k in KEYS[:-1]) == pos]
        require(len(hits) == 1 and hits[0]["fingerprint"] == item["fingerprint"]
                and hits[0]["group"] == item["tier"] and hits[0]["itemClass"] == "換界石", "WAYSTONE_SOURCE")
    return dict(tab=tabs[0]["index"], tabCount=count, maps=maps, confirmation="WITHDRAW_WAYSTONES")


def run(request):
    fields(request, ("capture", "snapshot", "maps"))
    capture = request["capture"]
    require(capture["id"] and capture["profile"] == "native-png", "WAYSTONE_CAPTURE")
    path = Path(request["snapshot"]).resolve(strict=True)
    require(path.is_relative_to(state_root().resolve() / "userProfile") and path.name == "stash.json"
            and path.parent.parent.name == "stash_scans", "WAYSTONE_SNAPSHOT")
    with path.open("rb") as src:
        args = plan(read_input(src), request["maps"])
    args["modifier"] = copy_modifier()
    _, inputs, rule, created = bind_capture(ACTION, args, capture)
    check_catalog(ACTION, rule, created)
    root = state_root() / "waystone-reservations"
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    require(not root.is_symlink(), "WAYSTONE_DIRECTORY")
    try:
        with (root / hashlib.sha256(capture["id"].encode()).hexdigest()).open("xb") as marker:
            os.fsync(marker.fileno())
    except FileExistsError:
        raise StateError("WAYSTONE_ALREADY_RESERVED") from None
    report = stream.invoke(ACTION, inputs, reviewed_rule=rule)
    out = report["output"]
    rows = sorted(out["verified"], key=lambda r: r["index"])
    require(out["processId"] == inputs["expectedProcessId"] and out["result"] == "VERIFIED"
            and [r["index"] for r in rows] == list(range(1, len(args["maps"]) + 1))
            and [r["requested"] for r in rows] == args["maps"]
            and len({(r["inventoryRow"], r["inventoryColumn"]) for r in rows}) == len(rows),
            "WAYSTONE_RECEIPT", report["invocationId"])
    return report


if __name__ == "__main__":
    try:
        print(json.dumps(run(read_input(sys.stdin.buffer)), ensure_ascii=False))
    except StateError as error:
        sys.exit(json.dumps(error.detail))
    except (agent.ClientError, HTTPException, OSError, ValueError, KeyError, TypeError) as error:
        sys.exit(f"Waystone withdrawal stopped. Inspect both panels. Do not replay. {error}")
