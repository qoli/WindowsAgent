def main(ctx):
    inputs = {"expectedProcessId": ctx.inputs["expectedProcessId"]}
    p = action.call(id="poe2/observe-ui", inputs=inputs)
    if p["panel"] != ctx.inputs["panel"] or p["inputMode"] == "UNKNOWN":
        fail("CLOSE_PANEL_MISMATCH")
    if "after" in ctx.inputs and p.get("titleAt", p["capturedAt"])[:-1] <= ctx.inputs["after"][:-1]:
        fail("SNAPSHOT_STALE_FRAME")
    key = "C" if p["panel"] == "CHARACTER" else "ESCAPE"
    stream.emit(type="action.poe2.close-panel", payload={
        "command": key, "panel": p["panel"], "capturedAt": p["capturedAt"],
    })
    action.call(id="poe2/snapshot-key", inputs={"key": key})
    task.sleep(milliseconds=750 if p["inputMode"] == "CONTROLLER" else 150)
    stamp = p["capturedAt"]
    for attempt in range(3):
        if attempt:
            task.sleep(milliseconds=200 if p["inputMode"] == "CONTROLLER" else 300)
        after = action.call(id="poe2/observe-ui", inputs=inputs)
        if after["processId"] != inputs["expectedProcessId"] or after.get("titleAt", after["capturedAt"])[:-1] <= stamp[:-1]:
            fail("SNAPSHOT_STALE_FRAME")
        if after["panel"] == "HUD" and after["inputMode"] != "UNKNOWN":
            return after
        if after["panel"] != p["panel"] or after["inputMode"] != p["inputMode"]:
            break
        stamp = after["capturedAt"]
    fail("SNAPSHOT_PANEL_MISMATCH: expected fresh HUD")
