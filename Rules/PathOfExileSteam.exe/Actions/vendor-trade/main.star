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

def dialogue(s):
    data = action.call(id="poe2/vendor-dialogue", inputs={})
    e, m = data["evidence"], data["models"]
    f = e["frame"]
    if (f["foreground"]["executableName"].lower() != "pathofexilesteam.exe" or
        (f["width"],f["height"]) != (2560,1440) or (e["image"]["width"],e["image"]["height"]) != (544,480) or
        m["provider"] != "DirectML" or m["adapterIndex"] != 0 or
        m["detectionArtifactId"] != "ppocrv6-small-det-onnx-official" or
        m["recognitionArtifactId"] != "ppocrv6-small-rec-onnx-official-w480"):
        fail("VENDOR_OCR_SOURCE")
    fresh(s, dict(processId=f["foreground"]["processId"], capturedAt=e["capturedAt"]))
    names = [r for r in data["regions"] if r["text"].strip().replace(" ", "") == "多里亞尼"]
    if not names:
        return None
    if len(names) != 1 or names[0]["recognitionConfidence"] < 0.85 or names[0]["detectionConfidence"] < 0.65:
        fail("VENDOR_DIALOGUE_UNCERTAIN")
    xs = [p["x"] for p in names[0]["points"]]
    ys = [p["y"] for p in names[0]["points"]]
    cx,cy = 1080+int((min(xs)+max(xs))/2),480+int((min(ys)+max(ys))/2)
    if (min(xs)<0 or max(xs)>544 or min(ys)<0 or max(ys)>480 or max(ys)-min(ys)<14 or max(ys)-min(ys)>48 or
        cx<1140 or cx>1260 or cy<480 or cy>600):
        fail("VENDOR_DIALOGUE_BOX")
    start = task.elapsed_milliseconds()
    r = action.call(id="poe2/observe-vendor", inputs=dict(expectedProcessId=s["pid"],mode="ANCHOR",anchorX=cx,anchorY=cy))
    fresh(s,r)
    if task.elapsed_milliseconds()-start > 1500:
        fail("VENDOR_ANCHOR_TIMEOUT")
    if r["state"] != "DIALOGUE":
        return None
    x,y = r["x"],r["y"]
    if abs(x-cx-278)>8 or abs(y-cy-282)>9 or x<1424 or y<736:
        fail("VENDOR_DIALOGUE_LAYOUT")
    return {"購買或販賣物品":(x,y),"再會":(x+54,y+64)}

def verify_dialogue(s, phase):
    first = None
    for attempt in range(6):
        task.sleep(milliseconds=300)
        current = dialogue(s)
        if current and first:
            for word in current:
                if any([abs(current[word][i]-first[word][i])>3 for i in [0,1]]):
                    fail("VENDOR_DIALOGUE_MOVED")
            if phase != "CHECK":
                x,y = current["購買或販賣物品" if phase=="TRADE" else "再會"]
                event(s, phase)
                action.call(id="poe2/vendor-click", inputs=dict(expectedProcessId=s["pid"], x=x*3//4, y=y*3//4))
            return
        first = current
    fail("VENDOR_DIALOGUE_MISSING")

def main(ctx):
    mode = ctx.inputs["mode"]
    s = {"pid": ctx.inputs["expectedProcessId"], "at": ""}
    if mode == "CHECK":
        verify_dialogue(s, "CHECK")
        state = "DIALOGUE"
    elif mode == "OPEN":
        require_ui(s, "HUD")
        if observe(s)["state"] in ["SHOP","BUYBACK"]:
            fail("VENDOR_ALREADY_OPEN")
        if not dialogue(s):
            point = observe(s, "LABEL")
            if point["state"] != "LABEL":
                fail("VENDOR_NO_LABEL")
            require_ui(s, "HUD")
            click(s, "LABEL", point["x"], point["y"], "LABEL")
        verify_dialogue(s, "TRADE")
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
        verify_dialogue(s, "GOODBYE")
        task.sleep(milliseconds=600)
        require_ui(s, "HUD")
        if observe(s)["state"] != "UNKNOWN" or dialogue(s) or observe(s, "LABEL")["state"] != "LABEL":
            fail("VENDOR_NOT_CLOSED")
        state = "HUD"
    event(s, "VERIFIED")
    return dict(mode=mode, state=state, source="resident-wgc", processId=s["pid"], verifiedAt=s["at"])
