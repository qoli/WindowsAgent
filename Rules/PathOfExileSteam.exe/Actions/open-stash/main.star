def event(phase, matches=0):
    stream.emit(type="action.poe2.open-stash", payload={"phase": phase, "matches": matches})

def fresh(pid, obs, after=""):
    t = obs["capturedAt"]
    if pid and obs["processId"] != pid:
        fail("SNAPSHOT_PID_CHANGED")
    if not t.endswith("Z") or (after and after[:-1] >= obs.get("titleAt", t)[:-1]):
        fail("SNAPSHOT_STALE_FRAME")
    return obs

def ocr(pid, data, width, height):
    e, models = data["evidence"], data["models"]
    frame = e["frame"]
    if frame["foreground"]["executableName"].lower() != "pathofexilesteam.exe" or frame["foreground"]["processId"] != pid:
        fail("SNAPSHOT_OCR_FOREGROUND")
    if (frame["width"], frame["height"]) != (2560, 1440) or (e["image"]["width"], e["image"]["height"]) != (width, height):
        fail("SNAPSHOT_OCR_BOUNDS")
    if (models["provider"] != "DirectML" or models["adapterIndex"] != 0 or
        models["detectionArtifactId"] != "ppocrv6-small-det-onnx-official" or
        models["recognitionArtifactId"] != "ppocrv6-small-rec-onnx-official-w480"):
        fail("SNAPSHOT_OCR_SOURCE")
    return e["capturedAt"]

def box(region, width, height, scale):
    xs = [v["x"] for v in region["points"]]
    ys = [v["y"] for v in region["points"]]
    if min(xs)<0 or min(ys)<0 or max(xs)>width or max(ys)>height:
        fail("SNAPSHOT_OCR_BOUNDS")
    x = int((max(xs)+min(xs))*scale/2+0.5)
    y = int((max(ys)+min(ys))*scale/2+0.5)
    edge = [side for side,hit in [("LEFT",min(xs)<=0),("TOP",min(ys)<=0),
            ("RIGHT",max(xs)>=width-1),("BOTTOM",max(ys)>=height-1)] if hit]
    return x, y, (max(xs)-min(xs))*scale, (max(ys)-min(ys))*scale, edge

def check_label(pid, point, after):
    result = action.call(id="poe2/stash-label-check", inputs=point)
    return fresh(pid, result, after)

def keyboard_hud(pid, after):
    hud = fresh(pid, action.call(id="poe2/observe-ui", inputs={"expectedProcessId": pid}), after)
    if hud["panel"] != "HUD" or hud["inputMode"] != "KEYBOARD":
        fail("SNAPSHOT_PANEL_MISMATCH: expected keyboard HUD")
    return hud

def locate(pid, after, attempt, lower):
    if attempt==1:
        data = action.call(id="poe2/stash-label", inputs={})
        left, top, width, height, scale = 960, 280, 640, 408, 1
    elif lower:
        data = action.call(id="poe2/stash-label-low", inputs={})
        left, top, width, height, scale = 760, 320, 660, 396, 4.0/3.0
    else:
        data = action.call(id="poe2/stash-label-wide", inputs={})
        left, top, width, height, scale = 760, 188, 660, 396, 4.0/3.0
    stamp = ocr(pid, data, width, height)
    bounds = [left, top, int(width*scale), int(height*scale)]
    clipped, sides = 0, {}
    if not stamp.endswith("Z") or stamp[:-1] <= after[:-1]:
        fail("SNAPSHOT_STALE_FRAME")
    matches, candidates, checked = [], 0, stamp
    for r in data["regions"]:
        x, y, w, h, edge = box(r, width, height, scale)
        if edge:
            clipped += 1
            for side in edge:
                sides[side] = True
            continue
        if r["detectionConfidence"] < 0.75 or w < 47 or w > 65 or h < 24 or h > 38:
            continue
        if x < 28 or x > bounds[2]-28 or y < 20 or y > bounds[3]-20:
            continue
        candidates += 1
        if candidates > 12:
            fail("SNAPSHOT_TOO_MANY_LABELS")
        point = {"x": x+left, "y": y+top}
        check = check_label(pid, point, checked)
        checked = check["capturedAt"]
        if check["matched"]:
            matches.append((r, point))
    reason = "MULTIPLE" if len(matches)>1 else ("VERIFIED" if matches else (
        "GLYPH_REJECTED" if candidates else ("CLIPPED" if clipped else "NO_CANDIDATE")))
    stream.emit(type="action.poe2.open-stash", payload={
        "bounds": bounds, "edges": sorted(sides.keys()), "clipped": clipped, "reason": reason,
        "phase": "CHECK", "attempt": attempt, "regions": len(data["regions"]),
        "candidates": candidates, "matches": len(matches), "capturedAt": stamp,
    })
    if len(matches) > 1:
        fail("SNAPSHOT_PERSONAL_STASH_NOT_UNIQUE")
    return matches, checked, stamp, data["models"], reason, "BOTTOM" in sides

def main(ctx):
    pid = ctx.inputs["expectedProcessId"]
    start = fresh(pid, action.call(id="poe2/observe-ui", inputs={"expectedProcessId": pid}))
    if start["panel"] == "STASH" and start["inputMode"] == "KEYBOARD":
        event("ALREADY_OPEN")
        start = {k: v for k, v in start.items() if k != "source"}
        return {"opened": start, "label": None}
    if start["panel"] != "HUD":
        fail("SNAPSHOT_PANEL_MISMATCH: expected HUD or STASH")
    if start["inputMode"] == "CONTROLLER":
        start = fresh(pid, action.call(id="poe2/ensure-keyboard-ui", inputs={"expectedProcessId": pid}), start["capturedAt"])
    if start["panel"] != "HUD" or start["inputMode"] != "KEYBOARD":
        fail("KEYBOARD_UI_UNVERIFIED")
    event("LOCATE")
    lower = False
    for attempt in range(1, 4):
        matches, checked, ocr_at, models, reason, bottom = locate(pid, start["capturedAt"], attempt, lower)
        # Preserve a settling read for a complete upper candidate. A missed
        # label may have fallen entirely below the detector window.
        lower = attempt == 2 and (bottom or reason in ["CLIPPED", "NO_CANDIDATE"])
        if matches:
            break
        if attempt == 3:
            fail("SNAPSHOT_PERSONAL_STASH_NOT_FOUND: no verified label in three observations; last="+reason)
        task.sleep(milliseconds=300)
        start = keyboard_hud(pid, checked)
    r, point = matches[0]
    hud = keyboard_hud(pid, checked)
    now = task.elapsed_milliseconds()
    last = check_label(pid, point, hud["capturedAt"])
    if not last["matched"] or task.elapsed_milliseconds()-now > 1200:
        fail("SNAPSHOT_LABEL_CHANGED")
    event("CLICK", 1)
    action.call(id="poe2/snapshot-click", inputs={
        "expectedProcessId": pid, "x": (point["x"]*3+2)//4, "y": (point["y"]*3+2)//4,
    })
    task.sleep(milliseconds=500)
    # Read the actual layout after moving off the panel.
    action.call(id="poe2/stash-move", inputs={"expectedProcessId": pid, "x": 440, "y": 1136})
    task.sleep(milliseconds=180)
    stamp = last["capturedAt"]
    for attempt in range(3):
        if attempt:
            task.sleep(milliseconds=200)
        opened = fresh(pid, action.call(id="poe2/snapshot-panel", inputs={}), stamp)
        if opened["panel"] != "HUD" or opened["inputMode"] != "KEYBOARD":
            break
        stamp = opened["capturedAt"]
    if opened["panel"] != "STASH" or opened["inputMode"] != "KEYBOARD":
        fail("SNAPSHOT_PANEL_MISMATCH: expected keyboard stash")
    if opened["selected"] < 1 or opened["selected"] > opened["tabCount"]:
        fail("SNAPSHOT_TABS")
    event("OPEN", 1)
    label = dict(point, method="PPOCR_AND_ISOLATED_GLYPHS", capturedAt=ocr_at, verifiedAt=last["capturedAt"],
                 text=r["text"], recognitionConfidence=r["recognitionConfidence"],
                 detectionConfidence=r["detectionConfidence"], models=models)
    return {"opened": opened, "label": label}
