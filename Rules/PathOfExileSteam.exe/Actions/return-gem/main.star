# Return one explicitly identified inventory gem. A gem tab may reorder on
# insertion, so compare the full multiset of headers instead of a guessed cell.
X = [1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503]
Y = [823, 893, 963, 1033, 1103]
CLASSES = {"SKILL": "未切割的技能寶石", "SUPPORT": "未切割的輔助寶石", "SPIRIT": "未切割的精魂寶石"}

def elapsed():
    ms = task.elapsed_milliseconds()
    if ms >= 120000:
        fail("RETURN_DEADLINE")
    return ms

def event(state, phase):
    stream.emit(type="action.poe2.return", payload={
        "phase": phase, "row": state["row"], "column": state["col"],
        "capturedAt": state["stamp"], "elapsedMs": elapsed(),
    })

def fresh(state, obs, times):
    elapsed()
    if obs["processId"] != state["pid"]:
        fail("RETURN_PID_CHANGED")
    if not times or not times[0].endswith("Z") or times[0][:-1] <= state["stamp"][:-1] or not times[-1].endswith("Z") or times[-1][:-1] < times[0][:-1]:
        fail("RETURN_STALE_FRAME")
    state["stamp"] = times[-1]

def panel(state):
    p = action.call(id="poe2/snapshot-panel", inputs={"verifyLayout": "GEMS_VISIBLE"})
    fresh(state, p, [p["capturedAt"]])
    if p["panel"] != "STASH" or p["layout"] != "GEMS_VISIBLE" or p["selected"] != state["index"]:
        fail("RETURN_WRONG_TAB")
    if p["tabCount"] != state.get("tabs", p["tabCount"]) or p["tabCount"] < p["selected"]:
        fail("RETURN_TABS_CHANGED")
    state["tabs"] = p["tabCount"]

def bag(state):
    obs = action.call(id="poe2/settled-backpack", inputs={
        "expectedProcessId": state["pid"], "after": state["stamp"],
    })
    fresh(state, obs, [obs["capturedAt"]])
    if "UNKNOWN" in obs["cells"]:
        fail("RETURN_UNCERTAIN_INVENTORY")
    return obs["cells"]

def scan(state, count):
    obs = action.call(id="poe2/stash-scan", inputs={
        "layout": "GEMS_VISIBLE", "mode": "ITEMS", "modifier": state["modifier"],
        "expectedProcessId": state["pid"], "maxProbes": count,
    })
    fresh(state, obs, obs["verifiedTimes"])
    if obs["source"] != "resident-wgc" or obs["result"] != "COMPLETE" or obs["occupied"] != count or obs["copied"] != count:
        fail("RETURN_COUNT_MISMATCH")
    slots = obs["cells"]
    if not slots or len(slots)%12 or len(slots) > 84:
        fail("RETURN_INCOMPLETE_TAB")
    headers, room = [], False
    for i, cell in enumerate(slots):
        if cell["row"] != i//12+1 or cell["column"] != i%12+1 or cell["state"] == "UNKNOWN":
            fail("RETURN_UNCERTAIN_TAB")
        if cell["state"] == "OCCUPIED":
            if cell.get("copy") != "FRESH" or cell.get("width") != 1 or cell.get("height") != 1:
                fail("RETURN_INCOMPLETE_HEADERS")
            h = [cell["itemClass"], cell["rarity"], cell["name"]]
            headers.append(h)
            if h == state["want"] and any([c["state"] == "EMPTY" for c in slots[i//12*12:i//12*12+12]]):
                room = True
    if len(headers) != count:
        fail("RETURN_COUNT_MISMATCH")
    return headers, room

def main(ctx):
    args = ctx.inputs
    row, col = args["inventoryRow"], args["inventoryColumn"]
    pid, count = args["expectedProcessId"], args["expectedCount"]
    dst = (row-1)*12+col-1
    kind = CLASSES[args["kind"]]
    want = [kind, "通貨", "%s（等級 %d）" % (kind, args["level"])]
    state = {"pid": pid, "stamp": "", "index": args["tabIndex"], "modifier": args["modifier"],
             "row": row, "col": col, "want": want}
    point = {"expectedProcessId": pid, "x": X[col-1], "y": Y[row-1]}
    park = {"expectedProcessId": pid, "x": 440, "y": 1136}
    panel(state)
    expected = list(bag(state))
    if expected[dst] != "OCCUPIED":
        fail("RETURN_EMPTY_SOURCE")
    event(state, "SCAN")
    headers, room = scan(state, count)
    if not room:
        fail("RETURN_NO_MATCHING_GROUP_SPACE")
    if bag(state) != expected:
        fail("RETURN_INVENTORY_CHANGED")
    panel(state)
    event(state, "CHECK_SOURCE")
    action.on_failure(id="poe2/stash-move", inputs=park)
    started = elapsed()
    action.call(id="poe2/inventory-move", inputs=point)
    task.sleep(milliseconds=160)
    source = dict(point, modifier=args["modifier"])
    copied = action.call(id="poe2/inventory-copy", inputs=source)
    if copied["status"] != "FRESH" or copied["fields"] != want:
        fail("RETURN_SOURCE_CHANGED")
    apply = args["mode"] == "APPLY"
    if apply:
        event(state, "QUICK_CLICK")
        if elapsed()-started > 1500:
            fail("RETURN_SOURCE_EXPIRED")
        action.clear_on_failure()
        action.call(id="poe2/gem-quick-click", inputs=source)
        expected[dst] = "EMPTY"
    action.call(id="poe2/stash-move", inputs=park)
    task.sleep(milliseconds=180)
    if not apply:
        action.clear_on_failure()
    panel(state)
    if bag(state) != expected:
        fail("RETURN_BAG_DELTA")
    if apply:
        event(state, "CHECK_DELTA")
        after, _ = scan(state, count+1)
        if sorted(headers+[want]) != sorted(after):
            fail("RETURN_STASH_DELTA")
        if bag(state) != expected:
            fail("RETURN_INVENTORY_CHANGED")
        panel(state)
    result = "VERIFIED" if apply else "PLANNED"
    event(state, result)
    return {"processId": pid, "tabIndex": state["index"], "inventoryRow": row, "inventoryColumn": col,
            "kind": args["kind"], "level": args["level"], "mode": args["mode"], "result": result,
            "initialCount": count, "finalCount": count+1 if apply else count,
            "source": "resident-wgc", "verifiedAt": state["stamp"], "elapsedMs": elapsed()}
