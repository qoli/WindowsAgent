# Native inventory centres for placement and post-transfer identity checks.
X = [1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503]
Y = [823, 893, 963, 1033, 1103]
CLASSES = {"SKILL": "未切割的技能寶石", "SUPPORT": "未切割的輔助寶石", "SPIRIT": "未切割的精魂寶石"}

def header(gem):
    kind = CLASSES[gem["kind"]]
    return [kind, "通貨", "%s（等級 %d）" % (kind, gem["level"])]

def elapsed():
    ms = task.elapsed_milliseconds()
    if ms >= 180000:
        fail("WITHDRAW_DEADLINE")
    return ms

def event(phase, state, item={}):
    stream.emit(type="action.poe2.withdraw", payload={
        "phase": phase, "method": state["method"], "verified": state["done"], "elapsedMs": elapsed(),
        "sourceRow": item.get("sourceRow", 0), "sourceColumn": item.get("sourceColumn", 0),
        "inventoryRow": item.get("inventoryRow", 0),
        "inventoryColumn": item.get("inventoryColumn", 0),
        "capturedAt": state["stamp"],
    })

def fresh(state, obs, stamp):
    elapsed()
    if obs["processId"] != state["pid"]:
        fail("WITHDRAW_PID_CHANGED")
    if not stamp.endswith("Z") or stamp[:-1] <= state["stamp"][:-1]:
        fail("WITHDRAW_STALE_FRAME")
    state["stamp"] = stamp

def panel(state):
    p = action.call(id="poe2/snapshot-panel", inputs={"verifyLayout": "GEMS_VISIBLE"})
    fresh(state, p, p["capturedAt"])
    if p["panel"] != "STASH" or p["layout"] != "GEMS_VISIBLE" or p["selected"] != state["index"]:
        fail("WITHDRAW_WRONG_TAB")
    if p["tabCount"] != state.get("tabs", p["tabCount"]) or p["tabCount"] < p["selected"]:
        fail("WITHDRAW_TABS_CHANGED")
    state["tabs"] = p["tabCount"]

def sweep(state, obs):
    times = obs["times"]
    if obs["source"] != "resident-wgc" or not times or times[0][:-1] <= state["stamp"][:-1]:
        fail("WITHDRAW_STALE_SWEEP")
    fresh(state, obs, times[-1])
    return obs["cells"]

def bag(state):
    cells = sweep(state, action.call(id="poe2/inventory-grid", inputs={"layout": "KEYBOARD"}))
    if len(cells) != 60 or "UNKNOWN" in cells:
        fail("WITHDRAW_BAG_UNCERTAIN")
    return cells

def occupancy(slots):
    if not slots or len(slots) > 84 or len(slots)%12:
        fail("WITHDRAW_BAD_GROUPS")
    for i, slot in enumerate(slots):
        if slot["state"] == "UNKNOWN" or slot["row"] != i//12+1 or slot["column"] != i%12+1:
            fail("WITHDRAW_STASH_UNCERTAIN")
    return [s["state"] for s in slots]

def read_slots(state):
    obs = action.call(id="poe2/stash-grid", inputs={"layout": "GEMS_VISIBLE"})
    slots = sweep(state, obs)
    wrap = obs.get("gemContinuationRow", 0)
    if wrap and (wrap < 2 or wrap*12 > len(slots)):
        fail("WITHDRAW_BAD_GROUPS")
    for i, slot in enumerate(slots):
        row = i//12+1
        y = 322+107*(row-1) - (43 if wrap and row >= wrap else 0)
        if slot["x"] != 72+64*(i%12) or slot["y"] != y:
            fail("WITHDRAW_SOURCE_GEOMETRY")
    return slots, wrap

def verify_board(state):
    slots, wrap = read_slots(state)
    if occupancy(slots) != state["stash"] or wrap != state["wrap"]:
        fail("WITHDRAW_STASH_CHANGED")
    if bag(state) != state["bag"]:
        fail("WITHDRAW_BAG_CHANGED")
    panel(state)
    return slots

def dest_index(item):
    return (item["inventoryRow"]-1)*12+item["inventoryColumn"]-1

def destinations(state, args):
    # Never predict a QUICK destination. Only the post-click grid can tell.
    free = [i for i, cell in enumerate(state["bag"]) if cell == "EMPTY"]
    if "method" not in args:
        # Existing v2 requests reserve empty bottom-row cells from the left.
        free = [i for i in free if i >= 48]
    if len(free) < len(args["gems"]):
        fail("WITHDRAW_NO_SPACE")
    if state["method"] == "QUICK":
        return []
    if "method" not in args:
        return free[:len(args["gems"])]
    dests = []
    for gem in args["gems"]:
        dst = dest_index(gem)
        if dst in dests or dst not in free:
            fail("WITHDRAW_DESTINATION_CONFLICT")
        dests.append(dst)
    return dests

def assign(item, dst):
    item["inventoryRow"], item["inventoryColumn"] = dst//12+1, dst%12+1

def reserve(state, requests, count, dests):
    event("SCAN", state)
    scan = action.call(id="poe2/stash-scan", inputs={
        "mode": "ITEMS", "layout": "GEMS_VISIBLE", "modifier": state["modifier"],
        "expectedProcessId": state["pid"], "maxProbes": count,
    })
    fresh(state, scan, scan["verifiedTimes"][-1])
    if scan["result"] != "COMPLETE" or scan["source"] != "resident-wgc" or scan["copied"] != count or scan["occupied"] != count:
        fail("WITHDRAW_COUNT_MISMATCH")
    state["stash"] = occupancy(scan["cells"])
    state["wrap"] = scan.get("gemContinuationRow", 0)
    available = {}
    for i, slot in enumerate(scan["cells"]):
        if slot["state"] == "OCCUPIED":
            if slot.get("copy") != "FRESH" or slot.get("width") != 1 or slot.get("height") != 1:
                fail("WITHDRAW_HEADER_MISSING")
            available[i] = [slot["itemClass"], slot["rarity"], slot["name"]]
    if len(available) != count:
        fail("WITHDRAW_COUNT_MISMATCH")
    items, by_source = [], {}
    for i, req in enumerate(requests):
        want = header(req)
        matches = [j for j in available if available[j] == want]
        if not matches:
            fail("WITHDRAW_MISSING_GEM: request %d" % (i+1))
        src = max(matches)
        available.pop(src)
        item = dict(req, sourceRow=src//12+1, sourceColumn=src%12+1)
        if dests:
            assign(item, dests[i])
        items.append(item)
        by_source[src] = item
    return items, by_source

def removed(before, actual, src, wrap, next_wrap):
    # Closing a gap may shift the continuation, never the following group.
    row = src//12+1
    paired = wrap and row in [wrap-1, wrap]
    end = (wrap if paired else row)*12
    gap = list(before)
    gap[src] = "EMPTY"
    closed = before[:src]+before[src+1:end]+["EMPTY"]+before[end:]
    if next_wrap == wrap and (actual == gap or actual == closed):
        return True
    # An emptied last row can disappear. This removes the wrap itself
    # (13 -> 12), or moves it up when an earlier level group disappears.
    expected = 0 if paired else wrap-1 if wrap and row < wrap else wrap
    return (next_wrap == expected and "OCCUPIED" not in closed[end-12:end] and
            actual == closed[:end-12]+closed[end:])

def park(state):
    action.call(id="poe2/stash-move", inputs=state["park"])
    task.sleep(milliseconds=180)

def target(state, item):
    return {"expectedProcessId": state["pid"], "x": X[item["inventoryColumn"]-1], "y": Y[item["inventoryRow"]-1]}

def quick(state, item, point):
    action.call(id="poe2/gem-quick-click", inputs=dict(point, modifier=state["modifier"]))
    park(state)
    event("FIND_DESTINATION", state, item)
    panel(state)
    after = bag(state)
    before = state["bag"]
    changed = [i for i in range(60) if before[i] != after[i]]
    if len(changed) != 1 or before[changed[0]] != "EMPTY" or after[changed[0]] != "OCCUPIED":
        fail("WITHDRAW_QUICK_BAG_DELTA")
    assign(item, changed[0])
    dest = target(state, item)
    action.on_failure(id="poe2/stash-move", inputs=state["park"])
    action.call(id="poe2/inventory-move", inputs=dest)
    task.sleep(milliseconds=160)
    copied = action.call(id="poe2/inventory-copy", inputs=dict(dest, modifier=state["modifier"]))
    if copied["status"] != "FRESH" or copied["fields"] != header(item):
        fail("WITHDRAW_DESTINATION_MISMATCH")
    action.clear_on_failure()

def positioned(state, item, x, y):
    pid = state["pid"]
    action.call(id="poe2/gem-pick", inputs={"expectedProcessId": pid, "x": (x*3+2)//4, "y": (y*3+2)//4})
    event("CARRY", state, item)
    action.call(id="poe2/inventory-move", inputs=target(state, item))
    placed = action.call(id="poe2/place-held-gem", inputs={
        "expectedProcessId": pid, "tabIndex": state["index"],
        "inventoryRow": item["inventoryRow"], "inventoryColumn": item["inventoryColumn"],
        "kind": item["kind"], "level": item["level"], "modifier": state["modifier"],
    })
    fresh(state, placed, placed["verifiedAt"])
    if (placed["result"] != "VERIFIED" or placed["tabIndex"] != state["index"] or
        any([placed[k] != item[k] for k in ["kind", "level", "inventoryRow", "inventoryColumn"]])):
        fail("WITHDRAW_PLACEMENT_MISMATCH")

def transfer(state, item, src, slot):
    shortcut = state["method"] == "QUICK"
    if slot["state"] != "OCCUPIED" or (not shortcut and state["bag"][dest_index(item)] != "EMPTY"):
        fail("WITHDRAW_CONFLICT")
    x, y = slot["x"], slot["y"]
    point = {"expectedProcessId": state["pid"], "x": x, "y": y}
    event("CHECK_SOURCE", state, item)
    action.on_failure(id="poe2/stash-move", inputs=state["park"])
    start = elapsed()
    action.call(id="poe2/stash-move", inputs=point)
    task.sleep(milliseconds=140)
    copied = action.call(id="poe2/stash-copy", inputs=dict(point, modifier=state["modifier"]))
    if copied["status"] != "FRESH" or copied["fields"] != header(item)+["-"]:
        fail("WITHDRAW_SOURCE_CHANGED")
    event("QUICK_CLICK" if shortcut else "PICK", state, item)
    if elapsed()-start > 1500:
        fail("WITHDRAW_SOURCE_EXPIRED")
    # While an item might be held, never compensate by clicking or parking.
    action.clear_on_failure()
    if shortcut:
        quick(state, item, point)
    else:
        positioned(state, item, x, y)
    dst = dest_index(item)
    event("CHECK_BAG", state, item)
    expected = list(state["bag"])
    expected[dst] = "OCCUPIED"
    park(state)
    observed, wrap = read_slots(state)
    after = occupancy(observed)
    if not removed(state["stash"], after, src, state["wrap"], wrap):
        fail("WITHDRAW_STASH_DELTA")
    state["bag"], state["stash"], state["wrap"] = expected, after, wrap
    slots = verify_board(state)
    state["done"] += 1
    event("ITEM_VERIFIED", state, item)
    return slots

def main(ctx):
    args = ctx.inputs
    pid, count = args["expectedProcessId"], args["expectedCount"]
    if len(args["gems"]) >= count:
        fail("WITHDRAW_REQUIRE_REMAINING_GROUP")
    state = {"pid": pid, "index": args["tabIndex"], "stamp": "", "modifier": args["modifier"],
             "method": args.get("method", "POSITIONED"), "done": 0,
             "park": {"expectedProcessId": pid, "x": 440, "y": 1136}}
    panel(state)
    state["bag"] = bag(state)
    dests = destinations(state, args)
    items, by_source = reserve(state, args["gems"], count, dests)
    slots = verify_board(state)
    event("PLANNED", state)
    apply = args["mode"] == "APPLY"
    if apply:
        for src in reversed(sorted(by_source.keys())):
            slots = transfer(state, by_source[src], src, slots[src])
        task.sleep(milliseconds=120)
        verify_board(state)
        event("VERIFIED", state)
    return {"schemaVersion": 1, "source": "resident-wgc", "processId": pid, "tabIndex": state["index"],
            "mode": args["mode"], "method": state["method"], "result": "VERIFIED" if apply else "PLANNED",
            "initialCount": count, "remainingCount": len([s for s in state["stash"] if s == "OCCUPIED"]),
            "verified": state["done"], "items": items, "verifiedAt": state["stamp"], "elapsedMs": elapsed()}
