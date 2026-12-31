"""Run exactly one public UI capability against reviewed capture metadata."""

import json
import sys
from datetime import datetime, timezone
from http.client import HTTPException

import windowsagent_client as agent
import poe2_stream as stream
from poe2_evidence import StateError, fields, number, read_input, require, utc
from poe2_rule import RULE, generation, precondition

OBSERVE = "poe2/observe-ui"
VENDOR = "poe2/observe-vendor"
FINITE = "windows-composite-action-v1"
READERS = {"poe2/merchant-amount": "windows-observation-v1", "poe2/merchant-ocr": FINITE, "poe2/locate-text": FINITE, OBSERVE: FINITE, VENDOR: "windows-observation-v1"}
PARAMETERS = {
    "poe2/merchant-route": ("mode",),
    "poe2/merchant-space": ("height",),
    "poe2/merchant-review": ("target", "modifier"),
    "poe2/merchant-amount": ("headingX", "headingY"),
    "poe2/merchant-ocr": ("region",),
    "poe2/locate-text": ("region", "targets"),
    OBSERVE: (),
    VENDOR: ("mode",),
    "poe2/close-vendor": (),
    "poe2/close-merchant": (),
    "poe2/cancel-merchant-editor": ("height",),
    "poe2/vendor-trade": ("mode",),
    "poe2/ensure-keyboard-ui": (),
    "poe2/open-stash": (),
    "poe2/open-character": (),
    "poe2/open-inventory": (),
    "poe2/close-panel": ("panel",),
    "poe2/select-stash-tab": ("expectedTab", "tabCount", "tabIndex"),
    "poe2/select-stash-section": ("expectedTab", "tabCount", "layout", "section"),
}


def merchant_cursor(capture):
    import hashlib
    import io
    from pathlib import Path
    from PIL import Image

    require(capture.get("include_cursor") is True, "UI_MERCHANT_CURSOR")
    raw = Path(capture.get("png_path") or capture["image_path"]).read_bytes()
    require(hashlib.sha256(raw).hexdigest() == capture["sha256"], "UI_CAPTURE_DIGEST")
    with Image.open(io.BytesIO(raw)) as image:
        require(image.size == (2560, 1440), "UI_MERCHANT_CURSOR")
        footer = image.crop((2136, 1136, 2200, 1200)).convert("RGB")
    # A pink cursor at the known footer anchor, with the exposed trim
    # unobstructed. Live native observations check the trim independently.
    counts = [0, 0, 0]
    for y in range(64):
        for x in range(64):
            r, g, b = footer.getpixel((x, y))
            if x >= 34 and y >= 34:
                if min(r, b) > 150 and g < 120:
                    counts[(x - 34) // 10] += 1
            elif x < 30 or y < 30:
                require(max(r, g, b) - min(r, g, b) < 100, "UI_MERCHANT_HELD")
    require(min(counts) >= 75 and sum(counts) >= 330, "UI_MERCHANT_CURSOR")


def prepare(request):
    fields(request, ["capture", "actionId", "inputs"])
    action, args = request["actionId"], request["inputs"]
    require(action in PARAMETERS, "UI_ACTION")
    optional = {"poe2/merchant-route": ("visibleContent",), "poe2/merchant-review": ("height",), "poe2/cancel-merchant-editor": ("menuOpen",)}
    fields(args, PARAMETERS[action], optional.get(action, ()))
    if action == "poe2/merchant-review":
        t = args["target"]
        fields(t, ["tab", "row", "column"])
        require(
            t["tab"] == "6" and number(t["row"], 1, 12) and number(t["column"], 1, 12)
            and args["modifier"] in ("CTRL", "WIN_AS_CTRL"),
            "UI_MERCHANT_TARGET",
        )
        if "height" in args:
            height = args["height"]
            require(
                number(height, 1, 3) and t["row"] + height <= 13
                and (height == 1 or t["column"] <= 11),
                "UI_MERCHANT_TARGET",
            )
    if action == VENDOR:
        require(args["mode"] in ("LABEL", "PANEL"), "UI_VENDOR_VIEW")
    if action == "poe2/vendor-trade":
        require(args["mode"] in ("OPEN", "CLOSE", "CHECK", "GOODBYE"), "UI_VENDOR_MODE")
    if "panel" in args:
        require(args["panel"] in ("STASH", "CHARACTER", "INVENTORY"), "UI_PANEL")
    if "tabCount" in args:
        count = args["tabCount"]
        require(
            number(count, 1, 24) and number(args["expectedTab"], 1, count), "UI_TAB"
        )
        if "tabIndex" in args:
            require(number(args["tabIndex"], 1, count), "UI_TAB")
        else:
            limit = {"FRAGMENTS": 3, "SOCKETABLES": 5}.get(args["layout"], 0)
            require(number(args["section"], 1, limit), "UI_SECTION")
    if action == "poe2/merchant-route":
        require(args["mode"] in ("STASH", "SHOP", "MANAGE", "CHECK_HUD"), "UI_MERCHANT_ROUTE")
        if "visibleContent" in args:
            require(args["visibleContent"] is True and args["mode"] != "CHECK_HUD", "UI_MERCHANT_VISIBLE")
    if action == "poe2/cancel-merchant-editor":
        require(number(args["height"], 1, 4), "UI_MERCHANT_SIZE")
        menu = args.get("menuOpen", False)
        require(type(menu) is bool and (not menu or args["height"] <= 3), "UI_MERCHANT_MENU")
    if action == "poe2/merchant-space":
        require(number(args["height"], 1, 3), "UI_MERCHANT_SIZE")
    if action == "poe2/close-merchant":
        merchant_cursor(request["capture"])
        args = dict(after=request["capture"]["created_at"], cursor="CLEAR_FOOTER")
    return bind_capture(action, args, request["capture"])


def bind_capture(action, args, capture):
    rule, fg = capture["rule"], capture["foreground"]
    pid = fg["process_id"]
    generation(rule)
    require(
        rule["id"] == fg["executable_name"] == RULE
        and number(pid)
        and rule["status"] == "matched"
        and rule["schemaVersion"] == 7
        and rule["actions"]["url"] == f"/v3/rules/{RULE}/actions"
        and capture["profile"] in ("native-jpeg", "native-png")
        and (capture["width"], capture["height"]) == (2560, 1440),
        "UI_CAPTURE",
    )
    return action, dict(args, expectedProcessId=pid), rule, utc(capture["created_at"])


def check_catalog(action, rule, created):
    client, origin = stream.connection()
    route = rule["actions"]["url"]
    with agent.request(client, "GET", origin + route, 5, "UI catalog") as response:
        catalog = agent.read_json(response, "UI catalog")
    entries = [e for e in catalog["actions"] if e["id"] == action]
    finite = action in READERS
    runtime = READERS.get(action, stream.RUNTIME)
    require(
        catalog["ruleId"] == RULE
        and catalog["generation"] == rule["generation"]
        and len(entries) == 1
        and entries[0]["ruleId"] == RULE
        and entries[0]["runtime"] == runtime
        and entries[0]["execution"]["completion"] == ("return" if finite else "stream")
        and entries[0]["invocation"]["actionApi"] is True,
        "UI_CATALOG",
    )
    require(
        -2 <= (datetime.now(timezone.utc) - created).total_seconds() <= (5 if action == "poe2/close-merchant" else 30),
        "UI_STALE_CAPTURE",
    )
    return client, origin, runtime


def run(request):
    action, inputs, rule, created = prepare(request)
    client, origin, runtime = check_catalog(action, rule, created)
    if action in READERS:
        expected = precondition(client, origin, rule)
        payload = {"actionId": action, "inputs": inputs, "expectedRule": expected}
        with agent.request(
            client, "POST", origin + "/v1/actions/invoke", 20, action, payload
        ) as response:
            require(response.status == 200, "UI_HTTP")
            report = agent.read_json(response, action)
    else:
        report = stream.invoke(action, inputs, reviewed_rule=rule)
    ref = report["invocationId"]
    output = report["output"]
    panel = output["opened"] if action == "poe2/open-stash" else output
    require(
        report["actionId"] == action
        and report["ruleId"] == RULE
        and generation(report["ruleVersion"]) == rule["generation"]
        and report["runtime"] == runtime
        and report["state"] == "COMPLETED"
        and not report.get("errorCode")
        and bool(ref)
        and panel["processId"] == inputs["expectedProcessId"],
        "UI_RESULT",
        ref,
    )
    if action == "poe2/vendor-trade" and inputs["mode"] == "GOODBYE":
        require(panel.get("mode") == "GOODBYE" and panel.get("state") == "HUD", "UI_GOODBYE_RESULT", ref)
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
        sys.exit(f"UI request failed: {error}")
