BAG_X = [1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503]
BAG_Y = [823, 893, 963, 1033, 1103]

def advance(s, obs, stamp):
    if obs["processId"] != s["pid"] or not stamp.endswith("Z") or stamp[:-1] <= s["at"][:-1]:
        fail("CHECK_ITEM_STALE")
    s["at"] = stamp

def panel(s, phase):
    a = s["args"]
    p = action.call(id="poe2/snapshot-panel", inputs=dict(verifyLayout=a["layout"],
        expectedTab=dict(index=a["tabIndex"], count=a["tabCount"])))
    advance(s, p, p["capturedAt"])
    if (p["panel"] != "STASH" or p["inputMode"] != "KEYBOARD" or p["layout"] != a["layout"] or
        p["selected"] != a["tabIndex"] or p["tabCount"] != a["tabCount"]):
        fail("CHECK_ITEM_PAGE")
    stream.emit(type="action.poe2.check-item", payload=dict(phase=phase, capturedAt=s["at"]))

def observe(s):
    a = s["args"]
    r, c = a["row"]-1, a["column"]-1
    bag = a["side"] == "BACKPACK"
    if bag:
        obs = action.call(id="poe2/inventory-grid", inputs=dict(
            layout="KEYBOARD_FRAME", expectedProcessId=s["pid"], after=s["at"]))
    else:
        layout = "NORMAL" if s["size"] == 12 else ("QUAD_TOP" if r < 12 else "QUAD_BOTTOM")
        obs = action.call(id="poe2/stash-grid", inputs=dict(layout=layout))
    if obs["source"] != "resident-wgc" or len(obs["times"]) != 1 or (bag and len(obs["cells"]) != 60):
        fail("CHECK_ITEM_SWEEP")
    for stamp in obs["times"]:
        advance(s, obs, stamp)
    if bag:
        return obs["cells"][12*r+c], dict(expectedProcessId=s["pid"], x=BAG_X[c], y=BAG_Y[r])
    slot = obs["cells"][s["size"]*(r%12)+c]
    pitch = 840//s["size"]
    x, y = 23+pitch//2+c*pitch, 168+(pitch+1)//2+r*pitch
    if (slot["row"], slot["column"], slot["x"], slot["y"]) != (r+1, c+1, x, y):
        fail("CHECK_ITEM_GEOMETRY")
    return slot["state"], dict(expectedProcessId=s["pid"], x=x, y=y)

def park(footer):
    action.call(id="poe2/stash-move", inputs=footer)
    task.sleep(milliseconds=180)

def main(ctx):
    a = ctx.inputs
    s = dict(args=a, pid=a["expectedProcessId"], at="", size=12 if a["layout"] == "NORMAL" else 24)
    if max(a["row"], a["column"]) > s["size"]:
        fail("CHECK_ITEM_RANGE")
    footer = dict(expectedProcessId=s["pid"], x=440, y=1136)
    panel(s, "BASELINE")
    park(footer)
    state, point = observe(s)
    result, extra = "EMPTY", {}
    if state != "EMPTY":
        panel(s, "HOVER")
        action.on_failure(id="poe2/stash-move", inputs=footer)
        if a["side"] == "BACKPACK":
            action.call(id="poe2/inventory-move", inputs=point)
        else:
            action.call(id="poe2/stash-move", inputs=point)
        task.sleep(milliseconds=160)
        if a.get("probeFootprint"):
            box = action.call(id="poe2/stash-footprint", inputs=dict(
                layout=a["layout"], row=a["row"], column=a["column"], checkOrigin=True))
            advance(s, box, box["capturedAt"])
            if box.get("issue") in ["NO_HIGHLIGHT", "NON_RECTANGULAR"]:
                recovery = action.call(id="poe2/probe-item-footprint", inputs=dict(
                    layout=a["layout"], row=a["row"], column=a["column"],
                    expectedProcessId=s["pid"], after=s["at"], maxAttempts=2))
                advance(s, recovery, recovery["capturedAt"])
                if recovery["result"] == "VERIFIED":
                    box = recovery
            extra["footprint"] = {k: box[k] for k in ["width", "height", "capturedAt", "issue", "singletonHighlight"] if k in box}
        copied = action.call(id="poe2/gear-copy", inputs=dict(point, modifier=a["modifier"]))
        result = "UNRESOLVED"
        if copied["status"] == "FRESH":
            result = "MATCH" if copied["fingerprint"] == a["fingerprint"] else "DIFFERENT"
        park(footer)
        action.clear_on_failure()
    if observe(s) != (state, point):
        fail("CHECK_ITEM_CHANGED")
    panel(s, "VERIFY")
    return dict(extra, processId=s["pid"], source="resident-wgc", side=a["side"], tabIndex=a["tabIndex"],
                tabCount=a["tabCount"], row=a["row"], column=a["column"], occupancy=state,
                result=result, verifiedAt=s["at"])
