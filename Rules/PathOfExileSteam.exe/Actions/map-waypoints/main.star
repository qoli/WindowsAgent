def read_tile(tile):
    if tile == "00":
        return action.call(id="poe2/map-text-00", inputs={})
    if tile == "01":
        return action.call(id="poe2/map-text-01", inputs={})
    if tile == "02":
        return action.call(id="poe2/map-text-02", inputs={})
    if tile == "03":
        return action.call(id="poe2/map-text-03", inputs={})
    if tile == "04":
        return action.call(id="poe2/map-text-04", inputs={})
    if tile == "10":
        return action.call(id="poe2/map-text-10", inputs={})
    if tile == "11":
        return action.call(id="poe2/map-text-11", inputs={})
    if tile == "12":
        return action.call(id="poe2/map-text-12", inputs={})
    if tile == "13":
        return action.call(id="poe2/map-text-13", inputs={})
    if tile == "14":
        return action.call(id="poe2/map-text-14", inputs={})
    if tile == "20":
        return action.call(id="poe2/map-text-20", inputs={})
    if tile == "21":
        return action.call(id="poe2/map-text-21", inputs={})
    if tile == "22":
        return action.call(id="poe2/map-text-22", inputs={})
    if tile == "23":
        return action.call(id="poe2/map-text-23", inputs={})
    if tile == "24":
        return action.call(id="poe2/map-text-24", inputs={})
    fail("MAP_TILE")

def event(phase, info, slot, detail):
    stream.emit(type="action.poe2.map-waypoints", payload={
        "phase": phase, "chapter": info["chapter"], "slot": slot,
        "capturedAt": info["capturedAt"], "detail": detail,
    })

def fresh(pid, actual, stamp, after):
    if actual != pid or not stamp.endswith("Z") or (after and stamp[:-1] <= after[:-1]):
        fail("MAP_STALE_FRAME_OR_PROCESS")

def observe(pid, chapter, slot, popup, after):
    obs = action.call(id="poe2/map-observe", inputs={"chapter":chapter or 1, "slot":slot, "popup":popup})
    fresh(pid, obs["processId"], obs["capturedAt"], after)
    if chapter and chapter != obs["chapter"]:
        fail("MAP_CHAPTER_CHANGED")
    return obs

def move(point):
    m = action.call(id="poe2/map-move", inputs=point)
    if (m["observedX"], m["observedY"]) != (point["x"], point["y"]):
        fail("MAP_POINTER_READBACK")

def lines(data, pid, after, x, y):
    e, m = data["evidence"], data["models"]
    f = e["frame"]
    fresh(pid, f["foreground"]["processId"], e["capturedAt"], after)
    if f["foreground"]["executableName"].lower() != "pathofexilesteam.exe" or (f["width"], f["height"], e["image"]["width"], e["image"]["height"]) != (2560,1440,560,468):
        fail("MAP_OCR_GEOMETRY")
    if m["provider"] != "DirectML" or m["adapterIndex"] != 0 or m["detectionArtifactId"] != "ppocrv6-small-det-onnx-official" or m["recognitionArtifactId"] != "ppocrv6-small-rec-onnx-official-w480":
        fail("MAP_OCR_SOURCE")
    out = []
    for region in data["regions"]:
        xs = [p["x"] for p in region["points"]]
        ys = [p["y"] for p in region["points"]]
        dx = int((max(xs)+min(xs)+1)/2)-x
        dy = int((max(ys)+min(ys)+1)/2)-y
        if -24 <= dx and dx <= 24 and region["detectionConfidence"] >= 0.55 and region["recognitionConfidence"] >= 0.8:
            out.append((dy,region["text"].replace(" ","").replace("　","")))
    return sorted(out)

def canonical(text):
    # OCR sometimes switches scripts between the title and italic footer.
    return text.replace("岛","島").replace("奥","奧").replace("没","沒")

def classify(rows, side):
    below = side == "BELOW"
    # The subtitle locates the heading even if the detector misses a short
    # title. A quest line mentioning a location is never a movement footer.
    levels = [dy for dy,text in rows if (text=="城鎮" or text.startswith("怪物等級")) and
              ((below and 99 <= dy and dy <= 125) or (not below and -376 <= dy and dy <= -90))]
    headers = [text for dy,text in rows if (below and 62 <= dy and dy <= 90) or
               (not below and len(levels)==1 and 22 <= levels[0]-dy and levels[0]-dy <= 48)]
    if not below and not levels:
        # Town subtitles are short. When missed, require the topmost
        # centered line of the panel to repeat the exact footer target.
        headers = [text for dy,text in rows if -410 <= dy and dy <= -145][:1]
    footers = [text for dy,text in rows if text.startswith("點擊以移動至") and
               ((below and 158 <= dy and dy <= 424) or (not below and -87 <= dy and dy <= -57))]
    if len(headers)>1 or len(levels)>1 or len(footers)>1:
        return ("","","AMBIGUOUS")
    title = headers[0] if headers else ""
    footer = footers[0] if footers else ""
    if not footer:
        return (title,footer,"NO_FOOTER" if title else "NO_TITLE")
    target = footer[len("點擊以移動至"):]
    if not target or len(target)>72 or not (title or levels):
        return (title,footer,"UNCONFIRMED")
    if title and canonical(title)!=canonical(target):
        return (title,footer,"CONFLICT")
    return (target,footer,"MOVEMENT_FOOTER")

def resolve(pid, node, slot, popup):
    x, y = node["x"], node["y"]
    result = {"slot":slot, "x":x, "y":y, "icon":node["icon"], "name":"", "footer":"",
              "availability":"UNKNOWN", "reason":"NO_PANEL", "panel":popup["side"],
              "tile":"", "capturedAt":popup["capturedAt"]}
    result.update(blueCore=node["blueCore"],blueRing=node["blueRing"])
    if node["icon"] == "shield":
        result.update(availability="UNSUPPORTED", reason="SEASONAL_SHIELD")
        return result
    # A house covers the center of the town marker. Its illuminated rim
    # plus the explicit footer verifies travel. A blue cave rim does not.
    enabled = node["blueCore"] or (node["icon"]=="town" and node["blueRing"])
    if not enabled:
        result["availability"] = "WALK_FROM_NEIGHBOR"
    if not popup["side"]:
        return result
    rx, ry = x*3//4, y*3//4
    center = ry+(173 if popup["side"]=="BELOW" else -170)
    col = max(0,min(4,(rx-110)//340))
    row = 0 if center < 470 else (1 if center < 650 else 2)
    tile = str(row)+str(col)
    result["tile"] = tile
    observations = []
    for i in range(2):
        if i:
            task.sleep(milliseconds=70)
        data = read_tile(tile)
        rows = lines(data, pid, result["capturedAt"], rx-col*340, ry-[140,330,500][row])
        result["capturedAt"] = data["evidence"]["capturedAt"]
        observations.append(classify(rows,popup["side"]))
    if observations[0]!=observations[1]:
        result["reason"]="UNSTABLE"
        return result
    name,footer,reason = observations[0]
    result.update(name=name,footer=footer,reason=reason)
    if footer and not enabled:
        result.update(availability="UNKNOWN",reason="ICON_FOOTER_CONFLICT")
    elif reason=="MOVEMENT_FOOTER":
        result["availability"]="AVAILABLE"
    elif not enabled and name:
        result["reason"]="NO_BLUE_CORE"
    return result

def main(ctx):
    pid = ctx.inputs["expectedProcessId"]
    first = observe(pid,0,0,False,"")
    chapter = first["chapter"]
    event("START",first,0,"MAP_VERIFIED")
    park = {"expectedProcessId":pid,"x":150,"y":118}
    action.on_failure(id="poe2/map-move", inputs=park, timeout_milliseconds=2000)
    move(park)
    latest = first["capturedAt"]
    waypoints = []
    counts = {"AVAILABLE":0,"WALK_FROM_NEIGHBOR":0,"UNSUPPORTED":0,"UNKNOWN":0}
    for slot in range(1,first["count"]+1):
        task.sleep(milliseconds=110)
        node = observe(pid,chapter,slot,False,latest)
        if node["icon"]=="shield":
            event("SKIP",node,slot,"SEASONAL_SHIELD")
            result = resolve(pid,node,slot,node)
        else:
            event("HOVER",node,slot,node["icon"])
            move({"expectedProcessId":pid,"x":node["x"],"y":node["y"]})
            task.sleep(milliseconds=320)
            popup = observe(pid,chapter,slot,True,node["capturedAt"])
            result = resolve(pid,node,slot,popup)
        latest = result["capturedAt"]
        counts[result["availability"]] += 1
        waypoints.append(result)
        event("READ",dict(node,capturedAt=latest),slot,result["reason"]+" "+result["name"])
        if node["icon"]!="shield":
            move(park)
    action.clear_on_failure()
    last = observe(pid,chapter,0,False,latest)
    event("DONE",last,0,"PARKED")
    return {"processId":pid,"chapter":chapter,"resolution":[2560,1440],"provider":"DirectML",
            "capturedAt":last["capturedAt"],"availableSlots":[w["slot"] for w in waypoints if w["availability"]=="AVAILABLE"],
            "walkSlots":[w["slot"] for w in waypoints if w["availability"]=="WALK_FROM_NEIGHBOR"],
            "waypoints":waypoints,"summary":counts}
