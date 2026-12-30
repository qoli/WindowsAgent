X = [1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503]
Y = [823, 893, 963, 1033, 1103]

def fresh(s, obs, stamp):
    if task.elapsed_milliseconds() >= 60000:
        fail("RETURN_DEADLINE")
    if obs["processId"] != s["pid"] or not stamp.endswith("Z") or stamp[:-1] <= s["at"][:-1]:
        fail("RETURN_STALE")
    s["at"] = stamp

def event(s, phase):
    stream.emit(type="action.poe2.return-item", payload=dict(s["item"], phase=phase, capturedAt=s["at"]))

def panel(s):
    a = s["item"]
    p = action.call(id="poe2/snapshot-panel", inputs=dict(verifyLayout=a["layout"],
        expectedTab=dict(index=a["tabIndex"], count=a["tabCount"])))
    fresh(s, p, p["capturedAt"])
    if (p["panel"] != "STASH" or p["inputMode"] != "KEYBOARD" or p["layout"] != a["layout"] or
        p["selected"] != a["tabIndex"] or p["tabCount"] != a["tabCount"]):
        fail("RETURN_PAGE")

def park(s):
    action.call(id="poe2/stash-move", inputs=s["footer"])
    task.sleep(milliseconds=180)

def sweep(s, obs, frames, count):
    if obs["source"] != "resident-wgc" or len(obs["times"]) != frames or len(obs["cells"]) != count:
        fail("RETURN_SWEEP")
    for stamp in obs["times"]:
        fresh(s, obs, stamp)
    return obs["cells"]

def board(s):
    panel(s)
    bag = sweep(s, action.call(id="poe2/inventory-grid", inputs=dict(
        layout="KEYBOARD_FRAME", expectedProcessId=s["pid"], after=s["at"])), 1, 60)
    stash = []
    n, pitch = s["n"], 840//s["n"]
    for layout in (["QUAD_TOP", "QUAD_BOTTOM"] if n == 24 else ["NORMAL"]):
        slots = sweep(s, action.call(id="poe2/stash-grid", inputs=dict(layout=layout)), 1, 12*n)
        for cell in slots:
            r, c = len(stash)//n, len(stash)%n
            if (cell["row"], cell["column"], cell["x"], cell["y"]) != (r+1, c+1, 23+pitch//2+c*pitch, 168+(pitch+1)//2+r*pitch):
                fail("RETURN_GEOMETRY")
            stash.append(cell["state"])
    panel(s)
    return bag, stash

def highlight(s, bag):
    a = s["item"]
    obs = action.call(id="poe2/return-item-highlight", inputs=dict(
        layout="BACKPACK" if bag else a["layout"], width=a["width"], height=a["height"],
        row=a["inventoryRow"] if bag else a["row"], column=a["inventoryColumn"] if bag else a["column"]))
    fresh(s, obs, obs["capturedAt"])
    if obs["source"] != "resident-wgc" or not obs["matches"]:
        fail("RETURN_ORIGIN" if bag else "RETURN_PREVIEW")

def copy_item(s, point):
    copied = action.call(id="poe2/gear-copy", inputs=dict(point, modifier=s["modifier"]))
    if copied["status"] != "FRESH" or copied["fingerprint"] != s["item"]["fingerprint"]:
        fail("RETURN_IDENTITY")
    if copied["fields"][1] not in ["中", "普通", "一般", "Normal", "魔法", "Magic", "稀有", "Rare", "傳奇", "Unique"]:
        fail("RETURN_UNSUPPORTED")
    for group in copied["sections"]:
        for line in group:
            if line.lower().replace("：", ":").strip().startswith(("stack size:", "堆疊數量:", "註記:", "備註:", "note:", "標價:")):
                fail("RETURN_UNSUPPORTED")

def area(row, column, width, height, cols, rows):
    if row+height-1 > rows or column+width-1 > cols:
        fail("RETURN_BOUNDS")
    return [r*cols+c for r in range(row-1, row-1+height) for c in range(column-1, column-1+width)]

def click(s, point, phase, start):
    if task.elapsed_milliseconds()-start > 1500 or task.elapsed_milliseconds() >= 60000:
        fail("RETURN_EXPIRED")
    event(s, phase)
    action.call(id="poe2/return-item-click", inputs=point)
    park(s)

def has_space(stash, n, w, h):
    for r in range(n-h+1):
        for c in range(n-w+1):
            if stash[r*n+c] == "EMPTY" and all([stash[i] == "EMPTY" for i in area(r+1, c+1, w, h, n, n)]):
                return True
    return False

def quick_return(s, source, start, before, bag, result):
    # Ctrl-click leaves placement to the game. There is never a held-item phase.
    panel(s)
    event(s, "QUICK_PENDING")
    if task.elapsed_milliseconds()-start > 1500 or task.elapsed_milliseconds() >= 60000:
        fail("RETURN_EXPIRED")
    receipt = action.call(id="poe2/return-item-quick-click", inputs=dict(source, modifier=s["modifier"]))
    if (not receipt["ctrlVerified"] or not receipt["released"] or receipt["modifier"] != s["modifier"] or
        (receipt["screenX"], receipt["screenY"]) != (source["x"], source["y"])):
        fail("RETURN_GESTURE")
    park(s)
    after = board(s)
    if after == before:
        task.sleep(milliseconds=120)
        after = board(s)
    if after[0] != bag:
        fail("RETURN_BAG_DELTA")
    n, a, stash = s["n"], s["item"], before[1]
    changed = [i for i in range(n*n) if stash[i] != after[1][i]]
    if len(changed) != a["width"]*a["height"]:
        fail("RETURN_STASH_DELTA")
    r, c = changed[0]//n+1, changed[0]%n+1
    if changed != area(r, c, a["width"], a["height"], n, n):
        fail("RETURN_STASH_DELTA")
    for i in changed:
        if stash[i] != "EMPTY" or after[1][i] != "OCCUPIED":
            fail("RETURN_STASH_DELTA")
    a.update(row=r, column=c)
    event(s, "QUICK_MOVED")
    pitch = 840//n
    target = dict(expectedProcessId=s["pid"], x=23+pitch//2+(c-1)*pitch, y=168+(pitch+1)//2+(r-1)*pitch)
    action.call(id="poe2/stash-move", inputs=target)
    task.sleep(milliseconds=100)
    copy_item(s, target)
    park(s)
    panel(s)
    event(s, "VERIFIED")
    return dict(result, row=r, column=c, result="VERIFIED", verifiedAt=s["at"])

def main(ctx):
    a = ctx.inputs
    n = 24 if a["layout"] == "QUAD" else 12
    pid, w, h = a["expectedProcessId"], a["width"], a["height"]
    br, bc = a["inventoryRow"], a["inventoryColumn"]
    quick = a["mode"] == "QUICK"
    if a["tabIndex"] > a["tabCount"]:
        fail("RETURN_PAGE")
    src = area(br, bc, w, h, 12, 5)
    item = {k:a[k] for k in ["layout", "tabIndex", "tabCount", "inventoryRow", "inventoryColumn", "width", "height", "fingerprint"]}
    if not quick:
        r, c = a["row"], a["column"]
        dst = area(r, c, w, h, n, n)
        item.update(row=r, column=c)
    s = dict(pid=pid, n=n, item=item, modifier=a["modifier"], at=a.get("reviewedAt", ""),
             footer=dict(expectedProcessId=pid, x=440, y=1136))
    source = dict(expectedProcessId=pid, x=X[bc-1], y=Y[br-1])
    panel(s)
    event(s, "QUICK_CHECK" if quick else "CHECK")
    park(s)
    before = board(s)
    bag, stash = list(before[0]), list(before[1])
    for i in src:
        if bag[i] != "OCCUPIED":
            fail("RETURN_SOURCE")
        bag[i] = "EMPTY"
    if quick:
        if not has_space(stash, n, w, h):
            fail("RETURN_VACANCY")
    else:
        for i in dst:
            if stash[i] != "EMPTY":
                fail("RETURN_VACANCY")
    if a["mode"] == "APPLY" and board(s) != before:
        fail("RETURN_CHANGED")
    action.on_failure(id="poe2/stash-move", inputs=s["footer"])
    action.call(id="poe2/inventory-move", inputs=source)
    task.sleep(milliseconds=100)
    start = task.elapsed_milliseconds()
    highlight(s, True)
    copy_item(s, source)
    action.clear_on_failure()
    result = dict(item, processId=pid, source="resident-wgc", mode=a["mode"], modifier=s["modifier"])
    if quick:
        return quick_return(s, source, start, before, bag, result)
    if a["mode"] == "PREVIEW":
        park(s)
        if board(s) != before:
            fail("RETURN_CHANGED")
        event(s, "PLANNED")
        return dict(result, result="PLANNED", verifiedAt=s["at"])

    pitch = 840//n
    target = dict(expectedProcessId=pid, x=23+pitch//2+(c-1)*pitch, y=168+(pitch+1)//2+(r-1)*pitch)
    # Aim at the physical point to which ClickReference will round.
    dx, dy = 23+(2*c-2+w)*pitch//2, 168+(2*r-2+h)*pitch//2
    drop = dict(expectedProcessId=pid, x=(dx*3+2)//4, y=(dy*3+2)//4)
    click(s, dict(expectedProcessId=pid, x=(source["x"]*3+2)//4, y=(source["y"]*3+2)//4), "PICK_PENDING", start)
    if board(s) != (bag, stash):
        fail("RETURN_PICK_DELTA")
    action.call(id="poe2/return-item-aim", inputs=dict(expectedProcessId=pid, x=drop["x"]*4//3, y=drop["y"]*4//3))
    task.sleep(milliseconds=160)
    highlight(s, False)
    event(s, "HELD")
    panel(s)
    start = task.elapsed_milliseconds()
    highlight(s, False)
    click(s, drop, "PLACE_PENDING", start)
    for i in dst:
        stash[i] = "OCCUPIED"
    if board(s) != (bag, stash):
        fail("RETURN_PLACE_DELTA")
    action.call(id="poe2/stash-move", inputs=target)
    task.sleep(milliseconds=160)
    box = action.call(id="poe2/stash-footprint", inputs=dict(layout=a["layout"], row=r, column=c, checkOrigin=True))
    fresh(s, box, box["capturedAt"])
    if (box["width"], box["height"]) != (w, h):
        fail("RETURN_FOOTPRINT")
    copy_item(s, target)
    park(s)
    if board(s) != (bag, stash):
        fail("RETURN_FINAL_DELTA")
    event(s, "VERIFIED")
    return dict(result, result="VERIFIED", verifiedAt=s["at"])
