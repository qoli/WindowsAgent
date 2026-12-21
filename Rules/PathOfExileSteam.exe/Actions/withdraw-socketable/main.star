X = [1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503]
Y = [823, 893, 963, 1033, 1103]

def fresh(s, r):
    at = r["capturedAt"]
    if r["processId"] != s["pid"] or not at.endswith("Z") or at[:-1] <= s["at"][:-1]:
        fail("SOCKETABLE_STALE_OR_FOREIGN")
    s["at"] = at

def phase(s, name):
    stream.emit(type="action.poe2.withdraw-socketable", payload=dict(phase=name, capturedAt=s["at"]))

def panel(s):
    p = action.call(id="poe2/snapshot-panel", inputs=dict(verifyLayout="SOCKETABLES", expectedTab=s["tab"]))
    fresh(s, p)
    if (p.get("stashKind") or p["panel"] != "STASH" or p["inputMode"] != "KEYBOARD" or
        p["layout"] != "SOCKETABLES" or p["selected"] != s["tab"]["index"] or
        p["tabCount"] != s["tab"]["count"] or p.get("section") != s["item"]["section"]):
        fail("SOCKETABLE_PANEL")

def source(s, empty=False):
    item = s["item"]
    section = item["section"]
    r = action.call(id="poe2/stash-special", inputs=dict(layout="SOCKETABLES", section=section))
    fresh(s, r)
    if r["measurement"] != "FIXED_SLOTS" or r["checked"] != [67,61,48,31,17][section-1]:
        fail("SOCKETABLE_LAYOUT")
    hits = [c for c in r["candidates"] if (c["row"],c["column"]) == (item["row"],item["column"])]
    if empty:
        if hits:
            fail("SOCKETABLE_SOURCE_NOT_EMPTY")
        return
    if len(hits) != 1 or hits[0]["state"] != "OCCUPIED":
        fail("SOCKETABLE_SOURCE")
    return dict(expectedProcessId=s["pid"], x=hits[0]["x"], y=hits[0]["y"])

def bag(s):
    r = action.call(id="poe2/settled-backpack", inputs=dict(expectedProcessId=s["pid"], after=s["at"]))
    fresh(s, r)
    if r["source"] != "resident-wgc" or len(r["cells"]) != 60 or "UNKNOWN" in r["cells"]:
        fail("SOCKETABLE_BAG_UNCERTAIN")
    return r["cells"]

def check(item, copy):
    if (copy["status"] != "FRESH" or copy["fingerprint"] != item["fingerprint"] or
        copy["fields"] != ["增幅", "通貨", item["name"]] or len(copy["sections"]) < 2 or not copy["sections"][1]):
        fail("SOCKETABLE_IDENTITY")
    line = copy["sections"][1][0]
    parts = line[len("堆疊數量: "):].split("/")
    if (not line.startswith("堆疊數量: ") or len(parts) != 2 or
        [v.strip() for v in parts] != [str(item["stackSize"]),str(item["stackLimit"])]):
        fail("SOCKETABLE_STACK")

def park(footer):
    action.call(id="poe2/stash-move", inputs=footer)
    task.sleep(milliseconds=220)

def main(ctx):
    a = ctx.inputs
    item, pid = a["item"], a["expectedProcessId"]
    if a["tabIndex"] > a["tabCount"] or item["stackSize"] > item["stackLimit"]:
        fail("SOCKETABLE_PLAN")
    s = dict(pid=pid, at="", item=item, tab=dict(index=a["tabIndex"], count=a["tabCount"]))
    footer = dict(expectedProcessId=pid, x=440, y=1136)
    action.on_failure(id="poe2/stash-move", inputs=footer)
    park(footer)
    panel(s)
    before = bag(s)
    if "EMPTY" not in before:
        fail("SOCKETABLE_NO_SPACE")
    point = source(s)
    panel(s)
    start = task.elapsed_milliseconds()
    action.call(id="poe2/stash-move", inputs=point)
    task.sleep(milliseconds=180)
    gesture = dict(point, modifier=a["modifier"])
    original = action.call(id="poe2/snapshot-copy", inputs=gesture)
    check(item, original)
    phase(s, "SOURCE_VERIFIED")
    if task.elapsed_milliseconds()-start > 3000:
        fail("SOCKETABLE_EXPIRED")
    phase(s, "CLICK_PENDING")
    if task.elapsed_milliseconds()-start > 3000:
        fail("SOCKETABLE_EXPIRED")
    clicked = action.call(id="poe2/socketable-quick-click", inputs=gesture)
    if (not clicked["ctrlVerified"] or not clicked["released"] or clicked["modifier"] != a["modifier"] or
        (clicked["screenX"],clicked["screenY"]) != (point["x"],point["y"])):
        fail("SOCKETABLE_RECEIPT")
    phase(s, "CLICK_RELEASED")
    park(footer)
    panel(s)
    after = bag(s)
    delta = [i for i in range(60) if before[i] != after[i]]
    if len(delta) != 1 or before[delta[0]] != "EMPTY" or after[delta[0]] != "OCCUPIED":
        fail("SOCKETABLE_BAG_DELTA")
    phase(s, "BAG_DELTA")
    row, col = delta[0]//12, delta[0]%12
    dest = dict(expectedProcessId=pid, x=X[col], y=Y[row])
    action.call(id="poe2/inventory-move", inputs=dest)
    task.sleep(milliseconds=180)
    check(item, action.call(id="poe2/gear-copy", inputs=dict(dest, modifier=a["modifier"])))
    park(footer)
    panel(s)
    source(s, empty=True)
    action.clear_on_failure()
    phase(s, "VERIFIED")
    return dict(result="VERIFIED", item=item, processId=pid, verifiedAt=s["at"], source="resident-wgc",
                inventoryRow=row+1, inventoryColumn=col+1, tabIndex=a["tabIndex"], tabCount=a["tabCount"], modifier=a["modifier"])
