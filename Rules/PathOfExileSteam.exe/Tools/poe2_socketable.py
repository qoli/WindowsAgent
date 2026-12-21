"""Bind one irreversible stack transfer to a single live capture."""

import hashlib
from http.client import HTTPException
import json
import os
import re
import sys

import windowsagent_client as agent
import poe2_stream as stream
from poe2_evidence import StateError, fields, number, read_input, require
from poe2_paths import state_root
from poe2_ui import bind_capture, check_catalog

ACTION = "poe2/withdraw-socketable"


def run(request):
    keys = ("tabIndex", "tabCount", "item", "modifier", "confirmation")
    fields(request, ("capture",) + keys)
    capture, item = request["capture"], request["item"]
    fields(item, ("section", "row", "column", "name", "fingerprint", "stackSize", "stackLimit"))
    require(
        request["confirmation"] == "WITHDRAW_SOCKETABLE_STACK"
        and request["modifier"] in ("CTRL", "WIN_AS_CTRL")
        and number(request["tabCount"], 1, 24) and number(request["tabIndex"], 1, request["tabCount"])
        and number(item["section"], 1, 5) and number(item["row"], 1, 8)
        and number(item["column"], 1, 9) and 1 <= len(item["name"]) <= 80
        and number(item["stackLimit"], 1, 9999999) and number(item["stackSize"], 1, item["stackLimit"])
        and re.fullmatch("[0-9a-f]{64}", item["fingerprint"])
        and capture["id"] and capture["profile"] == "native-png", "SOCKETABLE_PLAN",
    )
    _, inputs, rule, created = bind_capture(ACTION, {k: request[k] for k in keys}, capture)
    check_catalog(ACTION, rule, created)
    root = state_root() / "socketable-reservations"
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    require(not root.is_symlink(), "SOCKETABLE_DIRECTORY")
    marker = root / hashlib.sha256(capture["id"].encode()).hexdigest()
    try:
        with marker.open("xb") as reservation:
            os.fsync(reservation.fileno())
    except FileExistsError:
        raise StateError("SOCKETABLE_ALREADY_RESERVED") from None
    report = stream.invoke(ACTION, inputs, reviewed_rule=rule)
    out = report["output"]
    require(
        out["result"] == "VERIFIED" and out["processId"] == inputs["expectedProcessId"]
        and all(out[k] == request[k] for k in keys if k != "confirmation")
        and number(out["inventoryRow"], 1, 5) and number(out["inventoryColumn"], 1, 12),
        "SOCKETABLE_RECEIPT", report["invocationId"],
    )
    return report


if __name__ == "__main__":
    try:
        print(json.dumps(run(read_input(sys.stdin.buffer)), ensure_ascii=False))
    except StateError as error:
        sys.exit(json.dumps(error.detail))
    except (agent.ClientError, HTTPException, OSError, ValueError, KeyError, TypeError) as error:
        sys.exit(f"Socketable withdrawal stopped. Inspect both panels. Do not replay. {error}")
