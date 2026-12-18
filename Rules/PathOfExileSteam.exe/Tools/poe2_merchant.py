"""Bind one exact merchant listing to an audit and a single-use preview."""

from datetime import datetime, timezone
from http.client import HTTPException
import json
import os
import re
import sys

import windowsagent_client as agent
import poe2_stream as stream
from poe2_evidence import StateError, age, fields, number, read_input, require, utc
from poe2_paths import state_root
from poe2_rule import generation
from poe2_ui import bind_capture, check_catalog

ACTION = "poe2/merchant-list"
AUDIT = "poe2/backpack-audit"
PLAN = ("auditInvocationId", "item", "target", "price")
ITEM = ("inventoryRow", "inventoryColumn", "width", "height", "fingerprint")


def receipt(action, ref, capture, now, limit):
    report = stream.result(action, ref)
    require(report["state"] == "COMPLETED", "LIST_INCOMPLETE", ref)
    out = report["output"]
    stamp = utc(out["verifiedAt"])
    require(
        generation(report["ruleVersion"]) == generation(capture["rule"])
        and out["processId"] == capture["foreground"]["process_id"]
        and out["source"] == "resident-wgc"
        and age(stamp, stamp, now, limit) == "recent",
        "LIST_STALE",
        ref,
    )
    return out, report["ruleVersion"]


def editor_history(args, cap, now):
    ref = args["failedInvocationId"]
    require(args["confirmation"] == "CONFIRM_OPEN_EDITOR", "LIST_APPROVAL", ref)
    failed = stream.result(ACTION, ref)
    error = failed.get("error", "")
    expected = ["CHECK", "PICK_PENDING", "PLACE_PENDING"]
    if error.endswith("LIST_EXPIRED_DIGIT_PENDING"):
        expected.append("DIGIT_PENDING")
    elif not error.endswith("LIST_EDITOR_EXPECTED_FOCUSED_GOT_UNKNOWN"):
        raise StateError("LIST_NOT_PRE_KEY", ref)
    require(failed["state"] == "FAILED", "LIST_NOT_PRE_KEY", ref)
    old = failed["ruleVersion"]
    events = []
    stream.read_history(
        ACTION, ref, failed["watch"]["afterCursor"], old, lambda e, _: events.append(e)
    )
    phases = [e["payload"] for e in events if e["type"] == "action.poe2.merchant-list"]
    require(
        events[-1]["type"] == "action.failed"
        and events[-1]["payload"]["error"] == failed["error"]
        and [e["phase"] for e in phases] == expected
        and all(all(e[k] == args[k] for k in PLAN) for e in phases),
        "LIST_EDITOR_HISTORY",
        ref,
    )
    # Historical receipts identify content. Only a fresh current-generation
    # capture and current editor evidence can authorize further input.
    historical = dict(cap, rule=old)
    audit, _ = receipt(AUDIT, args["auditInvocationId"], historical, now, 3600)
    preview, version = receipt(
        ACTION, args["previewInvocationId"], historical, now, 3600
    )
    require(
        version == old
        and preview["mode"] == "PREVIEW"
        and preview["result"] == "PLANNED"
        and all(preview[k] == args[k] for k in PLAN)
        and all(
            e["modifier"] == audit["modifier"] == preview["modifier"] for e in phases
        )
        and utc(audit["verifiedAt"])
        < utc(preview["verifiedAt"])
        < utc(phases[0]["capturedAt"])
        and utc(phases[-1]["capturedAt"]) < utc(cap["created_at"]),
        "LIST_EDITOR_PROVENANCE",
        ref,
    )
    return audit


def prepare(request, now):
    fields(request, ["capture", "mode", "inputs"])
    cap, mode, args = request["capture"], request["mode"], request["inputs"]
    require(mode in ("PREVIEW", "APPLY", "CONFIRM_EDITOR"), "LIST_MODE")
    resume = mode == "CONFIRM_EDITOR"
    apply = mode == "APPLY"
    fields(
        args,
        PLAN
        + (("previewInvocationId", "confirmation") if apply or resume else ())
        + (("failedInvocationId",) if resume else ()),
    )
    item, target, price = args["item"], args["target"], args["price"]
    fields(item, ITEM)
    fields(target, ["row", "column", "tab"])
    fields(price, ["amount", "currency"])
    require(
        price["currency"] == "exalted" and number(price["amount"], 1, 2),
        "LIST_PRICE",
    )
    require(
        number(item["width"], 2, 2)
        and number(item["height"], 2, 3)
        and number(item["inventoryColumn"], 1, 11)
        and number(item["inventoryRow"], 1, 6 - item["height"])
        and isinstance(item["fingerprint"], str)
        and re.fullmatch("[a-f0-9]{64}", item["fingerprint"])
        and target["tab"] == "6"
        and number(target["row"], 1, 13 - item["height"])
        and number(target["column"], 1, 11),
        "LIST_RECTANGLE",
    )
    if resume:
        audit = editor_history(args, cap, now)
    else:
        audit, _ = receipt(AUDIT, args["auditInvocationId"], cap, now, 600)
    matches = [
        entry
        for entry in audit["items"]
        if all(entry[k] == item[k] for k in ("inventoryRow", "inventoryColumn"))
    ]
    require(
        len(matches) == 1
        and all(matches[0][k] == item[k] for k in ITEM)
        and matches[0]["rarity"] == "稀有"
        and audit["modifier"] in ("CTRL", "WIN_AS_CTRL"),
        "LIST_AUDIT_MISMATCH",
    )
    inputs = dict(args, modifier=audit["modifier"], mode=mode)
    version = None
    if resume:
        entry = matches[0]
        after = list(audit["cells"])
        require(
            len(after) == 60 and set(after) <= {"EMPTY", "OCCUPIED"}, "LIST_EDITOR_BAG"
        )
        for y in range(item["height"]):
            for x in range(2):
                idx = (
                    12 * (item["inventoryRow"] - 1 + y)
                    + item["inventoryColumn"]
                    - 1
                    + x
                )
                require(after[idx] == "OCCUPIED", "LIST_EDITOR_BAG")
                after[idx] = "EMPTY"
        inputs.update(
            reviewedAt=cap["created_at"],
            bagAfter=after,
            sourceItem=dict(
                fields=[entry[k] for k in ("itemClass", "rarity", "name")],
                sections=entry["sections"],
                fingerprint=item["fingerprint"],
            ),
        )
    if apply:
        ref = args["previewInvocationId"]
        preview, version = receipt(ACTION, ref, cap, now, 120)
        require(
            args["confirmation"] == "LIST_ONE_FOR_EXALTED"
            and preview["mode"] == "PREVIEW"
            and preview["result"] == "PLANNED"
            and utc(audit["verifiedAt"]) < utc(preview["verifiedAt"])
            and all(inputs[k] == preview[k] for k in PLAN + ("modifier",)),
            "LIST_APPROVAL",
            ref,
        )
        inputs["reviewedAt"] = preview["verifiedAt"]
    return inputs, version


def reserve(ref):
    stream.invocation_path(ref, "LIST")
    root = state_root() / "merchant-reservations"
    root.mkdir(mode=0o700, parents=True, exist_ok=True)
    require(not root.is_symlink(), "LIST_PRIVATE_DIRECTORY")
    try:
        with (root / ref).open("xb") as marker:
            marker.flush()
            os.fsync(marker.fileno())
    except FileExistsError:
        raise StateError("LIST_ALREADY_RESERVED", ref) from None
    fd = os.open(root, os.O_RDONLY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def run(request, *, on_event=None):
    inputs, version = prepare(request, datetime.now(timezone.utc))
    _, inputs, rule, created = bind_capture(ACTION, inputs, request["capture"])
    check_catalog(ACTION, rule, created)
    if inputs["mode"] == "CONFIRM_EDITOR":
        reserve(inputs["failedInvocationId"])
    elif version is not None:
        reserve(inputs["previewInvocationId"])
    report = stream.invoke(
        ACTION, inputs, expected_version=version, reviewed_rule=rule, on_event=on_event
    )
    out = report["output"]
    require(
        out["processId"] == inputs["expectedProcessId"]
        and out["result"] == ("PLANNED" if inputs["mode"] == "PREVIEW" else "LISTED")
        and all(out[k] == inputs[k] for k in PLAN + ("modifier", "mode")),
        "LIST_RESULT",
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
        sys.exit(f"Merchant listing stopped. Do not replay. {error}")
