def panel(args, index, after="", layout=""):
    inputs = {"expectedTab": {"index": index, "count": args["tabCount"]}}
    if layout in ["CURRENCY", "GEMS_VISIBLE", "FRAGMENTS", "SOCKETABLES", "WAYSTONES"]:
        inputs["verifyLayout"] = layout
    p = action.call(id="poe2/snapshot-panel", inputs=inputs)
    if p["processId"] != args["expectedProcessId"]:
        fail("SNAPSHOT_PID_CHANGED")
    if not p["capturedAt"].endswith("Z") or (after and p["capturedAt"][:-1] <= after[:-1]):
        fail("SNAPSHOT_STALE_FRAME")
    if p["panel"] != "STASH" or p["inputMode"] != "KEYBOARD":
        fail("SNAPSHOT_PANEL_MISMATCH")
    if p["tabCount"] != args["tabCount"] or p["selected"] != index:
        fail("SNAPSHOT_TAB_CHANGED")
    if layout and layout != p["layout"]:
        fail("SNAPSHOT_LAYOUT_CHANGED")
    return dict(p, source="resident-wgc")

def report(p, key):
    stream.emit(type="action.poe2.select-stash-tab", payload={
        "command": key, "capturedAt": p["capturedAt"], "panel": p["panel"],
    })

def main(ctx):
    args = ctx.inputs
    index, initial = args["tabIndex"], args["expectedTab"]
    if max(index, initial) > args["tabCount"]:
        fail("SNAPSHOT_TAB_RANGE")
    p = panel(args, initial, args.get("after", ""), args.get("expectedLayout", ""))
    if index == initial:
        report(p, "NONE")
        return p
    if abs(index-initial) > 1:
        report(p, "TAB")
        center = 139+(index-1)*63//2
        pid = p["processId"]
        action.call(id="poe2/stash-section-click", inputs={"expectedProcessId": pid, "x": 756, "y": (center*3+2)//4})
        action.call(id="poe2/stash-move", inputs={"expectedProcessId": pid, "x": 440, "y": 1136})
        task.sleep(milliseconds=100)
    else:
        key = "RIGHT" if index > initial else "LEFT"
        report(p, key)
        action.call(id="poe2/snapshot-key", inputs={"key": key})
        task.sleep(milliseconds=260)
    p = panel(args, index, p["capturedAt"])
    if p["layout"] == "UNSUPPORTED":
        report(p, "SETTLE")
        task.sleep(milliseconds=160)
        p = panel(args, index, p["capturedAt"])
    return p
