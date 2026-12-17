"""Bind one merchant quote or sale to durable withdrawal and shop evidence."""

from datetime import datetime, timezone
from http.client import HTTPException
import json
import sys

import windowsagent_client as agent
import poe2_stream as stream
from poe2_evidence import StateError, age, fields, number, read_input, require, utc
from poe2_rule import generation
from poe2_ui import bind_capture, check_catalog

SALE = "poe2/vendor-sale"
TRADE = "poe2/vendor-trade"
WITHDRAW = "poe2/stash-cleanup"
ITEM = ("inventoryRow", "inventoryColumn", "width", "height", "fingerprint", "decision")


def receipt(action, ref, capture, now, limit):
    report = stream.result(action, ref)
    require(report["state"] == "COMPLETED", "VENDOR_INCOMPLETE", ref)
    data = report["output"]
    when = utc(data["verifiedAt"])
    require(
        generation(report["ruleVersion"]) == generation(capture["rule"])
        and data["processId"] == capture["foreground"]["process_id"]
        and data["source"] == "resident-wgc"
        and age(when, when, now, limit) == "recent",
        "VENDOR_STALE_RECEIPT",
        ref,
    )
    return data, report["ruleVersion"]


def prepare(request, now):
    fields(request, ["capture", "mode", "inputs"])
    capture, mode, args = request["capture"], request["mode"], request["inputs"]
    require(mode in ("PREVIEW", "APPLY"), "VENDOR_MODE")
    version = None
    if mode == "APPLY":
        fields(args, ["previewInvocationId", "confirmation", "fingerprint", "price"])
        ref = args["previewInvocationId"]
        plan, version = receipt(SALE, ref, capture, now, 120)
        require(
            plan["mode"] == "PREVIEW"
            and plan["result"] == "QUOTED"
            and plan["goldBefore"] == plan["goldAfter"]
            and args["confirmation"] == "SELL_ONE_FOR_GOLD"
            and args["fingerprint"] == plan["item"]["fingerprint"]
            and number(args["price"])
            and args["price"] == plan["price"],
            "VENDOR_APPROVAL",
            ref,
        )
        source = plan
    else:
        fields(
            args,
            [
                "withdrawInvocationId",
                "openInvocationId",
                "inventoryRow",
                "inventoryColumn",
            ],
        )
        source = args
    withdrawal, opening = source["withdrawInvocationId"], source["openInvocationId"]
    bag, _ = receipt(WITHDRAW, withdrawal, capture, now, 600)
    shop, _ = receipt(TRADE, opening, capture, now, 600)
    require(
        bag["mode"] == "WITHDRAW"
        and bag["result"] == "VERIFIED"
        and bag["verified"] == len(bag["items"])
        and shop["mode"] == "OPEN"
        and shop["state"] == "SHOP"
        and utc(bag["verifiedAt"]) < utc(shop["verifiedAt"]),
        "VENDOR_HANDOFF",
    )
    pos = args if mode == "PREVIEW" else plan["item"]
    matches = [
        i
        for i in bag["items"]
        if i["inventoryRow"] == pos["inventoryRow"]
        and i["inventoryColumn"] == pos["inventoryColumn"]
    ]
    require(len(matches) == 1 and matches[0]["decision"] == "SELL", "VENDOR_SELECTION")
    item = {k: matches[0][k] for k in ITEM}
    inputs = dict(
        mode=mode,
        withdrawInvocationId=withdrawal,
        openInvocationId=opening,
        item=item,
        modifier=bag["modifier"],
    )
    if mode == "APPLY":
        require(
            plan["item"] == item
            and bag["modifier"] == plan["modifier"]
            and utc(shop["verifiedAt"]) < utc(plan["verifiedAt"]),
            "VENDOR_BINDING",
        )
        inputs.update(
            previewInvocationId=ref,
            reviewedAt=plan["verifiedAt"],
            expectedPrice=plan["price"],
            expectedGold=plan["goldBefore"],
            confirmation=args["confirmation"],
        )
    return inputs, version


def run(request):
    inputs, version = prepare(request, datetime.now(timezone.utc))
    _, inputs, rule, created = bind_capture(SALE, inputs, request["capture"])
    check_catalog(SALE, rule, created)
    report = stream.invoke(SALE, inputs, expected_version=version, reviewed_rule=rule)
    out = report["output"]
    apply = inputs["mode"] == "APPLY"
    require(
        out["result"] == ("SOLD" if apply else "QUOTED")
        and out["processId"] == inputs["expectedProcessId"]
        and all(
            out[k] == inputs[k]
            for k in (
                "mode",
                "modifier",
                "item",
                "withdrawInvocationId",
                "openInvocationId",
            )
        )
        and out["goldAfter"] - out["goldBefore"] == (out["price"] if apply else 0)
        and (
            not apply
            or (out["goldBefore"], out["price"])
            == (inputs["expectedGold"], inputs["expectedPrice"])
        ),
        "VENDOR_RESULT",
        report["invocationId"],
    )
    return report


if __name__ == "__main__":
    try:
        print(json.dumps(run(read_input(sys.stdin.buffer)), ensure_ascii=False))
    except StateError as error:
        sys.exit(json.dumps(error.detail))
    except (
        agent.ClientError,
        HTTPException,
        OSError,
        ValueError,
        KeyError,
        TypeError,
    ) as error:
        sys.exit(f"Vendor operation failed: {error}")
