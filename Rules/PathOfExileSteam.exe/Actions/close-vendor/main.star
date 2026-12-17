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

def event(s, phase):
    stream.emit(type="action.poe2.close-vendor", payload=dict(phase=phase, capturedAt=s["at"], gold=0, price=0))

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

def main(ctx):
    s = {"pid":ctx.inputs["expectedProcessId"],"at":""}
    require_ui(s, "INVENTORY")
    tab = observe(s)["state"]
    if tab not in ["SHOP","BUYBACK"]:
        fail("VENDOR_NOT_OPEN")
    start = task.elapsed_milliseconds()
    if observe(s)["state"] != tab or task.elapsed_milliseconds()-start > 1500:
        fail("VENDOR_CONTROL_CHANGED")
    event(s, "CLOSE")
    action.call(id="poe2/vendor-click", inputs=dict(expectedProcessId=s["pid"],x=951,y=202))
    first = None
    dismissed = False
    for attempt in range(6):
        task.sleep(milliseconds=300)
        current = dialogue(s)
        if current and first:
            x,y = current["再會"]
            if abs(x-first[0])>3 or abs(y-first[1])>3:
                fail("VENDOR_DIALOGUE_MOVED")
            event(s, "GOODBYE")
            action.call(id="poe2/vendor-click", inputs=dict(expectedProcessId=s["pid"],x=x*3//4,y=y*3//4))
            dismissed = True
            break
        first = current["再會"] if current else None
    if not dismissed:
        fail("VENDOR_DIALOGUE_MISSING")
    task.sleep(milliseconds=600)
    for attempt in range(3):
        if attempt:
            task.sleep(milliseconds=200)
        require_ui(s,"HUD")
        state = observe(s)["state"]
        if state not in ["UNKNOWN","DIALOGUE"]:
            fail("VENDOR_DIALOGUE_REMAINS")
        if state == "DIALOGUE" or dialogue(s):
            if attempt == 2:
                fail("VENDOR_DIALOGUE_REMAINS")
            continue
        if observe(s,"LABEL")["state"] == "LABEL":
            break
        if attempt == 2:
            fail("VENDOR_HUD_LABEL_MISSING")
    event(s,"VERIFIED")
    return dict(mode="CLOSE",state="HUD",processId=s["pid"],source="resident-wgc",verifiedAt=s["at"])
