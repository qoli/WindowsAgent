def main(ctx):
    p = action.call(id="poe2/observe-ui", inputs=ctx.inputs)
    if p["inputMode"] != "KEYBOARD" or p["panel"] not in ["HUD", "INVENTORY"]:
        fail("INVENTORY_START_MISMATCH")
    key = "NONE" if p["panel"] == "INVENTORY" else "I"
    stream.emit(type="action.poe2.open-inventory", payload={
        "command": key, "panel": p["panel"], "capturedAt": p["capturedAt"],
    })
    if key == "NONE":
        return p
    action.call(id="poe2/snapshot-key", inputs={"key": key})
    task.sleep(milliseconds=350)
    after = action.call(id="poe2/observe-ui", inputs=ctx.inputs)
    if after["panel"] != "INVENTORY" or after["inputMode"] != "KEYBOARD" or after["titleAt"][:-1] <= p["capturedAt"][:-1]:
        fail("INVENTORY_NOT_VERIFIED")
    return after
