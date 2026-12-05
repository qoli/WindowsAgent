OBSERVATIONS = 8
POLL_MS = 250
CLICK_SETTLE_MS = 500
FILTER_ICON = {"x": 163, "y": 660}
MODE_TILES = {"BUY": {"x": 163, "y": 270}, "SELL": {"x": 163, "y": 407}}
CARGO_CHECKBOX = {"x": 529, "y": 354}

def normalize(text):
    upper = text.upper()
    return "".join([upper[i] for i in range(len(upper)) if upper[i] in "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"])

def text_boxes(raw):
    groups = {}
    for region in raw["regions"]:
        if region["detectionConfidence"] >= 0.45 and region["recognitionConfidence"] >= 0.60:
            groups.setdefault(normalize(region["text"]), []).append(region)
    return groups

def unique(groups, label):
    boxes = groups.get(label, [])
    return boxes[0] if len(boxes) == 1 else None

def center(region):
    points = region["referencePoints"]
    return {
        "x": int((points[0]["x"] + points[1]["x"] + points[2]["x"] + points[3]["x"]) / 4.0),
        "y": int((points[0]["y"] + points[1]["y"] + points[2]["y"] + points[3]["y"]) / 4.0),
    }

def emit(phase, profile, observation):
    stream.emit(type="action.set-commodity-market-view.update", payload={
        "phase": phase, "profile": profile, "observation": observation,
    })

def click(phase, profile, point):
    emit(phase, profile, point)
    action.call(id="elite-dangerous/pointer-click", inputs={"x": point["x"], "y": point["y"], "holdMs": 40})
    task.sleep(milliseconds=CLICK_SETTLE_MS)

def read_market(station):
    raw = action.call(id="elite-dangerous/commodity-market-header-text-regions", inputs={})
    groups = text_boxes(raw)
    buy = "BUYFROMMARKET" in groups
    sell = "SELLTOMARKET" in groups
    return {
        "identified": "COMMODITIESMARKET" in groups and station in groups,
        "mode": ("BUY" if buy else "SELL") if buy != sell else None,
        "allGoods": unique(groups, "GOODS") != None,
        "capturedAt": raw["evidence"]["capturedAt"],
    }

def wait_market(profile, station, mode=None, require_all_goods=False):
    previous = None
    for count in range(1, OBSERVATIONS + 1):
        current = read_market(station)
        emit("VERIFYING_MARKET", profile, current)
        if current["identified"] and current["mode"] != None and (mode == None or current["mode"] == mode) and (not require_all_goods or current["allGoods"]):
            if previous != None and current["mode"] == previous["mode"] and current["capturedAt"] != previous["capturedAt"]:
                return {"mode": current["mode"], "count": count}
            previous = current
        else:
            previous = None
        task.sleep(milliseconds=POLL_MS)
    fail("Commodity Market header did not confirm the exact Station and mode")

def wait_filters_open():
    for _ in range(OBSERVATIONS):
        boxes = text_boxes(action.call(id="elite-dangerous/commodity-market-filter-options-text-regions", inputs={}))
        if unique(boxes, "FILTERS") != None and unique(boxes, "PRESENTINCARGO") != None:
            return
        task.sleep(milliseconds=POLL_MS)
    fail("Filters overlay did not show its heading and Present in Cargo label")

def wait_filters(profile, expected):
    for _ in range(OBSERVATIONS):
        visible = action.call(id="elite-dangerous/commodity-market-filter-checkboxes", inputs={})
        emit("VERIFYING_FILTERS", profile, {"filterOverlay": visible["layoutDetected"], "options": visible["options"], "expected": expected})
        if visible["layoutDetected"] and visible["options"] == expected:
            return
        task.sleep(milliseconds=POLL_MS)
    fail("Filters overlay did not confirm the requested checkbox state")

def wait_filter_button(profile, label):
    for _ in range(OBSERVATIONS):
        boxes = text_boxes(action.call(id="elite-dangerous/commodity-market-filter-buttons-text-regions", inputs={}))
        button = unique(boxes, label)
        emit("LOCATING_FILTER_BUTTON", profile, {"label": label, "visible": button != None})
        if button != None and unique(boxes, "CANCEL") != None:
            return center(button)
        task.sleep(milliseconds=POLL_MS)
    fail("Filters footer did not show the requested button and Cancel")

def wait_filters_closed():
    last_absent = None
    for _ in range(OBSERVATIONS):
        visible = action.call(id="elite-dangerous/commodity-market-filter-checkboxes", inputs={})
        buttons = text_boxes(action.call(id="elite-dangerous/commodity-market-filter-buttons-text-regions", inputs={}))
        absent = not visible["layoutDetected"] and "APPLY" not in buttons and "CANCEL" not in buttons
        if absent:
            if last_absent != None and visible["capturedAt"] != last_absent:
                return
            last_absent = visible["capturedAt"]
        else:
            last_absent = None
        task.sleep(milliseconds=POLL_MS)
    fail("Filters overlay remained visible after Apply")

def main(ctx):
    profile = ctx.inputs["profile"]
    station = normalize(ctx.inputs["stationName"])
    cargo_only = profile == "SELL_SINGLE_CARGO"
    mode = "SELL" if cargo_only else "BUY"
    initial = wait_market(profile, station)
    header_count = initial["count"]
    click_count = 0
    if initial["mode"] != mode:
        click("SELECTING_MODE", profile, MODE_TILES[mode])
        click_count += 1
        header_count += wait_market(profile, station, mode)["count"]
    click("OPENING_FILTERS", profile, FILTER_ICON)
    click_count += 1
    wait_filters_open()
    reset_button = "CLEARFILTERS" if cargo_only else "RESETFILTERS"
    click("RESETTING_FILTERS", profile, wait_filter_button(profile, reset_button))
    click_count += 1
    if cargo_only:
        wait_filters(profile, [False, False, False, False])
        click("SELECTING_CARGO", profile, CARGO_CHECKBOX)
        click_count += 1
        wait_filters(profile, [True, False, False, False])
    else:
        wait_filters(profile, [True, True, True, True])
    click("APPLYING_FILTERS", profile, wait_filter_button(profile, "APPLY"))
    click_count += 1

    # A readable mode header can also occur behind the dialog. Prove dismissal
    # with the Filters footer as well as the prepared market header.
    wait_filters_closed()
    final = wait_market(profile, station, mode, require_all_goods=not cargo_only)
    return {
        "schemaVersion": 1, "task": "SET_COMMODITY_MARKET_VIEW", "completed": True,
        "profile": profile, "filtersConfirmed": True, "modeConfirmed": True,
        "initialMode": initial["mode"], "finalMode": final["mode"],
        "headerObservationCount": header_count + final["count"], "clickCount": click_count,
    }
