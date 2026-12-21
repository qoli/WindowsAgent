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
    finish = request.get("confirmation") == "FINISH_SOCKETABLE_SPLIT"
    fields(request, ("capture",) + keys + (("splitInvocationId",) if finish else ()))
    capture, item = request["capture"], request["item"]
    fields(item, ("section", "row", "column", "name", "fingerprint", "stackSize", "stackLimit"))
    require(
        request["confirmation"] in ("WITHDRAW_SOCKETABLE_STACK", "OPEN_SOCKETABLE_SPLIT", "FINISH_SOCKETABLE_SPLIT")
        and request["modifier"] in ("CTRL", "WIN_AS_CTRL")
        and number(request["tabCount"], 1, 24) and number(request["tabIndex"], 1, request["tabCount"])
        and number(item["section"], 1, 5) and number(item["row"], 1, 8)
        and number(item["column"], 1, 9) and 1 <= len(item["name"]) <= 80
        and number(item["stackLimit"], 1, 9999999) and number(item["stackSize"], 1, item["stackLimit"])
        and re.fullmatch("[0-9a-f]{64}", item["fingerprint"])
        and capture["id"] and capture["profile"] == "native-png", "SOCKETABLE_PLAN",
    )
    _, inputs, rule, created = bind_capture(ACTION, {k: request[k] for k in keys}, capture)
    token = capture["id"]
    if finish:
        ref = request["splitInvocationId"]
        prior = stream.result(ACTION, ref)
        opened = prior["output"]
        require(
            prior["state"] == "COMPLETED" and opened["result"] == "SPLIT_REQUESTED"
            and opened["processId"] == inputs["expectedProcessId"]
            and all(opened[k] == inputs[k] for k in ("tabIndex","tabCount","modifier","item")),
            "SOCKETABLE_SPLIT_RECEIPT", ref,
        )
        inputs["opened"] = opened
        token = "split:" + ref
    check_catalog(ACTION, rule, created)
    root = state_root() / "socketable-reservations"
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    require(not root.is_symlink(), "SOCKETABLE_DIRECTORY")
    marker = root / hashlib.sha256(token.encode()).hexdigest()
    try:
        with marker.open("xb") as reservation:
            os.fsync(reservation.fileno())
    except FileExistsError:
        raise StateError("SOCKETABLE_ALREADY_RESERVED") from None
    report = stream.invoke(ACTION, inputs, reviewed_rule=rule)
    out = report["output"]
    require(
        out["processId"] == inputs["expectedProcessId"]
        and all(out[k] == request[k] for k in keys if k != "confirmation")
        and (out["result"] == "SPLIT_REQUESTED" if request["confirmation"] == "OPEN_SOCKETABLE_SPLIT"
             else out["result"] == ("SPLIT_VERIFIED" if finish else "VERIFIED") and number(out["inventoryRow"], 1, 5) and number(out["inventoryColumn"], 1, 12)),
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
