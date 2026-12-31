"""One approved stash listing or a temporary, immutable sequence of listings."""

import hashlib
from http.client import HTTPException
import json
import os
import re
import sys
import tempfile
from pathlib import Path

import poe2_stream as stream
import windowsagent_client as agent
from poe2_evidence import StateError, fields, number, read_input, require, utc
from poe2_merchant import reserve
from poe2_paths import state_root
from poe2_rule import RULE, generation
from poe2_ui import bind_capture, check_catalog

SELL = "poe2/merchant-sell"


def check_price(price):
    fields(price, ["amount", "currency"])
    require(
        number(price["amount"], 1, 9999) and price["currency"] in ("exalted", "chaos", "divine"),
        "MERCHANT_PRICE",
    )


def visible_identity(entry):
    identity = {k: v for k, v in entry.items() if k not in (
        "row", "column", "height", "width", "missing", "nameSource", "nameIndexSha256")}
    if "nameSource" in entry:
        require((entry["nameSource"] == "POE2WAY_ZH_HANT_EXPLICIT" or
                 (entry["nameSource"] == "VISIBLE_TOOLTIP" and entry.get("rarity") == "MAGIC"
                  and entry.get("identification") == "IDENTIFIED" and
                  any(m.get("group") == "explicit" for m in entry.get("affixes", []) if isinstance(m, dict))))
                and entry.get("name")
                and entry.get("affixes"), "MERCHANT_MEMORY_LABEL")
        identity.pop("name", None)
    validate_identity(identity)
    return identity


def validate_identity(identity):
    required = {"metadataKey", "baseName", "identification"}
    mod_fields = {"itemLevel", "rarity", "affixes"}
    ranges = {"itemLevel": (1, 100), "stackCount": (1, 2147483647), "quality": (0, 30),
              "sockets": (1, 6), "skillLevel": (1, 40)}
    text = {"metadataKey": 185, "baseName": 96, "name": 100, "rarity": 48}
    allowed = required | set(ranges) | set(text) | {"affixes", "corrupted"}
    require(isinstance(identity, dict) and required <= identity.keys() <= allowed,
            "MERCHANT_MEMORY_IDENTITY")
    status = identity["identification"]
    mods = identity.get("affixes", [])
    require((status == "IDENTIFIED" or (status == "UNKNOWN" and mod_fields.isdisjoint(identity)))
            and all(number(identity[k], *r) for k, r in ranges.items() if k in identity)
            and all(isinstance(identity[k], str) and identity[k].strip() and len(identity[k]) <= n
                    for k, n in text.items() if k in identity)
            and type(identity.get("corrupted", False)) is bool
            and isinstance(mods, list) and len(mods) <= 16 and ("affixes" not in identity or mods)
            and all(isinstance(m, dict) and m.keys() == {"group", "id", "rolls"}
                    and m["group"] in ("implicit", "explicit", "enchant")
                    and isinstance(m["id"], str) and re.fullmatch("[!-~]{1,79}", m["id"])
                    and isinstance(m["rolls"], list) and len(m["rolls"]) <= 8
                    and all(type(v) is int and -(2**31) <= v < 2**31 for v in m["rolls"]) for m in mods),
            "MERCHANT_MEMORY_IDENTITY")


def snapshot_order(req, *, with_generation=False):
    """Resolve one reviewed origin, never a name, guess or neighbouring cell."""
    fields(req, ["item", "price"])
    check_price(req["price"])
    ref = req["item"]
    fields(ref, ["stash", "tabIndex", "row", "column"], ["fingerprint"])
    require(isinstance(ref["stash"], str) and Path(ref["stash"]).is_absolute(), "MERCHANT_STASH")
    path = Path(ref["stash"])
    require(not path.is_symlink() and path.is_file(), "MERCHANT_STASH")
    with path.open("rb") as source:
        stash = read_input(source, limit=32 << 20)
    require(isinstance(stash, dict) and isinstance(stash.get("tabs"), list), "MERCHANT_STASH")
    count, index = stash.get("tabCount"), ref["tabIndex"]
    require(stash.get("stashKind", "PERSONAL") == "PERSONAL"
            and number(count, 1, 24) and number(index, 1, count)
            and number(ref["row"]) and number(ref["column"]), "MERCHANT_STASH")
    tabs = [t for t in stash["tabs"] if isinstance(t, dict) and number(t.get("index")) and t["index"] == index]
    require(len(tabs) == 1 and tabs[0].get("layout") in ("NORMAL", "QUAD")
            and tabs[0].get("result") in ("COMPLETE", "PARTIAL"), "MERCHANT_PAGE")
    tab = tabs[0]
    require(isinstance(tab.get("items"), list) and isinstance(tab.get("unresolved"), list)
            and all(isinstance(cell, dict) and number(cell.get("row")) and number(cell.get("column"))
                    for cell in tab["items"] + tab["unresolved"]), "MERCHANT_PAGE")
    found = [e for e in tab["items"] if (e["row"], e["column"]) == (ref["row"], ref["column"])]
    require(len(found) == 1 and found[0].get("copy", "FRESH") == "FRESH", "MERCHANT_ORIGIN")
    entry = found[0]
    require(number(stash.get("processId")) and all(number(entry.get(k)) for k in ("row", "column", "width", "height"))
            and not entry.get("unresolved") and "extentConflict" not in entry, "MERCHANT_IDENTITY")
    item = {k: entry[k] for k in ("row", "column", "width", "height")}
    if stash.get("source") == "VISIBLE_CONTENT":
        require(tab.get("source") == "process-memory" and tab["result"] == "COMPLETE"
                and not tab["unresolved"] and "fingerprint" not in ref and "fingerprint" not in entry
                and stash.get("ruleVersion", {}).get("generation"), "MERCHANT_MEMORY_SOURCE")
        item["memoryIdentity"] = visible_identity(entry)
    else:
        require(isinstance(entry.get("fingerprint"), str) and re.fullmatch("[a-f0-9]{64}", entry["fingerprint"])
                and isinstance(entry.get("sections"), list) and len(entry["sections"]) >= 2, "MERCHANT_IDENTITY")
        item["fingerprint"] = entry["fingerprint"]
    item.update(layout=tab["layout"], tabIndex=index, tabCount=count)
    size = 12 if tab["layout"] == "NORMAL" else 24
    require(ref.get("fingerprint", item.get("fingerprint")) == item.get("fingerprint")
            and number(item["width"], 1, 2) and number(item["height"], 1, 4)
            and number(item["row"], 1, size + 1 - item["height"])
            and number(item["column"], 1, size + 1 - item["width"]), "MERCHANT_IDENTITY")

    if "fingerprint" in item:
        sections = entry["sections"]
        require(len(sections) < 16 and all(isinstance(group, list) for group in sections)
                and sum(map(len, sections)) < 48
                and all(isinstance(line, str) and line.strip() and not line.startswith(("Note:", "備註:"))
                        for group in sections for line in group), "MERCHANT_CONTENT")

    def intersects(other):
        return all(other[pos] < item[pos] + item[dim] and item[pos] < other[pos] + other.get(dim, 1)
                   for pos, dim in (("row", "height"), ("column", "width")))

    require(not any(intersects(other) for other in tab["items"] if other is not entry)
            and not any(intersects(gap) for gap in tab["unresolved"]), "MERCHANT_AMBIGUOUS")
    stamp = tab.get("verifiedAt")
    utc(stamp)
    result = dict(item=item, price=req["price"]), stamp, stash["processId"]
    if with_generation:
        return (*result, stash["ruleVersion"]["generation"] if "memoryIdentity" in item else None)
    return result


def environment():
    scripts = str(Path(__file__).resolve().parents[1] / "Skills/poe2-snapshot/scripts")
    sys.path.insert(0, scripts)
    try:
        from poe2_snapshot import capture_native, copy_modifier
    finally:
        sys.path.pop(0)

    modifier = copy_modifier()
    with tempfile.TemporaryDirectory(prefix="poe2-merchant-") as folder:
        return capture_native(folder), modifier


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
                "memoryIdentity" if "memoryIdentity" in item else "fingerprint",
            ],
        )
        check_price(price)
        layout, tab, count = item["layout"], item["tabIndex"], item["tabCount"]
        w, h = item["width"], item["height"]
        if "memoryIdentity" in item:
            validate_identity(item["memoryIdentity"])
            digest = hashlib.sha256(json.dumps(item, sort_keys=True).encode()).hexdigest()
        else:
            digest = item["fingerprint"]
        size = 12 if layout == "NORMAL" else 24
        require(
            layout in ("NORMAL", "QUAD")
            and number(count, 1, 24)
            and number(tab, 1, count)
            and count == orders[0]["item"]["tabCount"]
            and layouts.setdefault(tab, layout) == layout
            and number(w, 1, 2) and number(h, 1, 4)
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
    require(isinstance(req, dict), "MERCHANT_REQUEST")
    single = "item" in req
    if single:
        order, stamp, pid, version = snapshot_order(req, with_generation=True)
        capture, modifier = environment()
        require(capture["foreground"]["process_id"] == pid, "MERCHANT_PID_CHANGED")
        require(version is None or version == generation(capture["rule"]), "MERCHANT_VERSION_CHANGED")
        require(utc(stamp) < utc(capture["created_at"]), "MERCHANT_STALE_CAPTURE")
        req = dict(capture=capture, modifier=modifier, preserveBag=True,
                   confirmation="LIST_EXACT_STASH_ITEM", listings=[order])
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
    if single:
        # A new capture must not reauthorize the same snapshot delivery.
        evidence = json.dumps([stamp, order["item"]], sort_keys=True).encode()
        reserve("act_origin_" + hashlib.sha256(evidence).hexdigest())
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
