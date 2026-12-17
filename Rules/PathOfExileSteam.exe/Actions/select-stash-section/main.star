HEADERS = {
    "FRAGMENTS": [(164, 163), (333, 163), (503, 163)],
    "SOCKETABLES": [(209, 158), (271, 158), (334, 158), (396, 158), (457, 158)],
}

def panel(args, after):
    p = action.call(id="poe2/snapshot-panel", inputs={
        "expectedTab": {"index": args["expectedTab"], "count": args["tabCount"]},
        "verifyLayout": args["layout"],
    })
    if p["processId"] != args["expectedProcessId"]:
        fail("SNAPSHOT_PID_CHANGED")
    if not p["capturedAt"].endswith("Z") or (after and p["capturedAt"][:-1] <= after[:-1]):
        fail("SNAPSHOT_STALE_FRAME")
    if (p["panel"] != "STASH" or p["inputMode"] != "KEYBOARD" or
        p["selected"] != args["expectedTab"] or p["tabCount"] != args["tabCount"]):
        fail("SNAPSHOT_TAB_CHANGED")
    if p["layout"] != args["layout"] or p["section"] < 1 or p["section"] > len(HEADERS[args["layout"]]):
        fail("SNAPSHOT_MISSING_SECTION")
    return dict(p, source="resident-wgc")

def main(ctx):
    args = ctx.inputs
    section = args["section"]
    if section > len(HEADERS[args["layout"]]) or args["expectedTab"] > args["tabCount"]:
        fail("SNAPSHOT_SECTION_RANGE")
    p = panel(args, args.get("after", ""))
    same = p["section"] == section
    stream.emit(type="action.poe2.select-stash-section", payload={
        "command": "NONE" if same else "SECTION", "capturedAt": p["capturedAt"], "panel": p["panel"],
    })
    if same:
        return p
    x, y = HEADERS[p["layout"]][section-1]
    pid = p["processId"]
    action.call(id="poe2/stash-section-click", inputs={"expectedProcessId": pid, "x": x, "y": y})
    action.call(id="poe2/stash-move", inputs={"expectedProcessId": pid, "x": 440, "y": 1136})
    task.sleep(milliseconds=100)
    current = panel(args, p["capturedAt"])
    if current["section"] != section:
        fail("SNAPSHOT_WRONG_SECTION")
    return current
