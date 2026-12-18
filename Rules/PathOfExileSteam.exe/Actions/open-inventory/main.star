def main(ctx):
    p = action.call(id="poe2/observe-ui", inputs=ctx.inputs)
    if p["processId"] != ctx.inputs["expectedProcessId"] or not p["capturedAt"].endswith("Z"):
        fail("INVENTORY_START_MISMATCH")
    if p["inputMode"] != "KEYBOARD" or p["panel"] not in ["HUD", "INVENTORY"]:
        fail("INVENTORY_START_MISMATCH")
    key = "NONE" if p["panel"] == "INVENTORY" else "I"
    stream.emit(type="action.poe2.open-inventory", payload={
        "command": key, "panel": p["panel"], "capturedAt": p["capturedAt"],
    })
    if key == "NONE":
        return p
    action.call(id="poe2/snapshot-key", inputs={"key": key})
    for attempt, delay in enumerate([350, 160, 160]):
        task.sleep(milliseconds=delay)
        after = action.call(id="poe2/observe-ui", inputs=ctx.inputs)
        title = after.get("titleAt", "")
        stamp = after["capturedAt"]
        if (after["processId"] != p["processId"] or after["inputMode"] != "KEYBOARD" or
            not title.endswith("Z") or not stamp.endswith("Z") or
            title[:-1] <= p["capturedAt"][:-1] or stamp[:-1] < title[:-1]):
            fail("INVENTORY_NOT_VERIFIED")
        if after["panel"] == "INVENTORY":
            return after
        if after["panel"] != "HUD":
            fail("INVENTORY_NOT_VERIFIED")
        p = after
        if attempt < 2:
            stream.emit(type="action.poe2.open-inventory", payload={
                "command": "SETTLE", "panel": p["panel"], "capturedAt": stamp,
            })
    fail("INVENTORY_NOT_VERIFIED")
