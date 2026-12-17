"""Bind one merchant quote or sale to verified shop and backpack evidence."""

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
AUDIT = "poe2/backpack-audit"
TRADE = "poe2/vendor-trade"
ITEM = ("inventoryRow", "inventoryColumn", "width", "height", "fingerprint")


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
    require(mode in ("PREVIEW", "APPLY", "DIRECT"), "VENDOR_MODE")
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
        fields(args, ["openInvocationId", "auditInvocationId", "item"] + (["confirmation"] if mode == "DIRECT" else []))
        if mode == "DIRECT":
            require(args["confirmation"] == "SELL_ONE_FOR_GOLD", "VENDOR_APPROVAL")
        source = args
    opening = source["openInvocationId"]
    shop, _ = receipt(TRADE, opening, capture, now, 600)
    require(shop["mode"] == "OPEN" and shop["state"] == "SHOP", "VENDOR_HANDOFF")
    audit_id = source["auditInvocationId"]
    audit, _ = receipt(AUDIT, audit_id, capture, now, 600)
    require(utc(shop["verifiedAt"]) < utc(audit["verifiedAt"]), "VENDOR_AUDIT_ORDER")
    item = source["item"]
    fields(item, list(ITEM))
    matches = [
        v
        for v in audit["items"]
        if v["inventoryRow"] == item["inventoryRow"]
        and v["inventoryColumn"] == item["inventoryColumn"]
    ]
    require(
        len(matches) == 1 and all(matches[0][key] == item[key] for key in ITEM),
        "VENDOR_AUDIT_MISMATCH",
    )
    require(
        audit["modifier"] in ("CTRL", "WIN_AS_CTRL")
        and number(item["inventoryRow"], 1, 5)
        and number(item["inventoryColumn"], 1, 12)
        and number(item["width"], 1, 2)
        and number(item["height"], 1, 4)
        and item["inventoryRow"] + item["height"] <= 6
        and item["inventoryColumn"] + item["width"] <= 13
        and isinstance(item["fingerprint"], str)
        and len(item["fingerprint"]) == 64
        and all(c in "0123456789abcdef" for c in item["fingerprint"]),
        "VENDOR_SELECTION",
    )
    inputs = dict(
        mode=mode,
        openInvocationId=opening,
        item=item,
        modifier=audit["modifier"],
        auditInvocationId=audit_id,
    )
    if mode == "APPLY":
        require(
            audit["modifier"] == plan["modifier"]
            and utc(audit["verifiedAt"]) < utc(plan["verifiedAt"]),
            "VENDOR_BINDING",
        )
        inputs.update(
            previewInvocationId=ref,
            reviewedAt=plan["verifiedAt"],
            expectedPrice=plan["price"],
            expectedGold=plan["goldBefore"],
            confirmation=args["confirmation"],
        )
    if mode == "DIRECT":
        inputs["confirmation"] = args["confirmation"]
    return inputs, version


def run(request, *, on_event=None):
    inputs, version = prepare(request, datetime.now(timezone.utc))
    _, inputs, rule, created = bind_capture(SALE, inputs, request["capture"])
    check_catalog(SALE, rule, created)
    report = stream.invoke(
        SALE, inputs, expected_version=version, reviewed_rule=rule, on_event=on_event
    )
    out = report["output"]
    direct = inputs["mode"] == "DIRECT"
    apply = inputs["mode"] == "APPLY"
    require(
        out["result"] == ("SOLD" if apply or direct else "QUOTED")
        and out["processId"] == inputs["expectedProcessId"]
        and all(
            out[k] == inputs[k]
            for k in (
                "mode",
                "modifier",
                "item",
                "openInvocationId",
                "auditInvocationId",
            )
        )
        and (direct or out["goldAfter"] - out["goldBefore"] == (out["price"] if apply else 0))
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
