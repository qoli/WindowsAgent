def event(phase, reason, index=0, count=0, command="NONE"):
    elapsed = task.elapsed_milliseconds()
    if elapsed >= 900000:
        fail("SNAPSHOT_DEADLINE")
    stream.emit(type="action.poe2.snapshot", payload={
        "phase": phase, "reason": reason, "index": index, "count": count,
        "command": command, "elapsedMs": elapsed,
    })

def fresh(pid, obs, after=""):
    t = obs["capturedAt"]
    if pid and obs["processId"] != pid:
        fail("SNAPSHOT_PID_CHANGED")
    if not t.endswith("Z") or (after and after[:-1] >= t[:-1]):
        fail("SNAPSHOT_STALE_FRAME")
    return obs

def panel(pid=0, expected="", after="", verify="", tab=None, gem_bottom=False):
    inputs = {"verifyLayout": verify} if verify else {}
    if gem_bottom:
        inputs["gemBottom"] = True
    if tab:
        inputs["expectedTab"] = tab
    if expected in ["CHARACTER", "HUD"]:
        inputs["verifyPanel"] = expected
    p = fresh(pid, action.call(id="poe2/snapshot-panel", inputs=inputs), after)
    if p["panel"] == "UNKNOWN" or (expected and p["panel"] != expected):
        fail("SNAPSHOT_PANEL_MISMATCH: expected %s, observed %s" % (expected, p["panel"]))
    return p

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

def sheet(start):
    pid = start["processId"]
    if start["panel"] != "CHARACTER":
        event("CHARACTER", start["panel"], command="C")
        action.call(id="poe2/snapshot-key", inputs={"key": "C"})
        # The first keyboard command can also switch the controller HUD.
        task.sleep(milliseconds=750 if start["panel"] == "HUD" else 350)
    ready = panel(pid, "CHARACTER", start["capturedAt"])
    # Move away from the player name and stats so tooltips cannot cover them.
    action.call(id="poe2/stash-move", inputs={"expectedProcessId": pid, "x": 440, "y": 1136})
    task.sleep(milliseconds=180)
    first = panel(pid, "CHARACTER", ready["capturedAt"])
    frame = {"processId": pid, "source": "resident-wgc", "openedAt": first["capturedAt"],
             "crop": {"left": 0, "top": 0, "width": 888, "height": 1148}}
    # The live watcher captures once here. Do not put a desktop image into the journal.
    stream.emit(type="action.poe2.character-frame", payload=frame)
    task.sleep(milliseconds=4000)
    verified = panel(pid, "CHARACTER", first["capturedAt"])
    event("CHARACTER", "TITLE_VERIFIED", command="C")
    action.call(id="poe2/snapshot-key", inputs={"key": "C"})
    task.sleep(milliseconds=350)
    panel(pid, "HUD", verified["capturedAt"])
    return dict(frame, verifiedAt=verified["capturedAt"])

def check_label(pid, point, after):
    result = action.call(id="poe2/stash-label-check", inputs=point)
    return fresh(pid, result, after)

def acquire(pid):
    event("LOCATE", "HUD_VERIFIED")
    data = action.call(id="poe2/stash-label", inputs={})
    stamp = ocr(pid, data, 640, 408)
    matches, candidates = [], 0
    for r in data["regions"]:
        x, y, w, h = box(r)
        if r["detectionConfidence"] < 0.75 or w < 47 or w > 65 or h < 24 or h > 38:
            continue
        if x < 28 or x > 612 or y < 20 or y > 388:
            continue
        candidates += 1
        if candidates > 12:
            fail("SNAPSHOT_TOO_MANY_LABELS")
        point = {"x": x+960, "y": y+280}
        check = check_label(pid, point, stamp)
        if check["matched"]:
            matches.append((r, point, check["capturedAt"]))
    event("LOCATE", "GLYPH_MATCHES", count=len(matches))
    if len(matches) != 1:
        fail("SNAPSHOT_PERSONAL_STASH_NOT_UNIQUE")
    r, point, checked = matches[0]
    panel(pid, "HUD", checked)
    event("OPEN", "ISOLATED_PERSONAL_LABEL", command="CLICK")
    now = task.elapsed_milliseconds()
    last = check_label(pid, point, checked)
    if not last["matched"] or task.elapsed_milliseconds()-now > 1200:
        fail("SNAPSHOT_LABEL_CHANGED")
    action.call(id="poe2/snapshot-click", inputs={
        "expectedProcessId": pid, "x": (point["x"]*3+2)//4, "y": (point["y"]*3+2)//4,
    })
    task.sleep(milliseconds=500)
    opened = panel(pid, "STASH", last["capturedAt"])
    # Establish one clear baseline for the traversal. Subsequent scans park
    # after any hover and keyboard steps never move the pointer.
    action.call(id="poe2/stash-move", inputs={"expectedProcessId": pid, "x": 440, "y": 1136})
    task.sleep(milliseconds=180)
    opened = settle_entry(opened)
    event("OPEN", opened["layout"], opened["selected"], opened["tabCount"])
    label = dict(point, method="PPOCR_AND_ISOLATED_GLYPHS", capturedAt=stamp, verifiedAt=last["capturedAt"],
                 text=r["text"], recognitionConfidence=r["recognitionConfidence"],
                 detectionConfidence=r["detectionConfidence"], models=data["models"])
    return opened, label

def read_selected(before, selected, verify=""):
    tab = {"index": selected, "count": before["tabCount"]}
    p = panel(before["processId"], "STASH", before["capturedAt"], verify, tab)
    if p["tabCount"] != before["tabCount"] or p["selected"] != selected:
        fail("SNAPSHOT_TAB_CHANGED")
    return p

def settle_entry(p):
    # The selected row can update before its contents finish drawing.
    # Only an unclassified first frame may be replaced, before any scan.
    if p["layout"] != "UNSUPPORTED":
        return p
    event("SETTLE", "UNCLASSIFIED_TAB", p["selected"], p["tabCount"])
    task.sleep(milliseconds=160)
    return read_selected(p, p["selected"])

def verify_page(before, selected):
    if selected != before["selected"]:
        return settle_entry(read_selected(before, selected))
    kind = before["layout"]
    verify = kind if kind in SECTIONS or kind in ["CURRENCY", "GEMS_VISIBLE"] else ""
    p = read_selected(before, selected, verify)
    if p["layout"] != kind:
        fail("SNAPSHOT_LAYOUT_CHANGED")
    return p

def click_and_park(pid, x, y):
    # The click Action finishes mouse-up before returning. Settle only
    # off the control so its hover cannot mask the selection.
    action.call(id="poe2/stash-section-click", inputs={"expectedProcessId": pid, "x": x, "y": y})
    action.call(id="poe2/stash-move", inputs={"expectedProcessId": pid, "x": 440, "y": 1136})
    task.sleep(milliseconds=100)

def navigate(p, index):
    if index < 1 or index > p["tabCount"]:
        fail("SNAPSHOT_TAB_RANGE")
    if p["selected"] == index:
        return p
    if abs(index-p["selected"]) > 1:
        # Only positioning at the first end or returning to Currency can
        # span multiple rows. The whole index must still be visible.
        p = verify_page(p, p["selected"])
        event("NAVIGATE", "PINNED_INDEX", p["selected"], index, "TAB")
        center = 139+(index-1)*63//2
        click_and_park(p["processId"], 756, (center*3+2)//4)
        return verify_page(p, index)
    key = "RIGHT" if index > p["selected"] else "LEFT"
    event("NAVIGATE", "ROW_VERIFIED", p["selected"], p["tabCount"], key)
    action.call(id="poe2/snapshot-key", inputs={"key": key})
    task.sleep(milliseconds=80)
    return verify_page(p, index)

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
        parts = r["text"].replace(" ", "").split("/")
        if len(parts) == 2 and parts[0].isdigit() and parts[1].isdigit() and int(parts[0]) <= int(parts[1]):
            totals.append(int(parts[0]))
    return (totals[0] if len(totals) == 1 else None), stamp

SECTIONS = {
    "WAYSTONES": [(0, 0)],
    "FRAGMENTS": [(164, 163), (333, 163), (503, 163)],
    "SOCKETABLES": [(209, 158), (271, 158), (334, 158), (396, 158), (457, 158)],
}

def select_section(p, section):
    if not p["section"] or not section:
        fail("SNAPSHOT_MISSING_SECTION")
    if p["section"] == section:
        return p
    x, y = SECTIONS[p["layout"]][section-1]
    event("SECTION", p["layout"], p["selected"], section, "SECTION")
    click_and_park(p["processId"], x, y)
    after = verify_page(p, p["selected"])
    if after["section"] != section:
        fail("SNAPSHOT_WRONG_SECTION")
    return after

def special_items(pid, section, candidates, modifier, budget, items, unresolved):
    footer = {"expectedProcessId": pid, "x": 440, "y": 1136}
    probes = 0
    for c in candidates:
        loc = {"row": c["row"], "column": c["column"]}
        if section:
            loc["section"] = section
        if c["state"] != "OCCUPIED":
            unresolved.append(dict(loc, reason=c["state"]))
            continue
        if probes >= budget:
            fail("SNAPSHOT_ITEM_LIMIT")
        if not probes:
            action.on_failure(id="poe2/stash-move", inputs=footer)
        probes += 1
        point = {"expectedProcessId": pid, "x": c["x"], "y": c["y"]}
        action.call(id="poe2/stash-move", inputs=point)
        task.sleep(milliseconds=140)
        copy = action.call(id="poe2/stash-copy", inputs=dict(point, modifier=modifier))
        if copy["status"] != "FRESH":
            unresolved.append(dict(loc, reason="NO_UPDATE"))
            continue
        category, rarity, name, fraction = copy["fields"]
        item = dict(loc, itemClass=category, rarity=rarity, name=name, width=1, height=1)
        if fraction != "-":
            size, limit = [int(v.strip()) for v in fraction.split("/")]
            if size < 1 or size > limit:
                fail("SNAPSHOT_INVALID_STACK")
            item.update(stackSize=size, stackLimit=limit)
        items.append(item)
    if probes:
        action.call(id="poe2/stash-move", inputs=footer)
        task.sleep(milliseconds=180)
        action.clear_on_failure()
    return probes

def section_evidence(index, section, stage, obs):
    sample = obs["candidates"][:4]
    stream.emit(type="action.poe2.section-evidence", payload={
        "index": index, "section": section, "stage": stage, "capturedAt": obs["capturedAt"],
        "measurement": obs["measurement"], "checked": obs["checked"],
        "candidates": len(obs["candidates"]),
        "sample": [[v["row"], v["column"], v["state"]] for v in sample],
        "elapsedMs": task.elapsed_milliseconds(),
    })

def scan_sections(p, row, modifier, budget):
    pid, initial = p["processId"], p["section"]
    items, unresolved, sections, probes = [], [], [], 0
    for section in range(1, len(SECTIONS[p["layout"]])+1):
        p = select_section(p, section)
        inputs = {"layout": p["layout"], "section": section}
        first = fresh(pid, action.call(id="poe2/stash-special", inputs=inputs), p["capturedAt"])
        section_evidence(p["selected"], section, "BASELINE", first)
        probes += special_items(pid, section, first["candidates"], modifier, budget-probes, items, unresolved)
        last = fresh(pid, action.call(id="poe2/stash-special", inputs=inputs), first["capturedAt"])
        section_evidence(p["selected"], section, "VERIFY", last)
        if last["candidates"] != first["candidates"] or last["checked"] != first["checked"]:
            fail("SNAPSHOT_SECTION_CONTENT_CHANGED")
        p = fresh(pid, verify_page(p, p["selected"]), last["capturedAt"])
        if p["section"] != section:
            fail("SNAPSHOT_SECTION_SELECTION_CHANGED")
        sections.append(dict(section=section, measurement=first["measurement"], checked=first["checked"],
                             capturedAt=first["capturedAt"], verifiedAt=last["capturedAt"]))
    p = select_section(p, initial)
    row.update(sections=sections, items=items, unresolved=unresolved, result="PARTIAL" if unresolved else "COMPLETE")
    return p, probes

def gem_view(p, stop, after):
    pid = p["processId"]
    tab = {"index": p["selected"], "count": p["tabCount"]}
    selected = panel(pid, "STASH", after, "GEMS_VISIBLE", tab, gem_bottom=stop == "BOTTOM")
    if selected["layout"] != "GEMS_VISIBLE" or selected["selected"] != tab["index"] or selected["tabCount"] != tab["count"]:
        fail("SNAPSHOT_GEM_SELECTION")
    obs = action.call(id="poe2/stash-grid", inputs={"layout": "GEMS_VISIBLE", "gemViewport": stop})
    stamp = obs["times"][0]
    fresh(pid, {"processId": obs["processId"], "capturedAt": stamp}, selected["capturedAt"])
    if obs["source"] != "resident-wgc" or len(obs["cells"]) != 84 or "gemContinuationRow" in obs:
        fail("SNAPSHOT_GEM_GEOMETRY")
    first = 2 if stop == "BOTTOM" else 1
    for i, c in enumerate(obs["cells"]):
        if (c["row"], c["column"]) != (first+i//12, 1+i%12):
            fail("SNAPSHOT_GEM_GEOMETRY")
    return obs["cells"], obs["gemScroll"], stamp

def gem_scroll(p, down):
    pid = p["processId"]
    footer = {"expectedProcessId": pid, "x": 440, "y": 1136}
    event("SCROLL", "GEMS_VISIBLE", p["selected"], 2, "WHEEL_DOWN" if down else "WHEEL_UP")
    action.on_failure(id="poe2/stash-move", inputs=footer)
    notches = -2 if down else 2
    receipt = action.call(id="poe2/gem-scroll", inputs={"expectedProcessId": pid, "x": 820, "y": 480, "notches": notches})
    if receipt["notches"] != notches:
        fail("SNAPSHOT_GEM_SCROLL")
    action.call(id="poe2/stash-move", inputs=footer)
    task.sleep(milliseconds=180)
    action.clear_on_failure()

def gem_states(cells):
    return [(c["row"], c["column"], c["state"]) for c in cells]

def gem_overflow(p, row, report, modifier, budget):
    pid = p["processId"]
    if report["source"] != "resident-wgc" or report["times"][0][:-1] <= p["capturedAt"][:-1]:
        fail("SNAPSHOT_SCAN_SOURCE")
    count, counted = gem_count(pid, report["verifiedTimes"][-1])
    row["reportedCount"] = count
    cells = report["cells"]
    # Only the measured seven unwrapped groups plus one continuation
    # qualify. A missing copy on a visible slot never justifies a scroll.
    if count == None or len(cells) != 84 or "gemContinuationRow" in report or report["unknown"]:
        return 0, counted
    extra = count-report["occupied"]
    if extra < 1 or extra > 12 or not all([c["state"] == "OCCUPIED" for c in cells[-12:]]):
        return 0, counted
    if extra > budget:
        fail("SNAPSHOT_ITEM_LIMIT")
    top, stop, upper = gem_view(p, "TOP", counted)
    if gem_states(top) != gem_states(cells):
        fail("SNAPSHOT_GEM_CHANGED")
    if stop != "TOP":
        return 0, upper
    gem_scroll(p, True)
    lower, stop, bottom = gem_view(p, "BOTTOM", upper)
    if stop != "BOTTOM" or gem_states(lower[:72]) != gem_states(top[12:]):
        fail("SNAPSHOT_GEM_OVERLAP")
    tail = lower[72:]
    for i, c in enumerate(tail):
        if c["state"] != ("OCCUPIED" if i < extra else "EMPTY"):
            fail("SNAPSHOT_GEM_COUNT")
    used = special_items(pid, None, tail[:extra], modifier, budget, row["items"], row["unresolved"])
    checked, stop, verified = gem_view(p, "BOTTOM", bottom)
    if stop != "BOTTOM" or checked != lower:
        fail("SNAPSHOT_GEM_CHANGED")
    gem_scroll(p, False)
    restored, stop, returned = gem_view(p, "TOP", verified)
    if stop != "TOP" or restored != top:
        fail("SNAPSHOT_GEM_RESTORE")
    final, recounted = gem_count(pid, returned)
    if final != count:
        fail("SNAPSHOT_GEM_COUNT")
    row["slotsChecked"] += len(tail)
    row["gemOverflow"] = {
        "overlapRows": 6, "addedSlots": 12, "occupied": extra,
        "countedAt": counted, "topAt": upper, "bottomAt": bottom,
        "bottomVerifiedAt": verified, "restoredAt": returned, "recountedAt": recounted,
    }
    return used, recounted

def scan(p, inputs, budget):
    index, kind, pid = p["selected"], p["layout"], p["processId"]
    event("SCAN", kind, index)
    row = {"index": index, "layout": kind, "capturedAt": p["capturedAt"], "items": None}
    probes = 0
    after = None
    if kind == "CURRENCY":
        row["result"] = "IMAGE"
    elif kind == "UNSUPPORTED":
        row["result"] = "UNSUPPORTED"
    elif kind in SECTIONS:
        p, probes = scan_sections(p, row, inputs["modifier"], budget)
    else:
        if budget < 1:
            fail("SNAPSHOT_ITEM_LIMIT")
        request = {
            "mode": "ITEMS", "modifier": inputs["modifier"], "layout": kind,
            "expectedProcessId": pid, "maxProbes": budget,
        }
        if kind in ["NORMAL", "QUAD"]:
            request["expectedTab"] = {"index": index, "count": p["tabCount"]}
            request["extentPolicy"] = "ML_GRID"
            request["maxInteriorProbes"] = 4
        report = action.call(id="poe2/stash-scan", inputs=request)
        if report["processId"] != pid or report["layout"] != kind or report["mode"] != "ITEMS":
            fail("SNAPSHOT_SCAN_SOURCE")
        if "expectedTab" in request:
            if report.get("extentPolicy") != request["extentPolicy"] or "landingPlan" not in report:
                fail("SNAPSHOT_SCAN_SOURCE")
            row["landingPlan"] = report["landingPlan"]
            grid = report["verifiedGrid"]
            if grid["selected"] != index or grid["tabCount"] != p["tabCount"]:
                fail("SNAPSHOT_TAB_CHANGED")
            if report["source"] != "resident-wgc" or report["times"][0][:-1] <= p["capturedAt"][:-1]:
                fail("SNAPSHOT_SCAN_SOURCE")
            after = fresh(pid, dict(p, capturedAt=grid["capturedAt"]), report["verifiedTimes"][-1])
        items, unresolved, interior = [], [], 0
        for cell in report["cells"]:
            if "interiorProbe" in cell:
                interior += 1
            if cell.get("copy") == "FRESH":
                items.append({k: v for k, v in cell.items() if k not in ["copy", "state", "classWitness", "mlExtent", "interiorProbe"]})
            elif cell.get("unresolved") or cell.get("copy") == "NO_UPDATE":
                unresolved.append({"row": cell["row"], "column": cell["column"], "reason": cell.get("copy", "EXTENT")})
        probes = len(items)+len(unresolved)+interior
        if interior > request.get("maxInteriorProbes", 0) or probes > budget:
            fail("SNAPSHOT_ITEM_LIMIT")
        row.update(result=report["result"], items=items, unresolved=unresolved, slotsChecked=len(report["cells"]))
        if kind == "GEMS_VISIBLE":
            added, stamp = gem_overflow(p, row, report, inputs["modifier"], budget-probes)
            probes += added
            after = verify_page(dict(p, capturedAt=stamp), index)
            if row["reportedCount"] != len(items) or unresolved:
                row["result"] = "PARTIAL"
    # scan_sections already checks the final selection after its last
    # measurement and again after any restoration of the original section.
    if not after:
        after = p if kind in SECTIONS else verify_page(p, index)
    row["verifiedAt"] = after["capturedAt"]
    event("VERIFY", row["result"], index, probes)
    return after, row, probes

def main(ctx):
    start = panel()
    pid = start["processId"]
    if start["panel"] == "STASH":
        # A previous scan leaves Currency open. Only close a positively
        # identified personal stash, then require the same foreground HUD.
        event("CHARACTER", "CLOSE_STASH", start["selected"], start["tabCount"], "ESCAPE")
        action.call(id="poe2/snapshot-key", inputs={"key": "ESCAPE"})
        task.sleep(milliseconds=350)
        start = panel(pid, "HUD", start["capturedAt"])
    character = sheet(start)
    current, label = acquire(pid)
    # Start at the nearer end. Always report in the user's list order.
    n = current["tabCount"]
    reverse = current["selected"]-1 > n-current["selected"]
    order = range(n, 0, -1) if reverse else range(1, n+1)
    pages, currency, probes = [], 0, 0
    for index in order:
        current = navigate(current, index)
        current, page, used = scan(current, ctx.inputs, 1024-probes)
        probes += used
        pages.append(page)
        if page["layout"] == "CURRENCY":
            if currency:
                fail("SNAPSHOT_CURRENCY_NOT_UNIQUE")
            currency = index
    if reverse:
        pages = pages[::-1]
    descriptor = None
    if currency:
        current = navigate(current, currency)
        if current["layout"] != "CURRENCY":
            fail("SNAPSHOT_CURRENCY_CHANGED")
        descriptor = fresh(pid, action.call(id="poe2/currency-scan", inputs={}), current["capturedAt"])
        if descriptor["hud"] != "KEYBOARD" or len(descriptor["slots"]) != 37:
            fail("SNAPSHOT_CURRENCY_PROFILE")
        current = verify_page(current, currency)
    complete = currency and all([r["result"] in ["COMPLETE", "IMAGE"] for r in pages])
    result = "COMPLETE" if complete else "PARTIAL"
    event("END", result, current["selected"], probes)
    return {"characterImage": character, "stash": {
        "schemaVersion": 1, "source": "resident-wgc", "processId": pid,
        "result": result, "label": label, "tabCount": len(pages), "tabs": pages,
        "currencyTab": currency or None, "currencyImage": descriptor, "verifiedAt": current["capturedAt"],
        "elapsedMs": task.elapsed_milliseconds(),
    }}
