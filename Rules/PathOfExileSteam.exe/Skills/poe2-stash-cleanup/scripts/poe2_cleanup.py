"""Review one stash page. Only a confirmed subset can be moved to the backpack."""

import hashlib
import json
import re
import sys
import tempfile
from datetime import datetime, timezone
from http.client import HTTPException
from pathlib import Path

import windowsagent_client as agent
import poe2_stream as stream
from poe2_cleanup_policy import POLICY, RESTRICTED, classify, spare_charms
from poe2_evidence import StateError, age, fields, number, read_input, require, utc

ACTION = "poe2/stash-cleanup"
CONFIRMATION = "WITHDRAW_TO_BACKPACK_ONLY"
MAX_REVIEW_AGE = 600
LAYOUTS = {"NORMAL": 12, "QUAD": 24}
DIGEST = re.compile(r"[0-9a-f]{64}")


def fingerprint(item):
    groups = [[item[k] for k in ("itemClass", "rarity", "name")], *item["sections"]]
    canonical = "\n".join("\0".join(group) for group in groups).encode()
    require(len(canonical) <= 4096, "CLEANUP_FIELD_SIZE")
    return hashlib.sha256(canonical).hexdigest()


def validate_item(item):
    fields(
        item,
        [
            "row",
            "column",
            "width",
            "height",
            "itemClass",
            "rarity",
            "name",
            "fingerprint",
            "sections",
            "restriction",
        ],
    )
    groups = item["sections"]
    require(
        isinstance(groups, list)
        and 2 <= len(groups) <= 16
        and all(isinstance(group, list) for group in groups)
        and sum(map(len, groups)) <= 48
        and all(
            isinstance(item[k], str) and 1 <= len(item[k]) <= 80
            for k in ("itemClass", "rarity", "name")
        )
        and all(
            isinstance(v, str)
            and 1 <= len(v) <= 128
            and not re.search(r"[\x00-\x1f\x7f]", v)
            for v in [
                item["itemClass"],
                item["rarity"],
                item["name"],
                *(v for g in groups for v in g),
            ]
        )
        and item["restriction"] in {"NONE", *RESTRICTED}
        and fingerprint(item) == item["fingerprint"],
        "CLEANUP_CONTENT_MISMATCH",
    )


def claim(used, item, rows, columns, *, bag=False):
    r = item["inventoryRow" if bag else "row"]
    c = item["inventoryColumn" if bag else "column"]
    w, h = item["width"], item["height"]
    require(
        number(w, 1, 2)
        and number(h, 1, 4)
        and number(r, 1, rows - h + 1)
        and number(c, 1, columns - w + 1),
        "CLEANUP_BOUNDS",
    )
    cells = {(i, j) for i in range(r, r + h) for j in range(c, c + w)}
    require(used.isdisjoint(cells), "CLEANUP_OVERLAP")
    used.update(cells)


def identity(report, mode, ref):
    stream.invocation_path(ref, "CLEANUP")
    require(
        report["state"] == "COMPLETED"
        and report["invocationId"] == ref
        and report["ruleId"] == stream.RULE
        and report["actionId"] == ACTION
        and report["runtime"] == stream.RUNTIME
        and all(
            DIGEST.fullmatch(report["ruleVersion"][k])
            for k in ("generation", "packageSha256")
        ),
        "CLEANUP_REPORT",
        ref,
    )
    data = report["output"]
    require(
        data["mode"] == mode
        and data["schemaVersion"] == 1
        and data["source"] == "resident-wgc"
        and number(data["processId"])
        and data["modifier"] in ("CTRL", "WIN_AS_CTRL")
        and data["layout"] in LAYOUTS
        and number(data["tabCount"], 1, 24)
        and number(data["tabIndex"], 1, data["tabCount"])
        and isinstance(data["items"], list),
        "CLEANUP_SOURCE",
        ref,
    )
    utc(data["verifiedAt"])
    return data


def review(report, ref):
    data = identity(report, "REVIEW", ref)
    n, used = LAYOUTS[data["layout"]], set()
    groups = {name: [] for name in ("KEEP", "SELL", "SALVAGE")}
    for item in data["items"]:
        validate_item(item)
        claim(used, item, n, n)
    spares = spare_charms(data["items"]) if data["result"] == "COMPLETE" else set()
    for item in data["items"]:
        advice = classify(item, spares=spares)
        key = f"R{item['row']}C{item['column']}"
        groups[advice["decision"]].append({"id": key, **item, **advice})
    unresolved = data["unresolved"]
    require(
        isinstance(unresolved, list)
        and data["result"] == ("PARTIAL" if unresolved else "COMPLETE"),
        "CLEANUP_COVERAGE",
        ref,
    )
    for gap in unresolved:
        fields(gap, ["row", "column", "reason"])
        require(gap["reason"] in ("FOOTPRINT", "NO_UPDATE"), "CLEANUP_GAP", ref)
        claim(used, dict(gap, width=1, height=1), n, n)
    plan = {
        "policy": POLICY,
        "reviewInvocationId": ref,
        "ruleVersion": report["ruleVersion"],
        **{
            k: data[k]
            for k in (
                "processId",
                "tabIndex",
                "tabCount",
                "layout",
                "modifier",
                "verifiedAt",
                "result",
            )
        },
        "unresolved": unresolved,
        "groups": groups,
        "counts": {k: len(items) for k, items in groups.items()},
    }
    digest = hashlib.sha256(
        json.dumps(
            plan, ensure_ascii=False, sort_keys=True, separators=(",", ":")
        ).encode()
    ).hexdigest()
    return {**plan, "reviewDigest": digest}


def prepare(request, *, fetch=stream.result, now=None):
    fields(
        request, ["mode", "reviewInvocationId", "reviewDigest", "confirmation", "items"]
    )
    require(
        request["mode"] == "WITHDRAW"
        and request["confirmation"] == CONFIRMATION
        and isinstance(request["reviewDigest"], str)
        and DIGEST.fullmatch(request["reviewDigest"])
        and isinstance(request["items"], list)
        and 1 <= len(request["items"]) <= 8,
        "CLEANUP_APPROVAL_REQUIRED",
    )
    seen = set()
    for entry in request["items"]:
        fields(entry, ["id", "decision"])
        key = entry["id"]
        require(
            isinstance(key, str)
            and re.fullmatch(r"R[1-9][0-9]?C[1-9][0-9]?", key)
            and key not in seen
            and entry["decision"] in ("SELL", "SALVAGE"),
            "CLEANUP_SELECTION",
        )
        seen.add(key)
    ref = request["reviewInvocationId"]
    stream.invocation_path(ref, "CLEANUP")
    # Re-fetch the invocation. Never trust local paths, edited plans or supplied item fields.
    plan = review(fetch(ACTION, ref), ref)
    require(
        plan["result"] == "COMPLETE"
        and plan["reviewDigest"] == request["reviewDigest"],
        "CLEANUP_REVIEW_MISMATCH",
        ref,
    )
    when = utc(plan["verifiedAt"])
    require(
        age(when, when, now or datetime.now(timezone.utc), MAX_REVIEW_AGE) == "recent",
        "CLEANUP_REVIEW_EXPIRED",
        ref,
    )
    eligible = {v["id"]: v for k in ("SELL", "SALVAGE") for v in plan["groups"][k]}
    items = []
    for entry in request["items"]:
        row = eligible.get(entry["id"])
        require(
            row
            and row["decision"] == entry["decision"]
            and row["restriction"] == "NONE",
            "CLEANUP_NOT_APPROVED",
            ref,
        )
        items.append(
            {
                k: row[k]
                for k in ("row", "column", "width", "height", "fingerprint", "decision")
            }
        )
    return {
        "mode": "WITHDRAW",
        "confirmation": CONFIRMATION,
        "reviewInvocationId": ref,
        "reviewedAt": plan["verifiedAt"],
        "expectedProcessId": plan["processId"],
        "items": items,
        **{k: plan[k] for k in ("layout", "tabIndex", "tabCount", "modifier")},
    }, plan["ruleVersion"]


def confirm_result(report, inputs, version):
    ref = report["invocationId"]
    data = identity(report, "WITHDRAW", ref)
    require(
        report["ruleVersion"] == version
        and ref != inputs["reviewInvocationId"]
        and data["result"] == "VERIFIED"
        and data["processId"] == inputs["expectedProcessId"]
        and all(
            data[k] == inputs[k]
            for k in (
                "layout",
                "tabIndex",
                "tabCount",
                "modifier",
                "reviewInvocationId",
            )
        )
        and utc(data["verifiedAt"]) > utc(inputs["reviewedAt"])
        and number(data["verified"], 1, 8)
        and data["verified"] == len(data["items"]) == len(inputs["items"]),
        "CLEANUP_NOT_VERIFIED",
        ref,
    )
    used = set()
    for moved, approved in zip(data["items"], inputs["items"]):
        require(
            all(moved[k] == v for k, v in approved.items()), "CLEANUP_WRONG_ITEM", ref
        )
        claim(used, moved, 5, 12, bag=True)
    return {**data, "invocationId": ref, "ruleVersion": version}


def cleanup(request, *, run=stream.invoke, fetch=stream.result, now=None):
    require(isinstance(request, dict), "CLEANUP_REQUEST")
    if request.get("mode") == "REVIEW":
        fields(request, ["mode", "layout", "modifier", "expectedProcessId", "tabIndex"])
        require(
            request["layout"] in LAYOUTS
            and request["modifier"] in ("CTRL", "WIN_AS_CTRL")
            and number(request["expectedProcessId"])
            and number(request["tabIndex"], 1, 24),
            "CLEANUP_REQUEST",
        )
        report = run(ACTION, request)
        ref = report["invocationId"]
        plan = review(report, ref)
        require(
            plan["processId"] == request["expectedProcessId"]
            and all(plan[k] == request[k] for k in ("layout", "tabIndex", "modifier")),
            "CLEANUP_WRONG_PAGE",
            ref,
        )
        return plan
    inputs, version = prepare(request, fetch=fetch, now=now)
    return confirm_result(
        run(ACTION, inputs, expected_version=version), inputs, version
    )


def review_html(plan, *, example=False):
    """Render data without evaluating item names, notes or other game text."""
    view = {**plan, "example": example}
    encoded = json.dumps(view, ensure_ascii=False, separators=(",", ":"))
    encoded = (
        encoded.replace("&", "\\u0026").replace("<", "\\u003c").replace(">", "\\u003e")
    )
    template = (
        Path(__file__).resolve().parents[1] / "assets" / "cleanup_report.html"
    ).read_text(encoding="utf-8")
    return template.replace("__REVIEW_DATA__", encoded)


def publish(plan):
    if "groups" not in plan:
        return plan
    folder = Path(tempfile.mkdtemp(prefix="poe2-cleanup-"))
    path = folder / "review.json"
    path.write_text(
        json.dumps(plan, indent=2, ensure_ascii=False) + "\n", encoding="utf-8"
    )
    page = folder / "review.html"
    page.write_text(review_html(plan), encoding="utf-8")
    return {**plan, "json_path": str(path), "html_path": str(page)}


if __name__ == "__main__":
    try:
        print(
            json.dumps(
                publish(cleanup(read_input(sys.stdin.buffer))), ensure_ascii=False
            )
        )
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
        sys.exit(f"Cleanup handoff failed: {error}")
