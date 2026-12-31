# One pinned, already open personal stash page. No tab selection, merchant,
# salvage, pickup, drop or recovery clicks.
BAG_X = [1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503]
BAG_Y = [823, 893, 963, 1033, 1103]
def elapsed(s):
    ms = task.elapsed_milliseconds() - s["started"]
    if ms >= 300000:
        fail("WITHDRAW_DEADLINE")
    return ms

def event(s, phase, item={}):
    payload = {
        "mode": s["mode"], "phase": phase, "tabIndex": s["index"],
        "processed": s["done"], "row": item.get("row", 0), "column": item.get("column", 0),
        "inventoryRow": item.get("inventoryRow", 0), "inventoryColumn": item.get("inventoryColumn", 0),
        "capturedAt": s["stamp"], "elapsedMs": elapsed(s),
    }
    if "sweeps" in s:
        for k in ["sweeps","gridMs","bagMs","panelMs"]:
            payload[k] = s[k]
    if "batch" in s and phase in ["QUICK_CLICK", "ITEM_VERIFIED"]:
        payload["batch"] = s["batch"]
    stream.emit(type="action.poe2.stash-withdraw", payload=payload)

def fresh(s, obs, stamp):
    elapsed(s)
    if obs["processId"] != s["pid"]:
        fail("WITHDRAW_PID_CHANGED")
    if not stamp.endswith("Z") or stamp[:-1] <= s["stamp"][:-1]:
        fail("WITHDRAW_STALE_FRAME")
    s["stamp"] = stamp

def panel(s):
    args = {"verifyLayout": s["layout"]}
    if s["mode"] == "WITHDRAW":
        args["expectedTab"] = dict(index=s["index"], count=s["tabs"])
    obs = action.call(id="poe2/snapshot-panel", inputs=args)
    fresh(s, obs, obs["capturedAt"])
    if obs["panel"] != "STASH" or obs["layout"] != s["layout"] or obs["selected"] != s["index"]:
        fail("WITHDRAW_WRONG_TAB")
    if obs["tabCount"] < s["index"] or obs["tabCount"] != s.get("tabs", obs["tabCount"]):
        fail("WITHDRAW_TABS_CHANGED")
    s["tabs"] = obs["tabCount"]

def park(s, verify_panel=False, burst=False):
    action.call(id="poe2/stash-move", inputs=s["footer"])
    if burst:
        # Fence both terminal grids with a page frame taken after settling.
        task.sleep(milliseconds=450)
        panel(s)
    elif verify_panel:
        start = elapsed(s)
        panel(s)
        remaining = 100 - (elapsed(s) - start)
        if remaining > 0:
            task.sleep(milliseconds=remaining)
    else:
        task.sleep(milliseconds=180)

def sweep(s, obs, frames):
    if obs["source"] != "resident-wgc" or len(obs["times"]) != frames:
        fail("WITHDRAW_BAD_SWEEP")
    for stamp in obs["times"]:
        fresh(s, obs, stamp)
    return obs

def source(s, item):
    pitch = 840//s["size"]
    return {"expectedProcessId": s["pid"], "x": 23+pitch//2+(item["column"]-1)*pitch,
            "y": 168+(pitch+1)//2+(item["row"]-1)*pitch}

def bag_frame(s):
    cells = sweep(s, action.call(id="poe2/inventory-grid", inputs=dict(
        layout="KEYBOARD_FRAME", expectedProcessId=s["pid"], after=s["stamp"])), 1)["cells"]
    if len(cells) != 60:
        fail("WITHDRAW_INCOMPLETE_BAG")
    return cells

def baseline_coverage(s, bag, delivered):
    # Only on entry, before any click. Never grant a caller-provided exception.
    owned, covered, tried = {}, {}, {}
    for item in delivered:
        start = (item["inventoryRow"]-1)*12+item["inventoryColumn"]-1
        for j in rectangle(start,12,item["width"],item["height"]):
            if j in owned or bag[j] == "EMPTY":
                fail("WITHDRAW_BASELINE_CONFLICT")
            owned[j] = (start,item)
    for i,value in enumerate(bag):
        if value != "UNKNOWN" or i in covered:
            continue
        # A previous delivery pins the only possible origin. Otherwise
        # inspect occupied upper-left candidates within the 2x4 envelope.
        first, prior = owned.get(i, (None,None))
        origins = [first] if prior else [i-y*12-x for y in range(min(3,i//12)+1)
            for x in range(min(1,i%12)+1) if bag[i-y*12-x]=="OCCUPIED"]
        for j in origins:
            if j in tried or j in covered or (not prior and j in owned):
                continue
            if len(tried)>=12:
                break
            tried[j] = True
            row,col = j//12,j%12
            point = dict(expectedProcessId=s["pid"],x=BAG_X[col],y=BAG_Y[row])
            action.call(id="poe2/inventory-move",inputs=point)
            task.sleep(milliseconds=160)
            box = action.call(id="poe2/stash-footprint",inputs=dict(
                layout="BACKPACK",row=row+1,column=col+1,checkOrigin=True))
            fresh(s,box,box["capturedAt"])
            w,h = box["width"],box["height"]
            if not w or not h or col+w>12 or row+h>5:
                continue
            area = rectangle(j,12,w,h)
            if i not in area or (prior and (w,h)!=(prior["width"],prior["height"])):
                continue
            if any([bag[k]=="EMPTY" or k in covered or (k in owned and owned[k][0]!=j) for k in area]):
                break
            copy = action.call(id="poe2/gear-copy",inputs=dict(point,modifier=s["modifier"]))
            if copy["status"]!="FRESH" or (prior and copy["fingerprint"]!=prior["fingerprint"]):
                break
            for k in area:
                covered[k] = True
            event(s,"BAG_FOOTPRINT",dict(inventoryRow=row+1,inventoryColumn=col+1))
            break
        if i not in covered:
            break
    return covered

def board(s, delivered=None):
    n = s["size"]
    slots = []
    codes = {"E":"EMPTY","O":"OCCUPIED","U":"UNKNOWN"}
    started = elapsed(s)
    for part in (["QUAD_TOP", "QUAD_BOTTOM"] if n == 24 else ["NORMAL"]):
        if s["mode"] == "WITHDRAW":
            grid = sweep(s, action.call(id="poe2/stash-grid", inputs=dict(layout=part, compact=True)), 1)
            if len(grid["states"]) != 12*n:
                fail("WITHDRAW_INCOMPLETE_GRID")
            pitch = 840//n
            first = len(slots)//n
            if (grid["layout"] != part or grid["xs"] != [23+pitch//2+x*pitch for x in range(n)] or
                grid["ys"] != [168+(pitch+1)//2+(first+y)*pitch for y in range(12)]):
                fail("WITHDRAW_GRID_GEOMETRY")
            slots.extend([codes[c] for c in grid["states"].elems()])
            continue
        cells = sweep(s, action.call(id="poe2/stash-grid", inputs={"layout": part}), 1)["cells"]
        if len(cells) != 12*n:
            fail("WITHDRAW_INCOMPLETE_GRID")
        for slot in cells:
            i = len(slots)
            p = source(s, slot)
            if (slot["row"], slot["column"], slot["x"], slot["y"]) != (1+i//n, 1+i%n, p["x"], p["y"]):
                fail("WITHDRAW_GRID_GEOMETRY")
            slots.append(slot["state"])
    scanned = elapsed(s)
    bag = []
    if s["mode"] == "WITHDRAW":
        bag = bag_frame(s)
        covered = {}
        if delivered != None and "UNKNOWN" in bag:
            panel(s)
            action.on_failure(id="poe2/stash-move", inputs=s["footer"])
            covered = baseline_coverage(s,bag,delivered)
            park(s)
            action.clear_on_failure()
            if bag_frame(s) != bag:
                fail("WITHDRAW_BASELINE_CHANGED")
        # A new uncertain cell can only participate in a complete gain.
        # Its actual origin, dimensions and contents must still be proved.
        before = s.get("bag", [])
        gained = [i for i,v in enumerate(bag) if before and before[i]=="EMPTY" and v!="EMPTY"]
        for i,v in enumerate(bag):
            if v!="UNKNOWN" or i in covered or (before and before[i]==v):
                continue
            if i in gained and len(gained)==s.get("expectedGain"):
                continue
            phase = "BAG_PENDING" if "expectedGain" in s else "BAG_PRECLICK"
            event(s,phase,dict(inventoryRow=i//12+1,inventoryColumn=i%12+1))
            fail("WITHDRAW_BAG_UNCERTAIN: %s R%dC%d" % (phase, i//12+1, i%12+1))
    bag_done = elapsed(s)
    panel(s)
    if s["mode"] == "WITHDRAW":
        s["sweeps"] = s.get("sweeps",0)+1
        s["gridMs"] = s.get("gridMs",0)+scanned-started
        s["bagMs"] = s.get("bagMs",0)+bag_done-scanned
        s["panelMs"] = s.get("panelMs",0)+elapsed(s)-bag_done
    return slots, bag

def unchanged(s):
    if board(s) != (s["stash"], s["bag"]):
        fail("WITHDRAW_BOARD_CHANGED")

def rectangle(start, cols, w, h):
    return [start+y*cols+x for y in range(h) for x in range(w)]

def claim(s, used, item):
    r, c = item["row"]-1, item["column"]-1
    n, w, h = s["size"], item["width"], item["height"]
    if r+h > n or c+w > n:
        fail("WITHDRAW_OUTSIDE_GRID")
    area = rectangle(r*n+c, n, w, h)
    for i in area:
        if i in used or s["stash"][i] == "EMPTY":
            fail("WITHDRAW_FOOTPRINT_CONFLICT")
        used[i] = True
    return area

def hover(s, item, point):
    action.call(id="poe2/stash-move", inputs=point)
    task.sleep(milliseconds=120)
    return footprint(s, item)

def footprint(s, item):
    box = action.call(id="poe2/stash-footprint", inputs={
        "layout": s["layout"], "row": item["row"], "column": item["column"], "checkOrigin": True,
    })
    fresh(s, box, box["capturedAt"])
    return box

def separate_singletons(s, item, point, issue, expected, proof):
    # A guard is not an extent. Re-establish both identities, target last.
    row, col = item["row"], item["column"]
    other = dict(row=row-int(issue == "ABOVE_GUARD"), column=col-int(issue == "LEFT_GUARD"))
    if min(other.values()) < 1:
        return None
    for cell in [item, other]:
        if s["stash"][(cell["row"]-1)*s["size"]+cell["column"]-1] != "OCCUPIED":
            return None
    event(s, "CHECK_NEIGHBOR", other)
    adjacent = source(s, other)
    box = hover(s, other, adjacent)
    if (box["width"], box["height"]) != (1, 1):
        return None
    neighbor = action.call(id="poe2/gear-copy", inputs=dict(adjacent, modifier=s["modifier"]))
    if neighbor["status"] != "FRESH":
        return None
    if expected:
        identity = (issue, neighbor["fingerprint"])
        if neighbor["fingerprint"] == expected["fingerprint"] or proof.get("required", identity) != identity:
            return None
        proof["neighbor"] = identity
        # The final move, settle, guarded measurement and copy share one window.
        proof["start"] = elapsed(s)
    box = hover(s, item, point)
    if box.get("issue") != issue or not box.get("singletonHighlight"):
        return None
    target = action.call(id="poe2/gear-copy", inputs=dict(point, modifier=s["modifier"]))
    if (target["status"] != "FRESH" or
        target["fingerprint"] == neighbor["fingerprint"]):
        return None
    return target

def inspect(s, item, expected=None, proof=None):
    point = source(s, item)
    first = hover(s, item, point)
    box = first
    if not box["width"] or not box["height"]:
        event(s, "SETTLE", item)
        settleStart = elapsed(s)
        task.sleep(milliseconds=120)
        box = footprint(s, item)
        if proof != None and box["width"] and box["height"]:
            proof["start"] = settleStart
        if (first.get("issue") in ["NO_HIGHLIGHT", "NON_RECTANGULAR"] and
            box.get("issue") in ["NO_HIGHLIGHT", "NON_RECTANGULAR"]):
            probeStart = elapsed(s)
            recovery = action.call(id="poe2/probe-item-footprint", inputs=dict(
                layout=s["layout"], row=item["row"], column=item["column"],
                expectedProcessId=s["pid"], after=s["stamp"], maxAttempts=2))
            fresh(s, recovery, recovery["capturedAt"])
            if recovery["result"] == "VERIFIED":
                box = recovery
                if proof != None:
                    # Child time starts after dispatch. Adding only the elapsed
                    # prefix before the verified landing conservatively charges
                    # dispatch, return to centre and the copy to the same window.
                    offset = recovery["attemptStartMs"]
                    if offset < 0 or offset > elapsed(s)-probeStart:
                        fail("WITHDRAW_PROBE_CLOCK")
                    proof["start"] = probeStart + max(0, offset-1)
    result = None
    width, height = box["width"], box["height"]
    if not width or not height:
        issue = box.get("issue")
        if (s["layout"] == "NORMAL" and issue in ["ABOVE_GUARD", "LEFT_GUARD"] and
            first.get("issue") == issue and first.get("singletonHighlight") and box.get("singletonHighlight") and
            (not expected or (expected["width"], expected["height"]) == (1, 1))):
            result = separate_singletons(s, item, point, issue, expected, proof)
            if result:
                width, height = 1, 1
    if not width or not height:
        gap = dict(item, reason="FOOTPRINT")
        if "issue" in box:
            gap["footprintIssue"] = box["issue"]
        return gap
    if result == None:
        result = action.call(id="poe2/gear-copy", inputs=dict(point, modifier=s["modifier"]))
    if result["status"] != "FRESH":
        return dict(item, reason="NO_UPDATE")
    fields = result["fields"]
    return dict(item, width=width, height=height, fingerprint=result["fingerprint"],
                itemClass=fields[0], rarity=fields[1], name=fields[2], sections=result["sections"])

def review(s, report=True):
    n = s["size"]
    items, unresolved, used = [], [], {}
    action.on_failure(id="poe2/stash-move", inputs=s["footer"])
    for i, occupancy in enumerate(s["stash"]):
        if occupancy == "EMPTY" or i in used:
            continue
        origin = {"row": 1+i//n, "column": 1+i%n}
        event(s, "READ", origin)
        item = inspect(s, origin)
        if "reason" in item:
            unresolved.append(item)
        else:
            claim(s, used, item)
            items.append(item)
            if report:
                s["done"] += 1
    park(s)
    action.clear_on_failure()
    unchanged(s)
    result = "PARTIAL" if unresolved else "COMPLETE"
    if report:
        event(s, result)
    return {"result": result, "items": items, "unresolved": unresolved}

def room(bag, pending):
    # Conservative packing check only. The game chooses the real positions.
    available = list(bag)
    for item in pending:
        w, h = item["width"], item["height"]
        fit = False
        for i in range(60):
            if i%12+w > 12 or i//12+h > 5 or available[i] != "EMPTY":
                continue
            area = rectangle(i, 12, w, h)
            if all([available[j] == "EMPTY" for j in area]):
                for j in area:
                    available[j] = "OCCUPIED"
                fit = True
                break
        if not fit:
            fail("WITHDRAW_NO_SPACE")

def transfer_point(s, req):
    if req.get("searched"):
        return source(s, req)
    # The host permits whole-cell centres. On even axes choose the
    # upper/left of the two nearest centres, never a cell boundary.
    return source(s, dict(row=req["row"]+(req["height"]-1)//2,
                          column=req["column"]+(req["width"]-1)//2))

def reviewed_copy(s, req):
    point = transfer_point(s, req)
    moved = action.call(id="poe2/stash-move", inputs=point)
    if (moved["observedX"], moved["observedY"]) != (point["x"], point["y"]):
        fail("WITHDRAW_CURSOR_CHANGED")
    task.sleep(milliseconds=120)
    copied = action.call(id="poe2/gear-copy", inputs=dict(point, modifier=s["modifier"]))
    if copied["status"] != "FRESH":
        return dict(reason="NO_UPDATE")
    return dict(fingerprint=copied["fingerprint"], name=copied["fields"][2])

def check_source(s, req, phase):
    key = (req["row"], req["column"])
    proof = {}
    if phase == "CHECK_SOURCE":
        proof["required"] = s["neighbors"].get(key)
    proof["start"] = elapsed(s)
    if req.get("searched"):
        observed = inspect(s, {"row": req["row"], "column": req["column"]}, req, proof)
    else:
        observed = reviewed_copy(s, req)
    reason = observed.get("reason")
    if not reason and phase == "CHECK_SOURCE" and proof.get("neighbor") != proof["required"]:
        reason = "NEIGHBOR_CHANGED"
    if not reason:
        if req.get("searched") and (observed["width"], observed["height"]) != (req["width"], req["height"]):
            reason = "SIZE"
        elif "itemName" in req and observed["name"] != req["itemName"]:
            reason = "NAME"
        elif observed["fingerprint"] != req["fingerprint"]:
            reason = "FINGERPRINT"
    if reason:
        fail("WITHDRAW_SOURCE_CHANGED phase=%s tab=%d origin=R%dC%d reason=%s issue=%s expected=%dx%d observed=%dx%d at=%s" % (
            phase, s["index"], req["row"], req["column"], reason, observed.get("footprintIssue", "NONE"),
            req["width"], req["height"], observed.get("width", 0), observed.get("height", 0), s["stamp"]))

    if phase == "PREFLIGHT" and "neighbor" in proof:
        s["neighbors"][key] = proof["neighbor"]
    return proof["start"]

def require_fresh_source(s, start):
    age = elapsed(s)-start
    if age < 0 or age > 1500:
        fail("WITHDRAW_SOURCE_EXPIRED ageMs=%d at=%s" % (age, s["stamp"]))

def map_deliveries(s, requests, bag):
    # The game chooses placement. The first unclaimed new cell in row-major
    # order is the top-left corner of an unclaimed rectangular footprint.
    gained = {}
    for i,value in enumerate(bag):
        if value == s["bag"][i]:
            continue
        if s["bag"][i] != "EMPTY" or value not in ["OCCUPIED","UNKNOWN"]:
            fail("WITHDRAW_BAG_DELTA R%dC%d" % (i//12+1,i%12+1))
        gained[i] = True
    if len(gained) != s["expectedGain"]:
        fail("WITHDRAW_BAG_DELTA expected=%d actual=%d" % (s["expectedGain"],len(gained)))
    unmatched = {}
    for i,req in enumerate(requests):
        unmatched.setdefault(req["fingerprint"],[]).append(i)
    measured = [None]*len(requests)
    action.on_failure(id="poe2/stash-move", inputs=s["footer"])
    for dst in range(60):
        if dst not in gained:
            continue
        row,col = dst//12,dst%12
        event(s,"CHECK_DESTINATION",dict(inventoryRow=row+1,inventoryColumn=col+1))
        point = dict(expectedProcessId=s["pid"],x=BAG_X[col],y=BAG_Y[row])
        action.call(id="poe2/inventory-move",inputs=point)
        task.sleep(milliseconds=90)
        copied = action.call(id="poe2/gear-copy",inputs=dict(point,modifier=s["modifier"]))
        if copied["status"]!="FRESH" or not unmatched.get(copied["fingerprint"]):
            fail("WITHDRAW_DESTINATION_MISMATCH R%dC%d" % (row+1,col+1))
        index = unmatched[copied["fingerprint"]].pop(0)
        req = requests[index]
        w,h = req["width"],req["height"]
        area = rectangle(dst,12,w,h)
        if col+w>12 or row+h>5 or any([k not in gained for k in area]):
            fail("WITHDRAW_BAG_SHAPE R%dC%d" % (row+1,col+1))
        if any([bag[k]=="UNKNOWN" for k in area]):
            box = action.call(id="poe2/stash-footprint",inputs=dict(
                layout="BACKPACK",row=row+1,column=col+1,checkOrigin=True))
            fresh(s,box,box["capturedAt"])
            if (box["width"],box["height"]) != (w,h):
                fail("WITHDRAW_DESTINATION_SHAPE R%dC%d" % (row+1,col+1))
        for k in area:
            gained.pop(k)
        receipt = {k:v for k,v in req.items() if k not in ["itemName","searched"]}
        measured[index] = dict(receipt,inventoryRow=row+1,inventoryColumn=col+1)
    if gained or None in measured:
        fail("WITHDRAW_BAG_DELTA")
    park(s,True)
    action.clear_on_failure()
    return measured

def resolve(s, entries):
    # Preserve the guarded search path for entries without reviewed geometry.
    if all(["row" in e for e in entries]):
        return entries
    page = review(s, False)
    requests = []
    for e in entries:
        if "row" in e:
            requests.append(e)
            continue
        matches = [v for v in page["items"] if v["name"] == e["itemName"] and
                   ("fingerprint" not in e or v["fingerprint"] == e["fingerprint"])]
        if len(matches) < e["quantity"]:
            fail("WITHDRAW_NOT_FOUND")
        if len(matches) > e["quantity"] or (page["unresolved"] and "fingerprint" not in e):
            fail("WITHDRAW_AMBIGUOUS")
        for v in matches:
            source_item = {k:v[k] for k in ["row","column","width","height","fingerprint"]}
            requests.append(dict(source_item, itemName=e["itemName"], searched=True))
    return requests

def preflight(s, args, immediate=False):
    total = 0
    for entry in args["items"]:
        total += entry.get("quantity", 1)
    if total > 12:
        fail("WITHDRAW_BATCH_SIZE")
    requests = resolve(s, args["items"])
    event(s, "PREFLIGHT")
    used = {}
    areas = [claim(s, used, req) for req in requests]
    room(s["bag"], requests)
    shapes = {}
    for i,req in enumerate(requests):
        if not req.get("searched") and any([s["stash"][j]!="OCCUPIED" for j in areas[i]]):
            fail("WITHDRAW_SOURCE_UNCERTAIN tab=%d origin=R%dC%d" % (s["index"], req["row"], req["column"]))
        shape = (req["width"],req["height"])
        if shapes.setdefault(req["fingerprint"],shape) != shape:
            fail("WITHDRAW_FINGERPRINT_SHAPE")
    # A lone reviewed target on this page needs just one source copy,
    # immediately before dispatch. Revisited pages must rebind identity.
    if immediate and len(requests)==1 and not requests[0].get("searched"):
        unchanged(s)
        event(s, "READY")
        return requests, areas
    action.on_failure(id="poe2/stash-move", inputs=s["footer"])
    for req in requests:
        start = check_source(s,req,"PREFLIGHT")
        if len(requests)>1:
            require_fresh_source(s,start)
    park(s)
    action.clear_on_failure()
    unchanged(s)
    event(s, "READY")
    return requests, areas

def withdraw(s, args, units):
    requests, areas = preflight(s, args, immediate=True)
    return take_checked(s, requests, areas, units)

def take_checked(s, requests, areas, units, revisit=False):
    if not requests or len(areas)!=len(requests) or (units and len(units)!=len(requests)):
        fail("WITHDRAW_BATCH_MISMATCH")
    expected = list(s["stash"])
    s["expectedGain"] = 0
    for area in areas:
        s["expectedGain"] += len(area)
        for cell in area:
            expected[cell] = "EMPTY"
    # A return from another tab invalidates the original hovers. A single
    # targeted transfer retains its immediate source and neighbour proof.
    single = len(requests)==1
    if revisit or single or s["neighbors"]:
        action.on_failure(id="poe2/stash-move", inputs=s["footer"])
        for req in requests:
            event(s,"CHECK_SOURCE",req)
            start = check_source(s,req,"CHECK_SOURCE")
            require_fresh_source(s,start)
        if not single:
            panel(s)
        action.clear_on_failure()
    # All items were checked before the first mutation. No per-item board
    # reads, post-click parking or inferred placement inside this burst.
    origins = []
    for i,req in enumerate(requests):
        point = transfer_point(s,req)
        if not single:
            start = elapsed(s)
            moved = action.call(id="poe2/stash-move",inputs=point)
            if (moved["observedX"], moved["observedY"]) != (point["x"], point["y"]):
                fail("WITHDRAW_CURSOR_CHANGED")
            task.sleep(milliseconds=50)
        if units:
            s["batch"] = dict(units[i],tabIndex=s["index"],sourceRow=req["row"],sourceColumn=req["column"])
            origins.append(s["batch"])
        event(s,"QUICK_CLICK",req)
        require_fresh_source(s,start)
        action.call(id="poe2/withdraw-item",inputs=dict(point,modifier=s["modifier"]))
    park(s,True,burst=not single)
    stash,bag = board(s)
    if stash!=expected:
        fail("WITHDRAW_STASH_DELTA cells=%s" % [i+1 for i,v in enumerate(stash) if v!=expected[i]])
    measured = map_deliveries(s,requests,bag)
    s["stash"],s["bag"] = stash,bag
    s.pop("expectedGain")
    for i,moved in enumerate(measured):
        if units:
            s["batch"] = dict(origins[i],inventoryRow=moved["inventoryRow"],inventoryColumn=moved["inventoryColumn"])
            moved["batch"] = s["batch"]
        s["done"] += 1
        event(s,"ITEM_VERIFIED",moved)
    event(s,"VERIFIED")
    return dict(result="VERIFIED",items=measured,verified=s["done"])

def begin_withdrawal(args, after="", delivered=[]):
    pid = args["expectedProcessId"]
    s = {"neighbors": {}, "started": task.elapsed_milliseconds(), "pid": pid, "mode": args["mode"], "layout": args["layout"], "index": args["tabIndex"],
         "size": 24 if args["layout"] == "QUAD" else 12, "modifier": args["modifier"],
         "footer": {"expectedProcessId": pid, "x": 440, "y": 1136}, "stamp": after, "done": 0}
    if s["mode"] == "WITHDRAW":
        if args["confirmation"] != "WITHDRAW_TO_BACKPACK_ONLY":
            fail("WITHDRAW_CONFIRMATION_REQUIRED")
        s["tabs"] = args["tabCount"]
    panel(s)
    event(s, "BASELINE")
    park(s)
    strict = "requireEmptyAfter" in args or "preserveBagAfter" in args
    s["stash"], s["bag"] = board(s, None if strict else delivered)
    if "requireEmptyAfter" in args:
        if s["bag"]!=["EMPTY"]*60:
            fail("WITHDRAW_BAG_NOT_EMPTY")
        event(s,"EMPTY_VERIFIED")
    return s

def withdraw_page(args, after="", units=[]):
    s = begin_withdrawal(args, after)
    baseline = s["bag"]
    result = review(s) if s["mode"] == "REVIEW" else withdraw(s, args, units)
    if "preserveBagAfter" in args:
        result["bagBaseline"] = baseline
    return dict(result, schemaVersion=1, source="resident-wgc", processId=s["pid"], layout=s["layout"],
                tabIndex=s["index"], tabCount=s["tabs"], mode=s["mode"], modifier=s["modifier"],
                verifiedAt=s["stamp"], elapsedMs=elapsed(s))

def main(ctx):
    args = ctx.inputs
    if "preserveBagAfter" in args:
        if "requireEmptyAfter" in args or len(args["items"]) != 1 or "itemName" in args["items"][0]:
            fail("WITHDRAW_BASELINE_PLAN")
        return withdraw_page(args,args["preserveBagAfter"])
    return withdraw_page(args,args.get("requireEmptyAfter",""))
