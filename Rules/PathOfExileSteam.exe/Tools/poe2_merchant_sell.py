"""One approved stash listing or a temporary, immutable sequence of listings."""

import hashlib
from http.client import HTTPException
import json
import os
import re
import sys

import poe2_stream as stream
import windowsagent_client as agent
from poe2_evidence import StateError, fields, number, read_input, require
from poe2_merchant import reserve
from poe2_paths import state_root
from poe2_rule import RULE, generation
from poe2_ui import bind_capture, check_catalog

SELL = "poe2/merchant-sell"


def prepare(req):
    fields(req, ["capture", "modifier", "confirmation", "listings"], ["preserveBag"])
    require(isinstance(req.get("preserveBag", False), bool), "MERCHANT_BAG_POLICY")
    orders = req["listings"]
    require(isinstance(orders, list) and 1 <= len(orders) <= 20, "MERCHANT_COUNT")
    require(
        req["modifier"] in ("CTRL", "WIN_AS_CTRL")
        and req["confirmation"] == "LIST_EXACT_STASH_ITEM",
        "MERCHANT_APPROVAL",
    )
    _, bound, rule, created = bind_capture(SELL, {}, req["capture"])
    seen, occupied, layouts, steps = set(), set(), {}, []
    for order in orders:
        fields(order, ["item", "price"])
        item, price = order["item"], order["price"]
        fields(
            item,
            [
                "layout",
                "tabIndex",
                "tabCount",
                "row",
                "column",
                "width",
                "height",
                "fingerprint",
            ],
        )
        fields(price, ["amount", "currency"])
        require(
            number(price["amount"], 1, 9999) and price["currency"] in ("exalted", "chaos", "divine"),
            "MERCHANT_PRICE",
        )
        layout, tab, count = item["layout"], item["tabIndex"], item["tabCount"]
        w, h, digest = item["width"], item["height"], item["fingerprint"]
        size = 12 if layout == "NORMAL" else 24
        require(
            layout in ("NORMAL", "QUAD")
            and number(count, 1, 24)
            and number(tab, 1, count)
            and count == orders[0]["item"]["tabCount"]
            and layouts.setdefault(tab, layout) == layout
            and number(w)
            and number(h)
            and (w, h) in ((1, 1), (2, 1), (2, 2), (2, 3), (2, 4))
            and number(item["row"], 1, size + 1 - h)
            and number(item["column"], 1, size + 1 - w)
            and isinstance(digest, str)
            and re.fullmatch("[a-f0-9]{64}", digest),
            "MERCHANT_ITEM",
        )
        cells = {
            (tab, item["row"] + y, item["column"] + x)
            for y in range(h)
            for x in range(w)
        }
        require(
            digest not in seen and not occupied.intersection(cells),
            "MERCHANT_DUPLICATE",
        )
        seen.add(digest)
        occupied.update(cells)
        args = dict(
            bound, **order, modifier=req["modifier"], confirmation=req["confirmation"]
        )
        if req.get("preserveBag"):
            args["preserveBag"] = True
        steps.append(dict(action=SELL, inputs=args))
    return steps, rule, created


def sequence_catalog(client, origin, rule):
    url = origin + "/v3/rules/" + RULE + "/action-sequence-tool"
    with agent.request(client, "GET", url, 5, "merchant sequence") as response:
        spec = agent.read_json(response, "merchant sequence")
        require(
            response.headers.get("X-Rule-Generation") == generation(rule),
            "MERCHANT_SEQUENCE_VERSION",
        )
    props = spec["parameters"]["properties"]
    candidates = props["steps"]["items"]["anyOf"]
    require(
        spec["name"] == "run_action_sequence"
        and spec["strict"] is True
        and props["ruleId"]["enum"] == [RULE]
        and props["steps"]["minItems"] == 1
        and props["steps"]["maxItems"] == 20
        and props["expectedRule"]["properties"]["generation"]["enum"]
        == [generation(rule)]
        and any(c["properties"]["action"]["enum"] == [SELL] for c in candidates),
        "MERCHANT_SEQUENCE_CATALOG",
    )


def validate_output(out, step):
    args = step["inputs"]
    require(
        out["result"] == "SUBMITTED"
        and out["bag"] == ("RESTORED" if args.get("preserveBag") else "EMPTY")
        and out["panel"] == "HUD"
        and out["processId"] == args["expectedProcessId"]
        and out["source"] == "resident-wgc"
        and out["item"] == args["item"]
        and out["price"] == args["price"],
        "MERCHANT_POSTCONDITION",
    )


def run(req):
    steps, rule, created = prepare(req)
    client, origin, _ = check_catalog(SELL, rule, created)
    batch = len(steps) > 1
    if batch:
        sequence_catalog(client, origin, rule)
    # Consume this reviewed capture and immutable plan once, even if POST
    # loses its receipt. No item remains locked across independent plans.
    capture_id = req["capture"]["id"]
    require(
        isinstance(capture_id, str) and 0 < len(capture_id) <= 128,
        "MERCHANT_CAPTURE_ID",
    )
    encoded = json.dumps(
        [capture_id, generation(rule), steps], sort_keys=True, separators=(",", ":")
    )
    plan_id = hashlib.sha256(encoded.encode()).hexdigest()
    reserve("act_sell_" + plan_id)
    outputs = []
    journal = None

    def record(data):
        journal.write(json.dumps(data, ensure_ascii=False) + "\n")
        journal.flush()
        os.fsync(journal.fileno())

    def accepted(ref, cursor, version):
        nonlocal journal
        path = state_root() / "merchant-reservations" / (ref + ".jsonl")
        journal = path.open("x", encoding="utf-8")
        record(
            dict(
                invocationId=ref,
                planId=plan_id,
                cursor=cursor,
                generation=generation(version),
                count=len(steps),
            )
        )

    def on_event(event, ref):
        kind, payload = event["type"], event["payload"]
        index = 1
        if kind == "action.sequence.child.output":
            index = payload["step"]
            require(
                batch
                and payload["actionId"] == SELL
                and index == len(outputs) + 1
                and index <= len(steps),
                "MERCHANT_STEP",
                ref,
            )
            validate_output(payload["output"], steps[index - 1])
            outputs.append(payload["output"])
            record(dict(step=index, verified=payload["output"]))
            return
        if kind == "action.sequence.child.event":
            index, kind, payload = payload["step"], payload["type"], payload["payload"]
        if kind == "action.poe2.merchant-sell":
            record(dict(step=index, **payload))
        elif kind in stream.TERMINAL:
            if not batch and kind == "action.completed":
                validate_output(payload["output"], steps[0])
                outputs.append(payload["output"])
                record(dict(step=1, verified=payload["output"]))
            record(dict(terminal=kind, completed=len(outputs)))

    try:
        report = stream.invoke(
            stream.SEQUENCE if batch else SELL,
            dict(steps=steps) if batch else steps[0]["inputs"],
            reviewed_rule=rule,
            on_event=on_event,
            on_accepted=accepted,
        )
        if batch:
            require(
                report["output"]["completedSteps"]
                == report["output"]["totalSteps"]
                == len(outputs)
                == len(steps),
                "MERCHANT_INCOMPLETE",
            )
        else:
            validate_output(report["output"], steps[0])
            require(outputs == [report["output"]], "MERCHANT_INCOMPLETE")
        return dict(report, listings=outputs)
    finally:
        if journal:
            journal.close()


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
        sys.exit(
            f"Stopped. Inspect the private merchant journal. Never replay. {error}"
        )
