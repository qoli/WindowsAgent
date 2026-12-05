def main(ctx):
    cockpit = action.call(id="elite-dangerous/cockpit-hud-presence", inputs={})
    if cockpit["cockpitHud"]["state"] != "PRESENT":
        return False

    attempt = action.try_call(id="elite-dangerous/compass", inputs={})
    if not attempt["ok"]:
        if attempt["errorCode"] == "COMPASS_NOT_VISIBLE":
            return False
        fail(attempt["error"])

    target = attempt["output"]["target"]
    if not target["detected"] or target["presentation"] not in ["SOLID", "HOLLOW"]:
        return False
    x = target["referenceX"]
    y = target["referenceY"]
    region = ctx.inputs
    return (
        x != None and y != None and
        region["x1"] <= x and x < region["x2"] and
        region["y1"] <= y and y < region["y2"]
    )
