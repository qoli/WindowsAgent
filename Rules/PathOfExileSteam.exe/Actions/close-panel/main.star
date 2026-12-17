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
    task.sleep(milliseconds=750 if p["inputMode"] == "CONTROLLER" else 350)
    after = action.call(id="poe2/observe-ui", inputs=inputs)
    if after["panel"] != "HUD" or after["inputMode"] == "UNKNOWN" or after["titleAt"][:-1] <= p["capturedAt"][:-1]:
        fail("SNAPSHOT_PANEL_MISMATCH: expected fresh HUD")
    return after
