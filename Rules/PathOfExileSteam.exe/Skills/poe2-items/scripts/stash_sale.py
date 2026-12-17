"""Compose independently verified item operations. No valuation or retry."""

import json
import os
import re
import subprocess
import sys
import tempfile
from http.client import HTTPException

import poe2_ui as ui
import poe2_vendor as vendor
import poe2_transfer as transfer
from poe2_evidence import StateError, fields, number, read_input, require


def capture(folder):
    helper = os.environ["WINDOWS_AGENT_CAPTURE_HELPER"]
    command = [
        sys.executable,
        helper,
        "--json",
        "--no-auto-restart",
        "--profile",
        "native-png",
        "--output-dir",
        folder,
    ]
    result = subprocess.run(command, capture_output=True, timeout=30)
    if result.returncode:
        raise OSError((result.stderr or result.stdout).decode(errors="replace"))
    return json.loads(result.stdout)


def batches(request):
    fields(request, ["capture", "items", "modifier", "confirmation"])
    require(request["confirmation"] == "SELL_SELECTED_FOR_GOLD", "SALE_AUTHORIZATION")
    require(request["modifier"] in ("CTRL", "WIN_AS_CTRL"))
    require(isinstance(request["items"], list) and 1 <= len(request["items"]) <= 8)
    groups = {}
    count = 0
    for entry in request["items"]:
        fields(entry, ["tabIndex", "itemName", "quantity"], ["fingerprint"])
        require(number(entry["tabIndex"], 1, 24) and number(entry["quantity"], 1, 8))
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
        count += entry["quantity"]
        require(count <= 8, "SALE_BATCH_SIZE")
        groups.setdefault(entry["tabIndex"], []).append(
            {k: v for k, v in entry.items() if k != "tabIndex"}
        )
    return groups


def run(request, next_frame, log, progress):
    pages = batches(request)
    start = request["capture"]
    modifier = request["modifier"]

    def frame():
        fresh = next_frame()
        require(
            fresh["foreground"]["process_id"] == start["foreground"]["process_id"]
            and fresh["rule"]["generation"] == start["rule"]["generation"],
            "SALE_SESSION_CHANGED",
        )
        return fresh

    def record(report):
        log.append(
            dict(actionId=report["actionId"], invocationId=report["invocationId"])
        )
        return report["output"]

    def panel(action, **inputs):
        return record(
            ui.run(dict(actionId="poe2/" + action, inputs=inputs, capture=frame()))
        )

    opened = record(ui.run(dict(actionId="poe2/open-stash", inputs={}, capture=start)))[
        "opened"
    ]
    count = opened["tabCount"]
    require(max(pages) <= count, "SALE_TAB_MISSING")
    targets = []
    names = []
    for tab, entries in pages.items():
        if opened["selected"] != tab:
            opened = panel(
                "select-stash-tab",
                expectedTab=opened["selected"],
                tabCount=count,
                tabIndex=tab,
            )
        require(
            opened["selected"] == tab
            and opened["tabCount"] == count
            and opened["layout"] in ("NORMAL", "QUAD"),
            "SALE_TAB",
        )
        args = dict(
            tabIndex=tab,
            tabCount=count,
            layout=opened["layout"],
            modifier=modifier,
            confirmation="WITHDRAW_TO_BACKPACK_ONLY",
            items=entries,
        )
        result = record(
            transfer.run(
                "items", dict(capture=frame(), mode="WITHDRAW", inputs=args), progress
            )
        )
        require(
            result["result"] == "VERIFIED"
            and len(result["items"]) == sum(e["quantity"] for e in entries),
            "SALE_WITHDRAW",
        )
        names.extend(e["itemName"] for e in entries for _ in range(e["quantity"]))
        targets.extend({k: v[k] for k in vendor.ITEM} for v in result["items"])
    require(panel("close-panel", panel="STASH")["panel"] == "HUD", "SALE_CLOSE")
    require(panel("vendor-trade", mode="OPEN")["state"] == "SHOP", "SALE_SHOP")
    opening = log[-1]["invocationId"]
    bag = record(
        transfer.run(
            "items",
            dict(capture=frame(), mode="AUDIT", inputs=dict(modifier=modifier)),
            progress,
        )
    )
    audit = log[-1]["invocationId"]
    origins = set()
    for name, target in zip(names, targets):
        pos = (target["inventoryRow"], target["inventoryColumn"])
        matches = [
            i for i in bag["items"] if (i["inventoryRow"], i["inventoryColumn"]) == pos
        ]
        require(
            pos not in origins
            and len(matches) == 1
            and matches[0]["name"] == name
            and all(matches[0][k] == v for k, v in target.items()),
            "SALE_TARGET_CHANGED",
        )
        origins.add(pos)
    sold = []
    for name, target in zip(names, targets):
        selection = dict(openInvocationId=opening, auditInvocationId=audit, item=target)
        quote = record(
            vendor.run(dict(capture=frame(), mode="PREVIEW", inputs=selection))
        )
        require(
            quote["result"] == "QUOTED"
            and quote["item"] == target
            and quote["name"] == name
            and number(quote["price"]),
            "SALE_QUOTE",
        )
        apply = dict(
            previewInvocationId=log[-1]["invocationId"],
            confirmation="SELL_ONE_FOR_GOLD",
            fingerprint=target["fingerprint"],
            price=quote["price"],
        )
        sale = record(
            vendor.run(
                dict(capture=frame(), mode="APPLY", inputs=apply), on_event=progress
            )
        )
        require(
            sale["result"] == "SOLD"
            and sale["item"] == target
            and sale["goldAfter"] - sale["goldBefore"] == quote["price"],
            "SALE_DELTA",
        )
        log[-1].update(result="SOLD", price=sale["price"])
        sold.append(sale)
    return dict(sold=sold, steps=log)


if __name__ == "__main__":
    history = []
    progress = transfer.Progress()
    try:
        request = read_input(sys.stdin.buffer)
        batches(request)
        require(
            os.path.isfile(os.environ.get("WINDOWS_AGENT_CAPTURE_HELPER", "")),
            "SALE_CAPTURE_HELPER",
        )
        with tempfile.TemporaryDirectory(prefix="poe2-sale-") as folder:
            print(
                json.dumps(
                    run(
                        request,
                        lambda: capture(folder),
                        history,
                        progress,
                    ),
                    ensure_ascii=False,
                )
            )
    except (
        StateError,
        transfer.agent.ClientError,
        OSError,
        HTTPException,
        ValueError,
        KeyError,
        TypeError,
        subprocess.TimeoutExpired,
        KeyboardInterrupt,
    ) as exc:
        sys.exit(
            json.dumps(
                dict(
                    error=exc.detail if isinstance(exc, StateError) else str(exc),
                    steps=history,
                    progress=progress.summary(),
                ),
                ensure_ascii=False,
            )
        )
