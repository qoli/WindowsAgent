"""Run a single PC-owned PoE2 stash sale stream and expose progress."""

import json
import re
import sys
from http.client import HTTPException

import poe2_ui as ui
import poe2_transfer as transfer
from poe2_evidence import StateError, fields, number, read_input, require

ACTION = "poe2/stash-sale"


def batches(request):
    fields(request, ["capture", "items", "modifier", "confirmation"], ["requireFullBag"])
    require(isinstance(request.get("requireFullBag", False), bool))
    require(request["confirmation"] == "SELL_SELECTED_FOR_GOLD", "SALE_AUTHORIZATION")
    require(request["modifier"] in ("CTRL", "WIN_AS_CTRL"))
    require(isinstance(request["items"], list) and 1 <= len(request["items"]) <= 12)
    groups = {}
    count = slots = 0
    for entry in request["items"]:
        fields(entry, ["tabIndex", "itemName", "quantity"], ["fingerprint", "origin"])
        require(number(entry["tabIndex"], 1, 24) and number(entry["quantity"], 1, 12))
        require(
            isinstance(entry["itemName"], str)
            and entry["itemName"].strip()
            and len(entry["itemName"]) <= 180
        )
        if "fingerprint" in entry:
            require(
                isinstance(entry["fingerprint"], str)
                and re.fullmatch("[a-f0-9]{64}", entry["fingerprint"])
            )
        if "origin" in entry:
            origin = entry["origin"]
            fields(origin, ["row", "column", "width", "height"])
            require(entry["quantity"] == 1 and "fingerprint" in entry, "SALE_ORIGIN")
            for key, limit in (("row", 24), ("column", 24), ("width", 2), ("height", 4)):
                require(number(origin[key], 1, limit), "SALE_ORIGIN")
            slots += origin["width"] * origin["height"]
        else:
            require(not request.get("requireFullBag"), "SALE_ORIGIN")
        count += entry["quantity"]
        require(count <= 12, "SALE_BATCH_SIZE")
        groups.setdefault(entry["tabIndex"], []).append(
            {k: v for k, v in entry.items() if k != "tabIndex"}
        )
    if request.get("requireFullBag"):
        require(slots == 60 and len(groups) == 1, "SALE_CAPACITY")
    return groups


class Progress(transfer.Progress):
    def __init__(self):
        super().__init__()
        self.stage = None

    def __call__(self, event, ref):
        super().__call__(event, ref)
        payload = event["payload"]
        if event["type"] == "action.poe2.stash-sale":
            self.stage = payload["stage"]
        elif payload.get("phase") not in (
            "QUICK_CLICK",
            "ITEM_VERIFIED",
            "SALE_PENDING",
            "SOLD",
        ):
            return
        print(
            json.dumps(dict(invocationId=ref, stage=self.stage, progress=payload)),
            file=sys.stderr,
            flush=True,
        )


def run(request, progress):
    groups = batches(request)
    expected = [
        entry
        for group in groups.values()
        for entry in group
        for _ in range(entry["quantity"])
    ]
    _, args, rule, created = ui.bind_capture(
        ACTION, {k: v for k, v in request.items() if k != "capture"}, request["capture"]
    )
    ui.check_catalog(ACTION, rule, created)
    report = transfer.stream.invoke(ACTION, args, reviewed_rule=rule, on_event=progress)
    out = report["output"]
    require(
        out["processId"] == args["expectedProcessId"]
        and out["source"] == "resident-wgc"
        and out["result"] == "VERIFIED"
        and out["state"] == "HUD"
        and len(out["sold"]) == len(expected),
        "SALE_RESULT",
        report["invocationId"],
    )
    for target, sale in zip(expected, out["sold"]):
        require(
            sale["name"] == target["itemName"]
            and sale["result"] == "SOLD"
            and sale["mode"] == "DIRECT"
            and (
                "fingerprint" not in target
                or sale["item"]["fingerprint"] == target["fingerprint"]
            ),
            "SALE_RECEIPT",
            report["invocationId"],
        )
    return report


if __name__ == "__main__":
    progress = Progress()
    try:
        print(
            json.dumps(run(read_input(sys.stdin.buffer), progress), ensure_ascii=False)
        )
    except (
        StateError,
        transfer.agent.ClientError,
        OSError,
        HTTPException,
        ValueError,
        KeyError,
        TypeError,
        KeyboardInterrupt,
    ) as exc:
        sys.exit(
            json.dumps(
                dict(
                    error=exc.detail if isinstance(exc, StateError) else str(exc),
                    stage=progress.stage,
                    progress=progress.summary(),
                ),
                ensure_ascii=False,
            )
        )
