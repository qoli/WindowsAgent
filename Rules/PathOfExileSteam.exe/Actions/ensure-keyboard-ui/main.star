def observe(pid, expected="", after="", switching=False):
    inputs = {"verifyPanel": expected} if expected and not switching else {}
    if switching or expected == "CHARACTER":
        p = action.call(id="poe2/snapshot-panel", inputs=inputs)
    else:
        p = action.call(id="poe2/observe-ui", inputs={"expectedProcessId": pid})
    if p["processId"] != pid:
        fail("SNAPSHOT_PID_CHANGED")
    if not p["capturedAt"].endswith("Z") or (after and p.get("titleAt", p["capturedAt"])[:-1] <= after[:-1]):
        fail("SNAPSHOT_STALE_FRAME")
    if switching and p["panel"] in ["HUD", "UNKNOWN"]:
        return p
    if p["panel"] in ["UNKNOWN", "INVENTORY"] or (expected and p["panel"] != expected):
        fail("SNAPSHOT_PANEL_MISMATCH: expected %s, observed %s" % (expected, p["panel"]))
    if p["inputMode"] != "KEYBOARD" and (expected or p["panel"] != "HUD" or p["inputMode"] != "CONTROLLER"):
        fail("KEYBOARD_UI_UNVERIFIED")
    return p

def report(p, key, waiting=False):
    stream.emit(type="action.poe2.keyboard-ui", payload={
        "panel": p["panel"], "inputMode": p["inputMode"], "command": key, "capturedAt": p["capturedAt"],
        "waitingForCharacter": waiting, "elapsedMs": task.elapsed_milliseconds(),
    })

def change(p, key, target):
    report(p, key)
    action.call(id="poe2/snapshot-key", inputs={"key": key})
    if p["inputMode"] != "CONTROLLER":
        task.sleep(milliseconds=350)
        return observe(p["processId"], target, p["capturedAt"])

    # A controller switch can hide the entire HUD for several seconds.
    # Only observe while it rebuilds. Never toggle C a second time here.
    deadline = task.elapsed_milliseconds()+15000
    for i in range(30):
        task.sleep(milliseconds=750 if i == 0 else 500)
        if task.elapsed_milliseconds() >= deadline:
            break
        p = observe(p["processId"], target, p["capturedAt"], switching=True)
        if task.elapsed_milliseconds() >= deadline:
            break
        if p["panel"] == target:
            return p
        report(p, "NONE", waiting=True)
    fail("SNAPSHOT_PANEL_MISMATCH: controller switch timed out waiting for CHARACTER, last %s/%s" % (p["panel"], p["inputMode"]))

def main(ctx):
    pid = ctx.inputs["expectedProcessId"]
    sheet = ctx.inputs.get("openCharacter", False)
    p = observe(pid)
    initial = p["inputMode"]
    if sheet and p["panel"] == "STASH":
        report(p, "ESCAPE")
        p = action.call(id="poe2/close-panel", inputs={"expectedProcessId": pid, "panel": "STASH", "after": p["capturedAt"]})
        if p["inputMode"] != "KEYBOARD":
            fail("KEYBOARD_UI_UNVERIFIED")
    if p["panel"] == "HUD" and (sheet or initial == "CONTROLLER"):
        # The same key switches input mode and opens the sheet for capture.
        p = change(p, "C", "CHARACTER")
        if not sheet:
            p = change(p, "C", "HUD")
    report(p, "NONE")
    return {"source": "resident-wgc", "processId": pid, "capturedAt": p["capturedAt"],
            "initialMode": initial, "inputMode": p["inputMode"], "panel": p["panel"]}
