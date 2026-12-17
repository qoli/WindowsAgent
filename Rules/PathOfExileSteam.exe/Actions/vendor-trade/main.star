def observe(s, mode="PANEL"):
    r = action.call(id="poe2/observe-vendor", inputs={"expectedProcessId": s["pid"], "mode": mode})
    fresh(s, r)
    return r

def fresh(s, r):
    t = r["capturedAt"]
    if r["processId"] != s["pid"] or not t.endswith("Z") or r.get("titleAt", t)[:-1] <= s["at"][:-1]:
        fail("VENDOR_STALE")
    s["at"] = t

def require_ui(s, expected):
    r = action.call(id="poe2/observe-ui", inputs={"expectedProcessId": s["pid"]})
    fresh(s, r)
    if r["inputMode"] != "KEYBOARD" or r["panel"] != expected:
        fail("VENDOR_UI_CHANGED")

def wait_for(s, states):
    for attempt in range(6):
        task.sleep(milliseconds=300)
        state = observe(s)["state"]
        if state in states:
            return state
    fail("VENDOR_TRANSITION_TIMEOUT")

def event(s, phase):
    stream.emit(type="action.poe2.vendor-trade", payload=dict(phase=phase, capturedAt=s["at"], gold=0, price=0))

def click(s, phase, x, y, expected):
    start = task.elapsed_milliseconds()
    r = observe(s, "LABEL" if phase == "LABEL" else "PANEL")
    if r["state"] != expected or task.elapsed_milliseconds()-start > 1500:
        fail("VENDOR_CONTROL_CHANGED")
    if phase == "LABEL" and (x,y) != (r["x"],r["y"]):
        fail("VENDOR_LABEL_MOVED")
    event(s, phase)
    action.call(id="poe2/vendor-click", inputs=dict(expectedProcessId=s["pid"], x=x*3//4, y=y*3//4))

def main(ctx):
    mode = ctx.inputs["mode"]
    s = {"pid": ctx.inputs["expectedProcessId"], "at": ""}
    if mode == "OPEN":
        require_ui(s, "HUD")
        if observe(s)["state"] != "UNKNOWN":
            fail("VENDOR_ALREADY_OPEN")
        point = observe(s, "LABEL")
        if point["state"] != "LABEL":
            fail("VENDOR_NO_LABEL")
        require_ui(s, "HUD")
        click(s, "LABEL", point["x"], point["y"], "LABEL")
        wait_for(s, ["DIALOGUE"])
        click(s, "TRADE", 1496, 808, "DIALOGUE")
        wait_for(s, ["SHOP"])
        require_ui(s, "INVENTORY")
        if observe(s)["state"] != "SHOP":
            fail("VENDOR_NOT_OPEN")
        state = "SHOP"
    else:
        require_ui(s, "INVENTORY")
        tab = observe(s)["state"]
        if tab not in ["SHOP", "BUYBACK"]:
            fail("VENDOR_NOT_OPEN")
        click(s, "CLOSE", 1268, 270, tab)
        wait_for(s, ["DIALOGUE"])
        click(s, "GOODBYE", 1550, 872, "DIALOGUE")
        task.sleep(milliseconds=600)
        require_ui(s, "HUD")
        if observe(s)["state"] != "UNKNOWN" or observe(s, "LABEL")["state"] != "LABEL":
            fail("VENDOR_NOT_CLOSED")
        state = "HUD"
    event(s, "VERIFIED")
    return dict(mode=mode, state=state, source="resident-wgc", processId=s["pid"], verifiedAt=s["at"])
