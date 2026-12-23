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

# Shared stack grammar. Validate grouping before converting, never rewrite sections.
def stack_number(token):
    groups = token.strip(" ").split(",")
    if len(groups) > 1 and (not groups[0] or len(groups[0]) > 3 or any([len(g) != 3 for g in groups[1:]])):
        return 0
    digits = "".join(groups)
    if not digits or len(digits) > 7 or digits.startswith("0") or not all([c in "0123456789" for c in digits.elems()]):
        return 0
    return int(digits)

def stack_values(fraction):
    if fraction == None:
        return None
    parts = fraction.split("/")
    if len(parts) != 2:
        return None
    size, limit = [stack_number(v) for v in parts]
    if not size or size > limit:
        return None
    return (size, limit)

def check(item, copy):
    if (copy["status"] != "FRESH" or copy["fingerprint"] != item["fingerprint"] or
        copy["fields"] != ["增幅", "通貨", item["name"]] or len(copy["sections"]) < 2 or not copy["sections"][1]):
        fail("SOCKETABLE_IDENTITY")
    line = copy["sections"][1][0]
    if (not line.startswith("堆疊數量: ") or
        stack_values(line[len("堆疊數量: "):]) != (item["stackSize"], item["stackLimit"])):
        fail("SOCKETABLE_STACK")

def park(footer):
    action.call(id="poe2/stash-move", inputs=footer)
    task.sleep(milliseconds=220)

def open_split(s, point, start):
    phase(s, "SPLIT_PENDING")
    if task.elapsed_milliseconds()-start > 3000:
        fail("SOCKETABLE_EXPIRED")
    action.clear_on_failure()
    began = task.elapsed_milliseconds()
    hold = action.call(id="poe2/socketable-shift", inputs=dict(control="SHIFT", operation="START"))
    release = dict(control="SHIFT", operation="STOP", leaseId=hold["leaseId"])
    action.on_failure(id="poe2/socketable-shift", inputs=release, critical=True, timeout_milliseconds=2000)
    task.sleep(milliseconds=90)
    if hold["leaseState"] != "ACTIVE" or task.elapsed_milliseconds()-began > 800:
        fail("SOCKETABLE_SHIFT")
    click = action.call(id="poe2/socketable-split-click", inputs=dict(
        expectedProcessId=s["pid"], x=(point["x"]*3+2)//4, y=(point["y"]*3+2)//4))
    task.sleep(milliseconds=80)
    stopped = action.call(id="poe2/socketable-shift", inputs=release)
    action.clear_on_failure()
    if (stopped["leaseState"] != "RELEASED" or stopped["releaseReason"] != "EXPLICIT" or
        stopped["leaseId"] != hold["leaseId"] or abs(click["screenX"]-point["x"])>1 or abs(click["screenY"]-point["y"])>1):
        fail("SOCKETABLE_SPLIT_RECEIPT")
    phase(s, "SHIFT_RELEASED")
    task.sleep(milliseconds=300)

CLICK_Y = [617, 670, 722, 775, 827]
CLICK_X = [1298, 1351, 1403, 1456, 1509, 1562, 1614, 1666, 1720, 1772, 1825, 1877]

def split_identity(opened, copied, size):
    if copied["status"] != "FRESH":
        fail("SOCKETABLE_COPY_MISSING")
    check(dict(opened["item"], stackSize=size, fingerprint=copied["fingerprint"]), copied)
    old, new = opened["sections"], copied["sections"]
    # Splitting ceases to be available on a single unit. Only that
    # destination can omit the exact terminal instruction, never an effect.
    if (size == 1 and len(old) >= 3 and len(old[-1]) > 1 and
        old[-1][-1] == "按住 Shift 點擊以分開堆疊" and new[-1] == old[-1][:-1]):
        old = old[:-1] + [old[-1][:-1]]
    if old[0] != new[0] or old[1][1:] != new[1][1:] or old[2:] != new[2:]:
        fail("SOCKETABLE_CONTENT_CHANGED")

def finish(s, a, footer):
    opened = a["opened"]
    item, pid = s["item"], s["pid"]
    if (opened["processId"] != pid or item["stackSize"] != 10 or
        any([opened[k] != a[k] for k in ["item","tabIndex","tabCount","modifier"]])):
        fail("SOCKETABLE_RECEIPT_MISMATCH")
    before = opened["before"]
    if "EMPTY" not in before:
        fail("SOCKETABLE_NO_SPACE")
    for i in range(2):
        if i:
            task.sleep(milliseconds=120)
        start = task.elapsed_milliseconds()
        view = action.call(id="poe2/socketable-split-view", inputs={})
        fresh(s, view)
        if view["state"] != "NINE_ONE":
            fail("SOCKETABLE_SPLIT_DIALOG")
    phase(s,"CONFIRM_PENDING")
    if task.elapsed_milliseconds()-start > 1500:
        fail("SOCKETABLE_EXPIRED")
    action.call(id="poe2/socketable-split-confirm", inputs=dict(expectedProcessId=pid,x=488,y=175))
    task.sleep(milliseconds=320)
    park(footer)
    panel(s)
    if bag(s) != before:
        fail("SOCKETABLE_BAG_CHANGED")
    dst = before.index("EMPTY")
    row, col = dst//12, dst%12
    dest = dict(expectedProcessId=pid, x=X[col], y=Y[row])
    action.call(id="poe2/inventory-move", inputs=dest)
    hits = 0
    for i in range(4):
        task.sleep(milliseconds=140)
        start = task.elapsed_milliseconds()
        proof = action.call(id="poe2/gem-placement", inputs=dict(row=row+1,column=col+1))
        fresh(s, proof)
        if (proof["row"],proof["column"]) != (row+1,col+1):
            fail("SOCKETABLE_PREVIEW_CELL")
        hits = hits+1 if proof["highlight"] else 0
        if hits == 2:
            break
    if hits != 2:
        fail("SOCKETABLE_PREVIEW")
    phase(s,"PLACE_PENDING")
    if task.elapsed_milliseconds()-start > 1500:
        fail("SOCKETABLE_EXPIRED")
    action.call(id="poe2/gem-drop",inputs=dict(expectedProcessId=pid,x=CLICK_X[col],y=CLICK_Y[row]))
    park(footer)
    panel(s)
    expected = list(before)
    expected[dst] = "OCCUPIED"
    if bag(s) != expected:
        fail("SOCKETABLE_BAG_DELTA")
    phase(s,"BAG_DELTA")
    action.call(id="poe2/inventory-move", inputs=dest)
    task.sleep(milliseconds=180)
    split_identity(opened, action.call(id="poe2/gear-copy",inputs=dict(dest,modifier=a["modifier"])), 1)
    park(footer)
    panel(s)
    point = source(s)
    action.call(id="poe2/stash-move",inputs=point)
    task.sleep(milliseconds=180)
    split_identity(opened, action.call(id="poe2/snapshot-copy",inputs=dict(point,modifier=a["modifier"])), 9)
    park(footer)
    panel(s)
    phase(s,"SPLIT_VERIFIED")
    return dict(result="SPLIT_VERIFIED", withdrawn=1, remaining=9, item=item, processId=pid, verifiedAt=s["at"],
                source="resident-wgc", inventoryRow=row+1, inventoryColumn=col+1,
                tabIndex=a["tabIndex"], tabCount=a["tabCount"], modifier=a["modifier"])

def main(ctx):
    a = ctx.inputs
    item, pid = a["item"], a["expectedProcessId"]
    if a["tabIndex"] > a["tabCount"] or item["stackSize"] > item["stackLimit"]:
        fail("SOCKETABLE_PLAN")
    s = dict(pid=pid, at="", item=item, tab=dict(index=a["tabIndex"], count=a["tabCount"]))
    footer = dict(expectedProcessId=pid, x=440, y=1136)
    if a["confirmation"] == "FINISH_SOCKETABLE_SPLIT":
        return finish(s, a, footer)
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
    if a["confirmation"] == "OPEN_SOCKETABLE_SPLIT":
        if item["stackSize"] < 2:
            fail("SOCKETABLE_NOT_SPLITTABLE")
        open_split(s, point, start)
        return dict(result="SPLIT_REQUESTED", item=item, processId=pid, source="resident-wgc", before=before,
                    sections=original["sections"], tabIndex=a["tabIndex"], tabCount=a["tabCount"], modifier=a["modifier"])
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
