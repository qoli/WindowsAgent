def observe(s):
    r = action.call(id="poe2/observe-vendor", inputs={"expectedProcessId": s["pid"], "mode": "PANEL"})
    fresh(s, r)
    return r

def fresh(s, r):
    t = r["capturedAt"]
    first = r.get("titleAt", t)
    if (r["processId"] != s["pid"] or not first.endswith("Z") or not t.endswith("Z") or
        first[:-1] <= s["at"][:-1] or t[:-1] < first[:-1]):
        fail("VENDOR_STALE")
    s["at"] = t

def require_ui(s, expected):
    r = action.call(id="poe2/observe-ui", inputs={"expectedProcessId": s["pid"]})
    fresh(s, r)
    if r["inputMode"] != "KEYBOARD" or r["panel"] != expected:
        fail("VENDOR_UI_CHANGED")

def wait_for(s, states):
    for attempt in range(6):
        task.sleep(milliseconds=150 if not attempt else 330)
        state = observe(s)["state"]
        if state in states:
            return state
    fail("VENDOR_TRANSITION_TIMEOUT")

def event(s, phase):
    stream.emit(type="action.poe2.vendor-trade", payload=dict(phase=phase, capturedAt=s["at"]))

def locate(s, region, words):
    result = action.call(id="poe2/locate-text", inputs=dict(expectedProcessId=s["pid"], region=region, targets=words))
    fresh(s,result)
    if result["region"] != region or result["source"] != "PP-OCRv6/DirectML" or [m["target"] for m in result["matches"]] != words:
        fail("VENDOR_TEXT_SOURCE")
    # Check the whole set before considering absence. Partial dialogue
    # evidence may settle but must never authorize a nameplate click.
    matches = result["matches"]
    for state in ["AMBIGUOUS", "UNCERTAIN"]:
        for match in matches:
            if match["state"] == state:
                fail("VENDOR_"+state+": "+match["target"])
    points = []
    for match in matches:
        if match["state"] == "MISSING":
            continue
        if match["state"] != "FOUND":
            fail("VENDOR_TEXT_SOURCE")
        b = match["box"]
        if b["bottom"]-b["top"] < 12 or b["bottom"]-b["top"] > 54 or b["right"]-b["left"] < 24:
            fail("VENDOR_TEXT_SIZE")
        stream.emit(type="action.poe2.vendor-trade", payload=dict(phase="TEXT",capturedAt=s["at"],
                    region=region,target=match["target"],box=[b[k] for k in ["left","top","right","bottom","x","y"]]))
        points.append((b["x"],b["y"]))
    if not points:
        return None
    return points if len(points) == len(matches) else []

def label(s, for_click=False):
    p = locate(s,"NAMEPLATES",["多里亞尼"])
    if not p:
        return None
    x,y = p[0]
    # Only OPEN clicks this label. The last unclipped native bottom
    # is 334 and the minimum height is 12, so the centre is at most 328.
    if for_click and not (848 <= x and x <= 1360 and 64 <= y and y <= 328):
        fail("VENDOR_LABEL_LAYOUT")
    return p

def dialogue(s, word):
    p = locate(s,"DIALOGUE",["多里亞尼",word])
    if not p:
        return p
    cx,cy = p[0]
    x,y = p[1]
    # The menu translates with the camera. Require the requested line to
    # the right and below its own title, not just inside the click envelope.
    dx,dy = x-cx,y-cy
    if not (1120 <= cx and cx <= 1360 and 490 <= cy and cy <= 660 and
            1424 <= x and x <= 1680 and 735 <= y and y <= 964 and
            220 <= dx and dx <= 400 and 190 <= dy and dy <= 390):
        fail("VENDOR_DIALOGUE_LAYOUT")
    return p

def stable(before, after):
    if not before or not after or any([abs(x-u)>4 or abs(y-v)>4 for (x,y),(u,v) in zip(before,after)]):
        fail("VENDOR_TEXT_MOVED")

def press(s, phase, point):
    event(s, phase)
    action.call(id="poe2/vendor-click", inputs=dict(expectedProcessId=s["pid"],x=point[0]*3//4,y=point[1]*3//4))

def verify_dialogue(s, phase, first=None):
    word = "再會" if phase=="GOODBYE" else "購買或販賣物品"
    for attempt in range(6):
        if first and phase!="CHECK":
            require_ui(s,"HUD")
            if observe(s)["state"] not in ["UNKNOWN","DIALOGUE"]:
                fail("VENDOR_NOT_DIALOGUE")
        else:
            task.sleep(milliseconds=250)
        current = dialogue(s, word)
        if current and first:
            stable(first,current)
            if phase != "CHECK":
                press(s,phase,current[1])
            return
        first = current
    fail("VENDOR_DIALOGUE_MISSING: "+word)

def close_shop(s):
    require_ui(s,"INVENTORY")
    tab = observe(s)["state"]
    if tab not in ["SHOP","BUYBACK"]:
        fail("VENDOR_NOT_OPEN")
    start = task.elapsed_milliseconds()
    if observe(s)["state"] != tab or task.elapsed_milliseconds()-start > 1500:
        fail("VENDOR_CONTROL_CHANGED")
    press(s,"CLOSE",(1268,270))
    goodbye(s)

def goodbye(s):
    verify_dialogue(s,"GOODBYE")
    for attempt in range(3):
        task.sleep(milliseconds=200 if not attempt else 400)
        require_ui(s,"HUD")
        state = observe(s)["state"]
        if state not in ["UNKNOWN","DIALOGUE"]:
            fail("VENDOR_DIALOGUE_REMAINS")
        if state=="DIALOGUE" or dialogue(s,"再會") != None:
            if attempt==2:
                fail("VENDOR_DIALOGUE_REMAINS")
            continue
        if label(s):
            return
    fail("VENDOR_HUD_LABEL_MISSING")

def main(ctx):
    mode = ctx.inputs["mode"]
    s = {"pid":ctx.inputs["expectedProcessId"],"at":ctx.inputs.get("after", "")}
    if mode == "GOODBYE":
        require_ui(s,"HUD")
        if observe(s)["state"] not in ["UNKNOWN","DIALOGUE"]:
            fail("VENDOR_NOT_DIALOGUE")
        goodbye(s)
        state = "HUD"
    elif mode == "CHECK":
        verify_dialogue(s,"CHECK")
        state = "DIALOGUE"
    elif mode == "OPEN":
        require_ui(s,"HUD")
        panel = observe(s)["state"]
        if panel in ["SHOP","BUYBACK"]:
            fail("VENDOR_ALREADY_OPEN")
        first = dialogue(s,"購買或販賣物品")
        if first == None and panel != "DIALOGUE":
            initial = label(s, for_click=True)
            if not initial:
                fail("VENDOR_NO_LABEL")
            require_ui(s,"HUD")
            latest = label(s, for_click=True)
            stable(initial, latest)
            press(s,"LABEL",latest[0])
        verify_dialogue(s,"TRADE",first)
        wait_for(s,["SHOP"])
        require_ui(s,"INVENTORY")
        if observe(s)["state"] != "SHOP":
            fail("VENDOR_NOT_OPEN")
        state = "SHOP"
    else:
        close_shop(s)
        state = "HUD"
    event(s,"VERIFIED")
    return dict(mode=mode,state=state,source="resident-wgc",processId=s["pid"],verifiedAt=s["at"])
