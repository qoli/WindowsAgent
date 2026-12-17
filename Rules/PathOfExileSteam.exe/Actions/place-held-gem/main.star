X = [1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503]
Y = [823, 893, 963, 1033, 1103]
CLICK_Y = [617, 670, 722, 775, 827]
CLICK_X = [1298, 1351, 1403, 1456, 1509, 1562, 1614, 1666, 1720, 1772, 1825, 1877]
CLASSES = {"SKILL": "未切割的技能寶石", "SUPPORT": "未切割的輔助寶石", "SPIRIT": "未切割的精魂寶石"}

def elapsed():
    ms = task.elapsed_milliseconds()
    if ms >= 20000:
        fail("PLACEMENT_DEADLINE")
    return ms

def event(state, phase, obs={}):
    stream.emit(type="action.poe2.placement", payload={
        "phase": phase, "row": state["row"], "column": state["column"], "capturedAt": state["stamp"],
        "green": obs.get("green", 0), "quadrants": obs.get("quadrants", 0),
        "lit": obs.get("lit", 0), "elapsedMs": elapsed(),
    })

def fresh(state, obs, stamp):
    elapsed()
    if obs["processId"] != state["pid"] or not stamp.endswith("Z") or stamp[:-1] <= state["stamp"][:-1]:
        fail("PLACEMENT_CHANGED_FRAME")
    state["stamp"] = stamp

def panel(state):
    inputs = {"verifyLayout": "GEMS_VISIBLE"}
    if state.get("paged"):
        inputs.update(gemViewport=True, expectedTab={"index": state["index"], "count": state["tabs"]})
    p = action.call(id="poe2/snapshot-panel", inputs=inputs)
    fresh(state, p, p["capturedAt"])
    if p["panel"] != "STASH" or p["layout"] != "GEMS_VISIBLE" or p["selected"] != state["index"] or p["tabCount"] != state.get("tabs", p["tabCount"]):
        fail("PLACEMENT_WRONG_TAB")
    state["tabs"] = p["tabCount"]

def bag(state):
    obs = action.call(id="poe2/inventory-grid", inputs={"layout": "KEYBOARD"})
    if obs["source"] != "resident-wgc" or obs["times"][0][:-1] <= state["stamp"][:-1]:
        fail("PLACEMENT_STALE_SWEEP")
    fresh(state, obs, obs["times"][-1])
    if len(obs["cells"]) != 60 or "UNKNOWN" in obs["cells"]:
        fail("PLACEMENT_BAG_UNCERTAIN")
    return obs["cells"]

def preview(state):
    for _ in range(3):
        task.sleep(milliseconds=120)
        obs = action.call(id="poe2/gem-placement", inputs={"row": state["row"], "column": state["column"]})
        fresh(state, obs, obs["capturedAt"])
        if obs["row"] != state["row"] or obs["column"] != state["column"] or obs["source"] != "resident-wgc":
            fail("PLACEMENT_TARGET")
        if obs["highlight"]:
            return obs
        event(state, "WAIT_PREVIEW", obs)
    fail("WITHDRAW_NO_PREVIEW: inspect cursor before resuming")

def move(point):
    action.call(id="poe2/inventory-move", inputs=point)
    task.sleep(milliseconds=180)

def main(ctx):
    args = ctx.inputs
    row, col, pid = args.get("inventoryRow", 5), args["inventoryColumn"], args["expectedProcessId"]
    state = {"pid": pid, "index": args["tabIndex"], "row": row, "column": col, "stamp": ""}
    target = {"expectedProcessId": pid, "x": X[col-1], "y": Y[row-1]}
    footer = {"expectedProcessId": pid, "x": 2170, "y": 1170}
    dst = (row-1)*12+col-1
    if "tabCount" in args:
        state.update(paged=True, tabs=args["tabCount"])
    panel(state)
    move(target)
    held = preview(state)
    event(state, "HELD", held)
    # A carried 64px icon at (2170,1170) covers the lower inventory rail.
    # Use the stash footer only for this no-click vacancy observation.
    action.call(id="poe2/stash-move", inputs={"expectedProcessId": pid, "x": 440, "y": 1136})
    task.sleep(milliseconds=180)
    expected = list(bag(state))
    if expected[dst] != "EMPTY":
        fail("PLACEMENT_NOT_VACANT")
    event(state, "EMPTY")
    panel(state)
    move(target)
    ready = preview(state)
    if any([held[k] != ready[k] for k in ["green", "quadrants", "lit"]]):
        fail("PLACEMENT_PREVIEW_CHANGED")
    event(state, "PLACE", ready)
    action.call(id="poe2/gem-drop", inputs={"expectedProcessId": pid, "x": CLICK_X[col-1], "y": CLICK_Y[row-1]})
    move(footer)
    expected[dst] = "OCCUPIED"
    if bag(state) != expected:
        fail("WITHDRAW_BAG_DELTA: inspect cursor before resuming")
    event(state, "CHECK_BAG")
    panel(state)
    move(target)
    copied = action.call(id="poe2/inventory-copy", inputs=dict(target, modifier=args["modifier"]))
    if args["kind"] == "CUT_SUPPORT":
        expected_header = ["輔助寶石", "寶石", args["name"]]
    else:
        kind = CLASSES[args["kind"]]
        expected_header = [kind, "通貨", "%s（等級 %d）" % (kind, args["level"])]
    if copied["status"] != "FRESH" or copied["fields"] != expected_header:
        fail("WITHDRAW_DESTINATION_MISMATCH")
    move(footer)
    if bag(state) != expected:
        fail("PLACEMENT_BAG_CHANGED")
    panel(state)
    event(state, "VERIFIED")
    result = {"processId": pid, "tabIndex": args["tabIndex"], "inventoryRow": row, "inventoryColumn": col,
            "kind": args["kind"], "result": "VERIFIED",
            "verifiedAt": state["stamp"], "source": "resident-wgc", "elapsedMs": elapsed()}
    key = "name" if args["kind"] == "CUT_SUPPORT" else "level"
    result[key] = args[key]
    return result
