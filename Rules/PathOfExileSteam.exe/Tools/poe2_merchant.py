"""Bind an exact listing to an audit and consume one approval before input."""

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
    item_error = error in ("LIST_OCR_ITEM", "fail: LIST_OCR_ITEM")
    if error.endswith("LIST_EXPIRED_DIGIT_PENDING"):
        expected.append("DIGIT_PENDING")
    elif not item_error and not error.endswith("LIST_EDITOR_EXPECTED_FOCUSED_GOT_UNKNOWN"):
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
    if item_error:
        # The same text check runs again after typing. Only the first
        # editor observation after placement can authorize this handoff.
        evidence = [
            e for e in events
            if e["type"] in ("action.poe2.merchant-list", "action.poe2.merchant-ocr")
        ]
        require(
            len(evidence) == 4
            and evidence[-1]["type"] == "action.poe2.merchant-ocr"
            and evidence[-1]["payload"]["region"] == "EDITOR"
            and utc(phases[-1]["capturedAt"])
            < utc(evidence[-1]["payload"]["capturedAt"])
            < utc(cap["created_at"]),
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


def sale_history(args, kind, before):
    ref = args[kind]
    sell = "poe2/merchant-sell"
    action = stream.SEQUENCE if kind == "failedSequenceId" else sell
    failed = stream.result(action, ref)
    old = failed["ruleVersion"]
    # Historical evidence binds only the delivery. The audit and POST
    # independently bind the current generation through receipt/bind_capture.
    historical = generation(old)
    require(failed["state"] == "FAILED", "LIST_RECOVERY_VERSION", ref)
    events = []
    stream.read_history(action, ref, failed["watch"]["afterCursor"], old,
                        lambda event, _: events.append(event))
    require(events and events[0]["type"] == "action.started"
            and events[0]["payload"]["ruleVersion"] == old
            and events[0]["payload"]["actionId"] == action
            and events[-1]["type"] == "action.failed"
            and events[-1]["payload"]["error"] == failed["error"]
            and utc(events[-1]["observedAt"]) < before,
            "LIST_RECOVERY_TERMINAL", ref)
    body = events[1:-1]
    if action == stream.SEQUENCE:
        starts = [i for i, e in enumerate(body) if e["type"] == "action.sequence.step.started"]
        require(starts, "LIST_RECOVERY_STEP", ref)
        step = body[starts[-1]]["payload"]
        body = body[starts[-1]+1:]
        require(step["actionId"] == sell and step["step"] == len(starts)
                and generation(step["ruleVersion"]) == historical
                and all(e["type"] == "action.sequence.child.event"
                        and all(e["payload"][k] == step[k] for k in ("step", "actionId", "childExecutionId"))
                        for e in body), "LIST_RECOVERY_STEP", ref)
        body = [e["payload"] for e in body]
    phases = [e["payload"] for e in body if e["type"] == "action.poe2.merchant-sell"]
    return body, phases, historical, events[-1], failed


def withdrawn(args, audit, kind):
    """Recover only a verified delivery interrupted on the route to the shop."""
    ref = args[kind]
    body, phases, historical, terminal, _ = sale_history(args, kind, utc(audit["verifiedAt"]))
    require([p["phase"] for p in phases] == ["STASH", "WITHDRAW_PENDING", "WITHDRAWN", "STASH_CLOSED"]
            and all(p["price"] == args["price"] for p in phases)
            and all(e["payload"].get("actionId") != ACTION for e in body)
            and body[-1]["type"] == "action.child.failed"
            and body[-1]["payload"]["actionId"] == "poe2/merchant-route",
            "LIST_RECOVERY_PHASE", ref)
    return delivery(args, audit, ref, body, phases, historical, terminal)


def delivery(args, audit, ref, body, phases, historical, terminal):
    moves = [e for e in body if e["type"] in ("action.child.started", "action.child.completed")
             and e["payload"]["actionId"] == "poe2/stash-withdraw"]
    require([e["type"] for e in moves] == ["action.child.started", "action.child.completed"]
            and generation(moves[0]["payload"]["ruleVersion"]) == historical
            and moves[0]["payload"]["childExecutionId"] == moves[1]["payload"]["childExecutionId"],
            "LIST_RECOVERY_WITHDRAW", ref)
    move = moves[1]["payload"]["output"]
    item = args["item"]
    require(move.get("schemaVersion") == 1 and move["result"] == "VERIFIED" and move["verified"] == 1 and move["mode"] == "WITHDRAW"
            and move["source"] == audit["source"] and move["processId"] == audit["processId"]
            and move["modifier"] == audit["modifier"] and len(move["items"]) == 1
            and all(move["items"][0][k] == item[k] for k in ITEM)
            and utc(phases[1]["capturedAt"]) <= utc(move["verifiedAt"]) == utc(phases[2]["capturedAt"])
            <= utc(phases[3]["capturedAt"]) <= utc(terminal["observedAt"]),
            "LIST_RECOVERY_DELIVERY", ref)
    base = move.get("bagBaseline")
    require(isinstance(base, list) and len(base) == 60 and all(v in ("EMPTY", "OCCUPIED") for v in base),
            "LIST_RECOVERY_BASELINE", ref)
    expected = list(base)
    for y in range(item["height"]):
        for x in range(item["width"]):
            i = (item["inventoryRow"]-1+y)*12 + item["inventoryColumn"]-1+x
            require(expected[i] == "EMPTY", "LIST_RECOVERY_OVERLAP", ref)
            expected[i] = "OCCUPIED"
    require(audit["occupancy"] == expected, "LIST_RECOVERY_GRID", ref)
    return base


def failed_quick(ref):
    report = stream.result(ACTION, ref)
    old = report["ruleVersion"]
    generation(old)
    require(report["state"] == "FAILED", "LIST_NOT_FAILED", ref)
    events = []
    stream.read_history(ACTION, ref, report["watch"]["afterCursor"], old,
                        lambda event, _: events.append(event))
    require(events and events[0]["type"] == "action.started"
            and events[0]["payload"]["ruleVersion"] == old
            and events[0]["payload"]["actionId"] == ACTION
            and events[-1]["type"] == "action.failed"
            and events[-1]["payload"]["error"] == report["error"],
            "LIST_EDITOR_HISTORY", ref)
    return old, events[1:-1], utc(events[-1]["observedAt"]), report["error"]


def historical_field(editor, height, ref, amount=None):
    labels = {"崇高石": "exalted", "混沌石": "chaos", "神聖石": "divine"}
    if height == 4:
        require(editor["region"] == "EDITOR_TALL", "LIST_EDITOR_REGION", ref)
        buttons = []
        for box in editor["regions"]:
            if box["text"].strip() != "列出物品":
                continue
            xs = [p["x"] for p in box["points"]]
            ys = [p["y"] for p in box["points"]]
            x, y = int((min(xs)+max(xs))/2), int((min(ys)+max(ys))/2)
            if abs(x-393) <= 20 and abs(y-301) <= 39:
                require(box["recognitionConfidence"] >= .85 and box["detectionConfidence"] >= .65,
                        "LIST_EDITOR_BUTTON", ref)
                buttons.append(y)
        require(len(buttons) == 1 and 263 <= buttons[0] <= 340, "LIST_EDITOR_BUTTON", ref)
        y = buttons[0]
    else:
        require(editor["region"] == "EDITOR", "LIST_EDITOR_REGION", ref)
        y = (311, 317, 341)[height-1]
    hits, numbers = [], []
    for box in editor["regions"]:
        xs = [p["x"] for p in box["points"]]
        ys = [p["y"] for p in box["points"]]
        x = int((min(xs)+max(xs))/2)
        if abs(int((min(ys)+max(ys))/2)-y) <= 12:
            if abs(x-126) <= 26:
                hits.append(box)
            if 6 <= x <= 54:
                numbers.append(box)
    require(len(hits) == 1 and hits[0]["recognitionConfidence"] >= .85
            and hits[0]["detectionConfidence"] >= .65 and hits[0]["text"].strip() in labels,
            "LIST_EDITOR_CURRENCY", ref)
    # A small digit box is corroboration only. Current native glyphs
    # must independently prove the complete unselected amount.
    if amount is not None:
        require(len(numbers) == 1 and numbers[0]["text"].strip() == amount
                and numbers[0]["recognitionConfidence"] >= .9, "LIST_EDITOR_AMOUNT", ref)
    return labels[hits[0]["text"].strip()]


def inline_editor(args, cap, now):
    """Only a terminal sequence step interrupted before its first price key."""
    ref = args["failedSequenceId"]
    body, phases, old, terminal, report = sale_history(args, "failedSequenceId", utc(cap["created_at"]))
    phase_names = ["STASH", "WITHDRAW_PENDING", "WITHDRAWN", "STASH_CLOSED",
                   "SHOP", "AUDITED", "APPLY_PENDING"]
    require([p["phase"] for p in phases] == phase_names
            and all(p["price"] == args["price"] for p in phases)
            and [e["type"] for e in body[-7:]] == [
                "action.poe2.merchant-sell", "action.poe2.merchant-sell", "action.child.started",
                "action.child.event", "action.child.event", "action.child.event", "action.child.failed"],
            "LIST_RECOVERY_PHASE", ref)
    start, check, click, ocr, failure = [e["payload"] for e in body[-5:]]
    require(all(e["actionId"] == ACTION and e["childExecutionId"] == start["childExecutionId"]
                for e in (start, check, click, ocr, failure))
            and sum(e["payload"].get("actionId") == ACTION for e in body) == 5
            and [check["type"], click["type"], ocr["type"]] == [
                "action.poe2.merchant-list", "action.poe2.merchant-list", "action.poe2.merchant-ocr"]
            and failure["error"] in ("fail: LIST_EDITOR_EXPECTED_FOCUSED_GOT_UNKNOWN",
                                     "fail: LIST_EDITOR_CARET_TIMEOUT")
            and report["error"].endswith("child Action " + ACTION + " failed: " + failure["error"]),
            "LIST_NOT_PRE_KEY", ref)
    for e in body:
        if e["type"] == "action.child.started":
            version = e["payload"]["ruleVersion"]
            require(generation(version) == old and re.fullmatch("[a-f0-9]{64}", version.get("packageSha256", "")),
                    "LIST_RECOVERY_VERSION", ref)
    audits = [e for e in body if e["type"] in ("action.child.started", "action.child.completed")
              and e["payload"]["actionId"] == AUDIT]
    require([e["type"] for e in audits] == ["action.child.started", "action.child.completed"]
            and audits[1] is body[-8]
            and audits[0]["payload"]["childExecutionId"] == audits[1]["payload"]["childExecutionId"],
            "LIST_EDITOR_HISTORY", ref)
    audit = audits[1]["payload"]["output"]
    check, click, editor = check["payload"], click["payload"], ocr["payload"]
    plan = dict(quick=True, inlineAuditAt=audit["verifiedAt"], modifier=audit["modifier"],
                item=args["item"], price=args["price"])
    stamp = utc(audit["verifiedAt"])
    require(audit["processId"] == cap["foreground"]["process_id"] and audit["source"] == "resident-wgc"
            and check["phase"] == "CHECK" and click["phase"] == "QUICK_CLICK_PENDING"
            and all(e[k] == v for e in (check, click) for k, v in plan.items())
            and age(stamp, stamp, now, 3600) == "recent"
            and utc(phases[3]["capturedAt"]) < utc(phases[4]["capturedAt"]) < stamp
            == utc(phases[5]["capturedAt"]) == utc(phases[6]["capturedAt"])
            < utc(check["capturedAt"]) < utc(click["capturedAt"])
            < utc(editor["capturedAt"]) <= utc(terminal["observedAt"]),
            "LIST_EDITOR_PROVENANCE", ref)
    baseline = delivery(args, audit, ref, body, phases, old, terminal)
    return audit, historical_field(editor, args["item"]["height"], ref), baseline


def quick_history(args, cap, now):
    ref = args["failedInvocationId"]
    filled = args["confirmation"] == "CONFIRM_FILLED_QUICK_EDITOR"
    old, body, end, error = failed_quick(ref)
    listing, observation = "action.poe2.merchant-list", "action.poe2.merchant-ocr"
    require([e["type"] for e in body[:3]] == [listing, listing, observation],
            "LIST_EDITOR_HISTORY", ref)
    check, click, editor = [e["payload"] for e in body[:3]]
    audit, _ = receipt(AUDIT, args["auditInvocationId"], dict(cap, rule=old), now, 3600)
    plan = dict(quick=True, inlineAuditAt=audit["verifiedAt"], modifier=audit["modifier"],
                item=args["item"], price=args["price"])
    require(check["phase"] == "CHECK" and click["phase"] == "QUICK_CLICK_PENDING"
            and all(e[k] == v for e in (check, click) for k, v in plan.items())
            and utc(audit["verifiedAt"]) < utc(check["capturedAt"]) < utc(click["capturedAt"])
            < utc(editor["capturedAt"]) <= end < utc(cap["created_at"]),
            "LIST_EDITOR_PROVENANCE", ref)
    height = args["item"]["height"]
    original = historical_field(editor, height, ref)
    if not filled or "filledInvocationId" in args:
        require(len(body) == 3 and error in (
            "fail: LIST_EDITOR_EXPECTED_FOCUSED_GOT_UNKNOWN",
            "fail: LIST_EDITOR_CARET_TIMEOUT",
        ), "LIST_NOT_PRE_KEY", ref)
    if not filled:
        return audit, original
    if "filledInvocationId" in args:
        ref = args["filledInvocationId"]
        previous = end
        _, body, end, error = failed_quick(ref)
        require(body and body[0]["type"] == observation
                and previous < utc(body[0]["payload"]["capturedAt"]) < end < utc(cap["created_at"])
                and historical_field(body[0]["payload"], height, ref) == original,
                "LIST_EDITOR_CHAIN", ref)
    else:
        body = body[2:]
    amount = str(args["price"]["amount"])
    require([e["type"] for e in body] == [observation] + [listing, observation] * len(amount)
            and (error == "fail: LIST_OCR_NUMBER" or re.fullmatch(
                r"fail: LIST_(?:EDITOR|NUMBER|BIND_NUMBER)_EXPECTED_[A-Z0-9]+_GOT_UNKNOWN", error)),
            "LIST_EDITOR_NOT_FILLED", ref)
    for i in range(len(amount)):
        before, digit, after = [e["payload"] for e in body[2*i:2*i+3]]
        require(digit["phase"] == "DIGIT_PENDING" and all(digit[k] == v for k, v in plan.items())
                and utc(before["capturedAt"]) < utc(digit["capturedAt"]) < utc(after["capturedAt"]) <= end
                and historical_field(after, height, ref, amount[:i+1]) == original,
                "LIST_EDITOR_DIGITS", ref)
    return audit, original


def prepare(request, now):
    fields(request, ["capture", "mode", "inputs"])
    cap, mode, args = request["capture"], request["mode"], request["inputs"]
    quick = mode == "QUICK"
    require(mode in ("PREVIEW", "APPLY", "CONFIRM_EDITOR", "QUICK"), "LIST_MODE")
    resume = mode == "CONFIRM_EDITOR"
    apply = mode == "APPLY"
    inline = (quick and "failedSequenceId" in args and "auditInvocationId" not in args
              and args.get("confirmation") == "CONFIRM_QUICK_EDITOR")
    continuing = quick and ("failedInvocationId" in args or inline)
    filled = continuing and args.get("confirmation") == "CONFIRM_FILLED_QUICK_EDITOR"
    chain = ("filledInvocationId",) if filled and "filledInvocationId" in args else ()
    recovery = [key for key in ("failedSequenceId", "failedSellId") if key in args]
    require(not recovery or (quick and len(recovery) == 1), "LIST_RECOVERY_MODE")
    fields(
        args,
        ("failedSequenceId", "item", "price", "confirmation") if inline else
        ("auditInvocationId", "item", "price", "confirmation") + tuple(recovery) + chain + (("failedInvocationId",) if continuing else ()) if quick else (
            PLAN
            + (("previewInvocationId", "confirmation") if apply or resume else ())
            + (("failedInvocationId",) if resume else ())
        ),
    )
    item, target, price = args["item"], args.get("target"), args["price"]
    fields(item, ITEM)
    if quick:
        require(filled or args["confirmation"] == ("CONFIRM_QUICK_EDITOR" if continuing else "QUICK_LIST_AT_PRICE"), "LIST_APPROVAL")
    else:
        fields(target, ["row", "column", "tab"])
    fields(price, ["amount", "currency"])
    require(
        price["currency"] in ("exalted", "chaos", "divine") and number(price["amount"], 1, 9999),
        "LIST_PRICE",
    )
    require(
        number(item["width"], 1, 2)
        and number(item["height"], 1, 4)
        and (quick or (item["width"], item["height"]) in ((1, 1), (2, 2), (2, 3)))
        and number(item["inventoryColumn"], 1, 13 - item["width"])
        and number(item["inventoryRow"], 1, 6 - item["height"])
        and isinstance(item["fingerprint"], str)
        and re.fullmatch("[a-f0-9]{64}", item["fingerprint"])
        and (quick or (
            target["tab"] == "6"
            and number(target["row"], 1, 13 - item["height"])
            and number(target["column"], 1, 13 - item["width"])
        )),
        "LIST_RECTANGLE",
    )
    if inline:
        audit, original, baseline = inline_editor(args, cap, now)
    elif continuing:
        audit, original = quick_history(args, cap, now)
    elif resume:
        audit = editor_history(args, cap, now)
    else:
        audit, _ = receipt(AUDIT, args["auditInvocationId"], cap, now, 600)
    require(audit["result"] == "COMPLETE" and audit["unresolved"] == [], "LIST_BAG_NOT_SINGLE")
    if recovery:
        if not inline:
            baseline = withdrawn(args, audit, recovery[0])
        matches = [e for e in audit["items"] if e["fingerprint"] == item["fingerprint"]]
        require(len(matches) == 1, "LIST_RECOVERY_IDENTITY")
        entry = matches[0]
    else:
        require(len(audit["items"]) == 1 and audit.get("soleItem") is True, "LIST_BAG_NOT_SINGLE")
        entry = audit["items"][0]
    require(
        all(entry[k] == item[k] for k in ITEM)
        and audit["modifier"] in ("CTRL", "WIN_AS_CTRL"),
        "LIST_AUDIT_MISMATCH",
    )
    inputs = dict(args, modifier=audit["modifier"], mode=mode)
    if quick:
        require(utc(audit["verifiedAt"]) < utc(cap["created_at"]), "LIST_CAPTURE_BEFORE_AUDIT")
        if recovery:
            del inputs[recovery[0]]
            inputs["bagBaseline"] = baseline
        if continuing:
            if chain:
                inputs["failedInvocationId"] = inputs.pop("filledInvocationId")
            inputs.update(reviewedAt=cap["created_at"], originalCurrency=original,
                          sourceItem=dict(fields=[entry[k] for k in ("itemClass", "rarity", "name")],
                                          sections=entry["sections"], fingerprint=item["fingerprint"]))
            inputs.setdefault("bagBaseline", ["EMPTY"] * 60)
        if inline:
            inputs["failedInvocationId"] = args["failedSequenceId"]
        else:
            del inputs["auditInvocationId"]
        inputs["inlineAuditAt"] = audit["verifiedAt"]
        # Audit and listing share a Rule generation but have distinct packages.
        # Bind via reviewed_rule. Only APPLY reuses a listing preview version.
        return inputs, None
    version = None
    if resume:
        inputs.update(
            reviewedAt=cap["created_at"],
            bagAfter=["EMPTY"] * 60,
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
            (args["confirmation"] == "LIST_ONE_AT_PRICE" or
             (args["confirmation"] == "LIST_ONE_FOR_EXALTED" and price["currency"] == "exalted"))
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
    quick = inputs["mode"] == "QUICK"
    if quick:
        args = request["inputs"]
        if "failedInvocationId" in inputs:
            # The original QUICK already consumed the audit and delivery.
            reserve(inputs["failedInvocationId"])
        else:
            reserve(args["auditInvocationId"])
            if "bagBaseline" in inputs:
                reserve(args.get("failedSequenceId") or args["failedSellId"])
    elif inputs["mode"] == "CONFIRM_EDITOR":
        reserve(inputs["failedInvocationId"])
    elif version is not None:
        reserve(inputs["previewInvocationId"])
    report = stream.invoke(
        ACTION, inputs, expected_version=version, reviewed_rule=rule, on_event=on_event
    )
    out = report["output"]
    if quick:
        require(
            out["source"] == "resident-wgc"
            and out["processId"] == inputs["expectedProcessId"]
            and out["result"] == "SUBMITTED"
            and out.get("bagBaseline") == inputs.get("bagBaseline")
            and all(out[k] == inputs[k] for k in ("mode", "item", "price", "modifier", "inlineAuditAt"))
            and utc(out["verifiedAt"]) > created,
            "LIST_RESULT",
            report["invocationId"],
        )
        return report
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
