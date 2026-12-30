"""Bind item operations to reviewed evidence. Never replay an interrupted transfer."""

from datetime import datetime, timezone
from http.client import HTTPException
import json
import sys

import windowsagent_client as agent
from poe2_evidence import StateError, age, fields, number, read_input, require, utc
from poe2_rule import generation
import poe2_stream as stream
from poe2_ui import bind_capture, check_catalog

GEMS = "poe2/withdraw-gems"
LOCATE = "poe2/locate-gems"
BATCH = "poe2/stash-withdraw-batch"
GEAR = "poe2/stash-withdraw"
CHECK = "poe2/check-item"
BAG = "poe2/backpack-audit"


def from_preview(request, report, now):
    fields(request, ["previewInvocationId", "confirmation", "gems"])
    ref = request["previewInvocationId"]
    require(
        report["invocationId"] == ref
        and report["actionId"] == GEMS
        and report["state"] == "COMPLETED"
        and report["ruleId"] == stream.RULE
        and report["runtime"] == stream.RUNTIME,
        "GEM_PREVIEW_IDENTITY",
        ref,
    )
    plan = report["output"]
    require(
        plan.get("scope") == "PAGED"
        and plan["mode"] == "PREVIEW"
        and plan["result"] == "PLANNED"
        and plan["method"] in ("QUICK", "POSITIONED")
        and plan["initialCount"] == plan["remainingCount"] == sum(plan["groups"])
        and all(number(n, 1, 500) for n in plan["groups"])
        and plan["verified"] == 0
        and plan["source"] == "resident-wgc"
        and request["confirmation"] == "WITHDRAW_GEMS_ONLY",
        "GEM_APPROVAL",
        ref,
    )
    when = utc(plan["verifiedAt"])
    require(age(when, when, now, 600) == "recent", "GEM_PREVIEW_EXPIRED", ref)
    gems = []
    for item in plan["items"]:
        keys = ["kind", "name" if item["kind"] == "CUT_SUPPORT" else "level"]
        if plan["method"] == "POSITIONED":
            keys += ["inventoryRow", "inventoryColumn"]
        gems.append({k: item[k] for k in keys})
    require(
        json.dumps(gems, sort_keys=True) == json.dumps(request["gems"], sort_keys=True),
        "GEM_SELECTION",
        ref,
    )
    return dict(
        mode="APPLY",
        scope="PAGED",
        expectedProcessId=plan["processId"],
        expectedCount=plan["initialCount"],
        gems=gems,
        reviewedAt=plan["verifiedAt"],
        expectedGroups=plan["groups"],
        confirmation=request["confirmation"],
        **{k: plan[k] for k in ("tabIndex", "tabCount", "modifier", "method")},
    )


class Progress:
    def __init__(self):
        self.ref = None
        self.verified = []
        self.pending_items = {}
        self.uncertain = None
        self.batch_watch = {}

    def accepted_batch(self, ref, cursor, version):
        self.ref = ref
        self.batch_watch = dict(initialCursor=cursor, cursor=cursor, ruleVersion=version)

    def __call__(self, event, ref):
        if self.batch_watch:
            require(self.ref == ref, "BATCH_INVOCATION", ref)
            self.batch_watch["cursor"] = event["sequence"]
        self.ref = ref
        if event["type"] not in (
            "action.poe2.withdraw",
            "action.poe2.stash-withdraw",
            "action.poe2.vendor-sale",
        ):
            return
        data = event["payload"]
        phase = data["phase"]
        # SOURCE coordinates survive delivery. Only a genuinely matching
        # final receipt retires a durable intent, even after partial failure.
        batch = data.get("batch", {})
        key = (batch.get("roundIndex"), batch.get("saleIndex"), batch.get("transferIndex"),
               data.get("tabIndex"), data.get("row"), data.get("column"))
        if phase in ("QUICK_CLICK", "PICK", "SALE_PENDING"):
            self.pending_items[key] = data
        elif phase in ("ITEM_VERIFIED", "SOLD"):
            self.verified.append(data)
            self.pending_items.pop(key, None)
        elif phase in ("BAG_PENDING", "BAG_PRECLICK"):
            self.uncertain = data

    @property
    def pending(self):
        return next(iter(self.pending_items.values()), None)

    def summary(self):
        return dict(
            invocationId=self.ref,
            verified=self.verified,
            pending=self.pending,
            pendingItems=list(self.pending_items.values()),
            uncertain=self.uncertain,
            **self.batch_watch,
        )


def batch_plan(args):
    fields(args, ["modifier", "confirmation", "items"], ["tabCount"])
    require(args["confirmation"] == "WITHDRAW_TO_BACKPACK_ONLY", "BATCH_APPROVAL")
    require(args["modifier"] in ("CTRL", "WIN_AS_CTRL"))
    require(number(args.get("tabCount", 24), 1, 24))
    require(isinstance(args["items"], list) and 1 <= len(args["items"]) <= 12)
    pages = {}
    for index, item in enumerate(args["items"], 1):
        require(isinstance(item, dict))
        tab, qty = item.get("tabIndex"), item.get("quantity", 1)
        require(number(tab, 1, args.get("tabCount", 24)) and number(qty, 1, 12))
        shape = ("row", "column", "width", "height")
        if "origin" in item:
            fields(item, ["tabIndex", "quantity", "itemName", "origin", "fingerprint"])
            fields(item["origin"], shape)
            require(qty == 1)
            exact = item["origin"]
        elif "row" in item:
            fields(item, ["tabIndex", "fingerprint", *shape], ["itemName"])
            exact = item
        else:
            fields(item, ["tabIndex", "itemName", "quantity"], ["fingerprint"])
            exact = None
        if exact:
            for key, limit in zip(shape, (24, 24, 2, 4)):
                require(number(exact[key], 1, limit))
        if "itemName" in item:
            name = item["itemName"]
            require(isinstance(name, str) and name.strip() and len(name) <= 80)
        if "fingerprint" in item:
            digest = item["fingerprint"]
            require(isinstance(digest, str) and len(digest) == 64 and
                    all(c in "0123456789abcdef" for c in digest))
        for unit in range(1, qty + 1):
            pages.setdefault(tab, []).append((index, unit, item))
    plan = [u for group in pages.values() for u in group]
    require(len(plan) <= 12, "BATCH_SIZE")
    return plan


def check_batch(data, args, plan, progress, ref):
    require(data["result"] == "VERIFIED" and data["panel"] == "STASH"
            and data["modifier"] == args["modifier"]
            and data["selected"] == plan[-1][2]["tabIndex"]
            and data["tabCount"] == args.get("tabCount", data["tabCount"])
            and data["verified"] == len(data["items"]) == len(plan) == len(progress.verified)
            and not progress.pending and not progress.uncertain, "BATCH_RESULT", ref)
    for n, ((index, unit, asked), moved, event) in enumerate(
        zip(plan, data["items"], progress.verified), 1
    ):
        batch = dict(transferIndex=n, itemIndex=index, unitIndex=unit, tabIndex=asked["tabIndex"],
                     width=moved["width"], height=moved["height"], fingerprint=moved["fingerprint"],
                     sourceRow=moved["row"], sourceColumn=moved["column"],
                     inventoryRow=moved["inventoryRow"], inventoryColumn=moved["inventoryColumn"])
        origin = asked.get("origin", asked)
        require(moved["batch"] == event["batch"] == batch
                and batch["tabIndex"] <= data["tabCount"]
                and all(moved[k] == origin[k] for k in ("row", "column", "width", "height") if k in origin)
                and moved["fingerprint"] == asked.get("fingerprint", moved["fingerprint"]),
                "BATCH_RECEIPT", ref)


def run(command, request, progress):
    fields(request, ["capture", "mode", "inputs"])
    mode, args = request["mode"], request["inputs"]
    require(
        isinstance(args, dict) and "expectedProcessId" not in args, "TRANSFER_INPUT"
    )
    version = None
    if command == "gems" and mode in ("SEARCH", "FOCUS", "AUDIT", "PREVIEW"):
        action = GEMS if mode == "PREVIEW" else LOCATE
        args = dict(args, mode=mode)
        if action == GEMS:
            args["scope"] = "PAGED"
    elif command == "items" and mode == "BATCH":
        action = BATCH
        plan = batch_plan(args)
    elif command == "items" and mode == "AUDIT":
        action = BAG
    elif command == "items" and mode in ("REVIEW", "WITHDRAW"):
        action = GEAR
        args = dict(args, mode=mode)
    elif command == "items" and mode == "CHECK":
        action = CHECK
    else:
        require(command == "gems" and mode == "APPLY", "TRANSFER_MODE")
        action = GEMS
        ref = args["previewInvocationId"]
        report = stream.result(action, ref)
        version = report["ruleVersion"]
        args = from_preview(args, report, datetime.now(timezone.utc))
        require(
            args["expectedProcessId"] == request["capture"]["foreground"]["process_id"]
            and generation(version) == generation(request["capture"]["rule"]),
            "TRANSFER_STALE",
            ref,
        )
    _, inputs, rule, created = bind_capture(action, args, request["capture"])
    check_catalog(action, rule, created)
    out = stream.invoke(
        action, inputs, expected_version=version, reviewed_rule=rule, on_event=progress,
        **({"on_accepted": progress.accepted_batch} if action == BATCH else {}),
    )
    data = out["output"]
    require(
        data["processId"] == inputs["expectedProcessId"]
        and data["source"] == "resident-wgc"
        and (
            action in (BAG, BATCH)
            or (
                data["tabIndex"] == inputs["tabIndex"]
                and data["tabCount"] == inputs.get("tabCount", data["tabCount"])
            )
        ),
        "TRANSFER_RESULT",
        out["invocationId"],
    )
    if action == BATCH:
        check_batch(data, inputs, plan, progress, out["invocationId"])
    elif action == BAG:
        require(
            data["result"] == ("PARTIAL" if data["unresolved"] else "COMPLETE")
            and len(data["cells"]) == 60,
            "BACKPACK_RESULT",
        )
    elif action == GEAR:
        require(
            data["layout"] == inputs["layout"]
            and data["mode"] == mode
            and data["modifier"] == inputs["modifier"],
            "WITHDRAW_CONTEXT",
        )
        if mode == "WITHDRAW":
            wanted = [e for e in inputs["items"] for _ in range(e.get("quantity", 1))]
            require(
                data["result"] == "VERIFIED"
                and data["verified"] == len(data["items"]) == len(wanted)
                and all(
                    all(
                        actual[k] == v
                        for k, v in entry.items()
                        if k not in ("itemName", "quantity")
                    )
                    for actual, entry in zip(data["items"], wanted)
                ),
                "WITHDRAW_RESULT",
                out["invocationId"],
            )
        else:
            require(
                data["result"] == ("PARTIAL" if data["unresolved"] else "COMPLETE"),
                "REVIEW_RESULT",
            )
    elif action == CHECK:
        require(
            all(data[k] == inputs[k] for k in ("row", "column", "side"))
            and (data["result"] == "EMPTY") == (data["occupancy"] == "EMPTY"),
            "CHECK_RESULT",
            out["invocationId"],
        )
    elif action == LOCATE:
        wanted = inputs.get("gems", [])
        require(
            data["mode"] == mode
            and data["count"] == inputs["expectedCount"] == sum(data["groups"])
            and len(data["items"]) == len(wanted)
            and all(
                all(actual[k] == v for k, v in asked.items())
                for actual, asked in zip(data["items"], wanted)
            ),
            "LOCATE_RESULT",
            out["invocationId"],
        )
    elif action == GEMS:
        done = len(inputs["gems"]) if mode == "APPLY" else 0
        require(
            data["mode"] == mode
            and data["scope"] == "PAGED"
            and data["verified"] == done
            and data["method"] == inputs["method"]
            and data["modifier"] == inputs["modifier"]
            and data["initialCount"] == inputs["expectedCount"] == sum(data["groups"])
            and data["result"] == ("VERIFIED" if done else "PLANNED")
            and data["remainingCount"] == inputs["expectedCount"] - done
            and len(data["items"]) == len(inputs["gems"])
            and all(
                all(actual[k] == v for k, v in asked.items())
                for actual, asked in zip(data["items"], inputs["gems"])
            ),
            "GEM_RESULT",
            out["invocationId"],
        )
    return out


def cli(command):
    progress = Progress()
    try:
        print(
            json.dumps(
                run(
                    command,
                    read_input(sys.stdin.buffer),
                    progress,
                ),
                ensure_ascii=False,
            )
        )
    except (
        StateError,
        agent.ClientError,
        HTTPException,
        OSError,
        ValueError,
        KeyError,
        TypeError,
        KeyboardInterrupt,
    ) as exc:
        detail = (
            exc.detail
            if isinstance(exc, StateError)
            else dict(code="TRANSFER_FAILED", message=str(exc))
        )
        sys.exit(
            json.dumps(
                dict(error=detail, progress=progress.summary()), ensure_ascii=False
            )
        )


if __name__ == "__main__":
    cli("gems")
