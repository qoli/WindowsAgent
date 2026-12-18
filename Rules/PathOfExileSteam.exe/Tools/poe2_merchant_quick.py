"""One authorized Ange placement gesture. Never infer a listing or retry."""

import hashlib
from http.client import HTTPException
import json
import re
import sys

import windowsagent_client as agent
import poe2_stream as stream
from poe2_evidence import StateError, fields, number, read_input, require
from poe2_merchant import ITEM, reserve
from poe2_ui import bind_capture, check_catalog

ACTION = "poe2/merchant-quick-place"


def run(request):
    fields(request, ["capture", "item", "confirmation", "modifier"])
    capture, item = request["capture"], request["item"]
    fields(item, ITEM)
    require(
        request["confirmation"] == "QUICK_PLACE_ONCE"
        and request["modifier"] in ("CTRL", "WIN_AS_CTRL")
        and number(item["width"], 1, 2) and number(item["height"], 1, 4)
        and number(item["inventoryColumn"], 1, 13 - item["width"])
        and number(item["inventoryRow"], 1, 6 - item["height"])
        and isinstance(item["fingerprint"], str)
        and re.fullmatch("[0-9a-f]{64}", item["fingerprint"]),
        "QUICK_PLAN",
    )
    args = {k: request[k] for k in ("item", "confirmation", "modifier")}
    _, inputs, rule, created = bind_capture(ACTION, args, capture)
    check_catalog(ACTION, rule, created)
    require(isinstance(capture["id"], str) and capture["id"], "QUICK_CAPTURE")
    reserve("act_quick_" + hashlib.sha256(capture["id"].encode()).hexdigest())
    report = stream.invoke(ACTION, inputs, reviewed_rule=rule)
    out = report["output"]
    require(
        out["result"] == "INPUT_RELEASED" and out["placement"] == "UNVERIFIED"
        and out["processId"] == inputs["expectedProcessId"]
        and out["item"] == item and out["modifier"] == inputs["modifier"],
        "QUICK_RECEIPT", report["invocationId"],
    )
    return report


if __name__ == "__main__":
    try:
        print(json.dumps(run(read_input(sys.stdin.buffer)), ensure_ascii=False))
    except StateError as error:
        sys.exit(json.dumps(error.detail))
    except (agent.ClientError, HTTPException, OSError, ValueError, KeyError, TypeError) as error:
        sys.exit(f"Quick placement stopped. Inspect the screen. Do not replay. {error}")
