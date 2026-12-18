def main(ctx):
    pid = ctx.inputs["expectedProcessId"]
    p = action.call(id="poe2/snapshot-panel", inputs={"verifyPanel":"HUD"} if ctx.inputs.get("verifyHUD") else {})
    if p["processId"] != pid:
        fail("SNAPSHOT_PID_CHANGED")
    if not p["capturedAt"].endswith("Z"):
        fail("SNAPSHOT_STALE_FRAME")
    p = dict(p, source="resident-wgc")
    if p["panel"] in ["STASH", "CHARACTER"]:
        return p
    rails = action.call(id="poe2/inventory-grid", inputs=dict(layout="PROBE", expectedProcessId=pid))
    if rails["processId"] != pid:
        fail("SNAPSHOT_PID_CHANGED")
    stamp = rails["capturedAt"]
    if not stamp.endswith("Z") or stamp[:-1] < p["capturedAt"][:-1]:
        fail("SNAPSHOT_STALE_FRAME")
    p = dict(p, titleAt=p["capturedAt"], capturedAt=stamp)
    mode = rails["rail"]
    if mode == "NONE":
        return p
    if mode == "AMBIGUOUS" or p["inputMode"] not in [mode, "UNKNOWN"]:
        return dict(p, panel="UNKNOWN", inputMode="UNKNOWN")
    return dict(p, panel="INVENTORY", inputMode=mode)
