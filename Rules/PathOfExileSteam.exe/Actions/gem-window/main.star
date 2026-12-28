def fresh(pid, obs, after=""):
    t = obs["capturedAt"]
    if pid and obs["processId"] != pid:
        fail("SNAPSHOT_PID_CHANGED")
    if not t.endswith("Z") or (after and after[:-1] >= t[:-1]):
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

def box(region):
    xs = [v["x"] for v in region["points"]]
    ys = [v["y"] for v in region["points"]]
    return int((max(xs)+min(xs)+1)/2), int((max(ys)+min(ys)+1)/2), max(xs)-min(xs), max(ys)-min(ys)

def footer_used(text):
    # Only fold width variants. isdigit() also accepts numerals int() rejects.
    for n, digit in enumerate("０１２３４５６７８９".codepoints()):
        text = text.replace(digit, str(n))
    parts = text.replace("／", "/").split("/")
    if len(parts) != 2 or parts[1].strip() != "500":
        return None
    used = parts[0].strip()
    if not used or len(used) > 3 or (len(used) > 1 and used.startswith("0")):
        return None
    if not all([c in "0123456789" for c in used.elems()]):
        return None
    n = int(used)
    return n if n <= 500 else None

def gem_count(pid, after):
    data = action.call(id="poe2/gem-count", inputs={})
    stamp = ocr(pid, data, 300, 64)
    if not stamp.endswith("Z") or stamp[:-1] <= after[:-1]:
        fail("SNAPSHOT_STALE_FRAME")
    totals = []
    for r in data["regions"]:
        x, y, _, _ = box(r)
        if abs(x-144) > 18 or abs(y-27) > 12 or r["recognitionConfidence"] < 0.90 or r["detectionConfidence"] < 0.7:
            continue
        # A second fraction, even a truncated one, competes with the first.
        if "/" in r["text"] or "／" in r["text"]:
            totals.append(footer_used(r["text"]))
    return (totals[0] if len(totals) == 1 else None), stamp

def gem_view(p, after, mode):
    pid = p["processId"]
    tab = {"index": p["selected"], "count": p["tabCount"]}
    request = dict(verifyLayout="GEMS_VISIBLE", expectedTab=tab, gemViewport=True)
    selected = fresh(pid, action.call(id="poe2/snapshot-panel", inputs=dict(request, probeSideRail=True)), after)
    if "obstructedRow" in selected:
        # No input here. Only a new, independently verified frame may supply rows.
        after = selected["capturedAt"]
        stream.emit(type="action.poe2.gem-window", payload=dict(direction=mode, after=after,
                    reason="SIDE_RAIL", row=selected["obstructedRow"], selected=tab["index"],
                    count=0, expectedCount=tab["count"]))
        task.sleep(milliseconds=120)
        selected = fresh(pid, action.call(id="poe2/snapshot-panel", inputs=request), after)
    if selected["panel"] != "STASH" or selected["inputMode"] != "KEYBOARD":
        fail("SNAPSHOT_GEM_PANEL")
    if selected["layout"] != "GEMS_VISIBLE" or selected["selected"] != tab["index"] or selected["tabCount"] != tab["count"]:
        fail("SNAPSHOT_GEM_SELECTION mode=%s expected=%d/%d selected=%d count=%d layout=%s" % (
            mode, tab["index"], tab["count"], selected["selected"], selected["tabCount"], selected["layout"]))
    rows = selected["gemRows"]
    obs = action.call(id="poe2/stash-grid", inputs={"layout": "GEMS_VISIBLE", "gemViewport": rows})
    stamp, cells = obs["times"][0], obs["cells"]
    fresh(pid, {"processId": obs["processId"], "capturedAt": stamp}, selected["capturedAt"])
    if obs["source"] != "resident-wgc" or len(cells) != 12*len(rows):
        fail("SNAPSHOT_GEM_GEOMETRY")
    states, occupied, unknown = [], 0, False
    for r, y in enumerate(rows):
        line = []
        for col, c in enumerate(cells[12*r:12*(r+1)]):
            if (c["row"], c["column"], c["x"], c["y"]) != (r+1, col+1, 72+64*col, y):
                fail("SNAPSHOT_GEM_GEOMETRY")
            if c["state"] == "OCCUPIED":
                if "EMPTY" in line:
                    fail("SNAPSHOT_GEM_COUNT")
                occupied += 1
            elif c["state"] == "UNKNOWN":
                unknown = True
            line.append(c["state"])
        if r and y-rows[r-1] < 106 and "EMPTY" in states[-1]:
            fail("SNAPSHOT_GEM_GEOMETRY")
        states.append(line)
    return dict(rows=rows, states=states, occupied=occupied, unknown=unknown,
                stop=obs["gemScroll"], thumb=obs["gemThumb"], at=stamp)

def reject_overlap(code, reason, upper, lower):
    fail("%s reason=%s stops=%s/%s thumbs=%s/%s rows=%s/%s" % (
        code, reason, upper["stop"], lower["stop"], upper["thumb"], lower["thumb"],
        upper["rows"], lower["rows"]))

def gem_overlap(upper, lower):
    # Relate the translation of complete rows to independent thumb travel.
    # A suffix and prefix must agree at every column, even for identical gems.
    if upper["stop"] not in ["TOP", "MIDDLE"] or lower["stop"] not in ["MIDDLE", "BOTTOM"]:
        reject_overlap("SNAPSHOT_GEM_OVERLAP", "STOP", upper, lower)
    top, bottom = upper["thumb"], lower["thumb"]
    height = top[1]-top[0]+1
    travel = bottom[0]-top[0]
    if travel <= 0 or bottom[1] <= top[1] or abs(bottom[1]-bottom[0]+1-height) > 1:
        reject_overlap("SNAPSHOT_GEM_SCROLL", "TRAVEL", upper, lower)
    a, b = upper["rows"], lower["rows"]
    matches, aligned = [], 0
    for i in range(len(a)-1):
        n, shift = len(a)-i, a[i]-b[0]
        # Allow integer rounding at each end of the 739 px track.
        if n > len(b) or shift <= 0 or abs(shift*height-travel*739) > 4*height+2*739:
            continue
        if all([abs(a[i+j]-b[j]-shift) <= 1 for j in range(n)]):
            aligned += 1
            if upper["states"][i:] == lower["states"][:n]:
                matches.append((n, shift))
    if len(matches) != 1:
        reason = "AMBIGUOUS" if matches else ("CONTENT" if aligned else "GEOMETRY")
        reject_overlap("SNAPSHOT_GEM_OVERLAP", reason, upper, lower)
    return matches[0]

def gem_scroll(p, down):
    pid = p["processId"]
    footer = {"expectedProcessId": pid, "x": 440, "y": 1136}
    # At the measured pitch this leaves over three full row pitches in
    # common. Only gem_overlap can establish the actual movement.
    notches = -8 if down else 8

    action.on_failure(id="poe2/stash-move", inputs=footer)
    receipt = action.call(id="poe2/gem-scroll", inputs={"expectedProcessId": pid, "x": 820, "y": 480, "notches": notches})
    if receipt["notches"] != notches:
        fail("SNAPSHOT_GEM_SCROLL")
    action.call(id="poe2/stash-move", inputs=footer)
    task.sleep(milliseconds=180)
    action.clear_on_failure()


def main(ctx):
    args = ctx.inputs
    mode, pid, after = args["mode"], args["expectedProcessId"], args["after"]
    if mode == "COUNT":
        count, at = gem_count(pid, after)
        return dict(count=count, at=at)
    p = dict(processId=pid, selected=args["tabIndex"], tabCount=args["tabCount"])
    if mode != "READ":
        stream.emit(type="action.poe2.gem-window", payload=dict(direction=mode, after=after))
        gem_scroll(p, mode == "DOWN")
    view = gem_view(p, after, mode)
    overlap, shift = 0, 0
    if mode == "DOWN":
        overlap, shift = gem_overlap(args["previous"], view)
    elif mode == "UP":
        overlap, shift = gem_overlap(view, args["previous"])
    return dict(view, overlap=overlap, shift=shift)
