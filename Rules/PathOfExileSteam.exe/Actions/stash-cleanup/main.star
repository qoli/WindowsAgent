# One pinned, already open personal stash page. No tab selection, merchant,
# salvage, pickup, drop or recovery clicks.
BAG_X = [1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503]
BAG_Y = [823, 893, 963, 1033, 1103]
EQUIPMENT = [
    "頭部", "胸甲", "手套", "鞋子", "輕盾", "圓盾", "盾牌", "法器",
    "弓", "箭袋", "十字弓", "單手錘", "雙手錘", "單手劍", "雙手劍",
    "單手斧", "雙手斧", "匕首", "長矛", "長杖", "細杖", "權杖", "法杖", "征戰長杖",
    "Helmets", "Body Armours", "Gloves", "Boots", "Shields", "Bucklers", "Foci",
    "Bows", "Quivers", "Crossbows", "One Hand Maces", "Two Hand Maces",
    "One Hand Swords", "Two Hand Swords", "One Hand Axes", "Two Hand Axes",
    "Daggers", "Spears", "Staves", "Wands", "Sceptres", "Quarterstaves",
]
BELT_HEIGHT = {"生命藥劑": 2, "魔力藥劑": 2, "護符": 1}
NORMAL = ["中", "普通", "一般", "Normal"]
# Restrictions guard the transfer surface. The Harness owns valuation.
PROTECTED = [
    "未鑑定", "已汙染", "已污染", "已腐化", "已鏡像", "複製", "堆疊數量", "已綁定", "不可交易",
    "註記:", "備註:", "標價:", "符文)", "靈魂核心)", "聖化", "已分裂", "已破裂",
    "unidentified", "corrupted", "mirrored", "stack size:", "account bound",
    "note:", "(rune)", "(soul core)", "sanctified", "fractured", "split",
]

def plain_belt_item(kind, sections, box):
    # Properties, optional requirement, item level, intrinsic trigger (charms),
    # then help text. Extra sections could contain an unrecognised modifier.
    charm = kind == "護符"
    if box["width"] != 1 or box["height"] != BELT_HEIGHT[kind]:
        return False
    level = len(sections) - (3 if charm else 2)
    if level not in [2, 3] or len(sections[level]) != 1 or len(sections[-1]) != 1:
        return False
    if level == 3 and (len(sections[2]) != 1 or not sections[2][0].startswith("需求")):
        return False
    if not sections[level][0].replace("：", ":").startswith("物品等級:"):
        return False
    props = sections[1]
    if len(props) != (4 if charm else 3) or "充能次數" not in props[1] or "充能次數" not in props[2]:
        return False
    if charm:
        return (props[0].startswith("持續 ") and len(sections[-2]) == 2 and
                sections[-2][0].startswith("{ 固定詞綴") and sections[-1][0].startswith("達成特定條件"))
    return ("秒內恢復" in props[0] and props[0].endswith("生命" if kind == "生命藥劑" else "魔力") and
            sections[-1][0].startswith("右鍵點擊以喝下藥劑"))

def restriction(fields, sections, box):
    belt = fields[0] in BELT_HEIGHT
    if not belt and fields[0] not in EQUIPMENT:
        return "CLASS"
    if fields[1] not in NORMAL and (belt or fields[1] not in ["魔法", "稀有", "Magic", "Rare"]):
        return "RARITY"
    if len(sections[0]) != (1 if fields[1] in ["稀有", "Rare"] else 0):
        return "FORMAT"
    if belt and fields[2].startswith("精良的"):
        return "STATUS"
    levels = 0
    for group in sections[1:]:
        for line in group:
            value = line.strip().lower().replace("：", ":")
            if any([flag in value for flag in PROTECTED]):
                return "STATUS"
            if belt and any([flag in value for flag in ["品質", "quality", "插槽", "socket", "augmented"]]):
                return "STATUS"
            if value.startswith("物品等級:") or value.startswith("item level:"):
                level = value.split(":")[-1].strip()
                if not level or len(level) > 3 or not level.isdigit() or int(level) < 1 or int(level) > 100:
                    return "FORMAT"
                levels += 1
    if levels != 1 or (belt and not plain_belt_item(fields[0], sections, box)):
        return "FORMAT"
    return "NONE"

def elapsed():
    ms = task.elapsed_milliseconds()
    if ms >= 300000:
        fail("CLEANUP_DEADLINE")
    return ms

def event(s, phase, item={}):
    stream.emit(type="action.poe2.cleanup", payload={
        "mode": s["mode"], "phase": phase, "tabIndex": s["index"],
        "processed": s["done"], "row": item.get("row", 0), "column": item.get("column", 0),
        "inventoryRow": item.get("inventoryRow", 0), "inventoryColumn": item.get("inventoryColumn", 0),
        "capturedAt": s["stamp"], "elapsedMs": elapsed(),
    })

def fresh(s, obs, stamp):
    elapsed()
    if obs["processId"] != s["pid"]:
        fail("CLEANUP_PID_CHANGED")
    if not stamp.endswith("Z") or stamp[:-1] <= s["stamp"][:-1]:
        fail("CLEANUP_STALE_FRAME")
    s["stamp"] = stamp

def panel(s):
    obs = action.call(id="poe2/snapshot-panel", inputs={"verifyLayout": s["layout"]})
    fresh(s, obs, obs["capturedAt"])
    if obs["panel"] != "STASH" or obs["layout"] != s["layout"] or obs["selected"] != s["index"]:
        fail("CLEANUP_WRONG_TAB")
    if obs["tabCount"] < s["index"] or obs["tabCount"] != s.get("tabs", obs["tabCount"]):
        fail("CLEANUP_TABS_CHANGED")
    s["tabs"] = obs["tabCount"]

def park(s):
    action.call(id="poe2/stash-move", inputs=s["footer"])
    task.sleep(milliseconds=180)

def sweep(s, obs, frames):
    if obs["source"] != "resident-wgc" or len(obs["times"]) != frames:
        fail("CLEANUP_BAD_SWEEP")
    for stamp in obs["times"]:
        fresh(s, obs, stamp)
    return obs["cells"]

def source(s, item):
    pitch = 840//s["size"]
    return {"expectedProcessId": s["pid"], "x": 23+pitch//2+(item["column"]-1)*pitch,
            "y": 168+(pitch+1)//2+(item["row"]-1)*pitch}

def board(s):
    n = s["size"]
    slots = []
    for part in (["QUAD_TOP", "QUAD_BOTTOM"] if n == 24 else ["NORMAL"]):
        cells = sweep(s, action.call(id="poe2/stash-grid", inputs={"layout": part}), 1)
        if len(cells) != 12*n:
            fail("CLEANUP_INCOMPLETE_GRID")
        for slot in cells:
            i = len(slots)
            p = source(s, slot)
            if (slot["row"], slot["column"], slot["x"], slot["y"]) != (1+i//n, 1+i%n, p["x"], p["y"]):
                fail("CLEANUP_GRID_GEOMETRY")
            slots.append(slot["state"])
    bag = []
    if s["mode"] == "WITHDRAW":
        bag = sweep(s, action.call(id="poe2/inventory-grid", inputs={"layout": "KEYBOARD"}), 6)
        if len(bag) != 60:
            fail("CLEANUP_INCOMPLETE_BAG")
        if "UNKNOWN" in bag:
            i = bag.index("UNKNOWN")
            phase = "BAG_PENDING" if s.get("pending") else "BAG_PRECLICK"
            cell = dict(s.get("pending", {}), inventoryRow=i//12+1, inventoryColumn=i%12+1)
            event(s, phase, cell)
            fail("CLEANUP_BAG_UNCERTAIN: %s R%dC%d" % (phase, i//12+1, i%12+1))
    panel(s)
    return slots, bag

def unchanged(s):
    if board(s) != (s["stash"], s["bag"]):
        fail("CLEANUP_BOARD_CHANGED")

def rectangle(start, cols, w, h):
    return [start+y*cols+x for y in range(h) for x in range(w)]

def claim(s, used, item):
    r, c = item["row"]-1, item["column"]-1
    n, w, h = s["size"], item["width"], item["height"]
    if r+h > n or c+w > n:
        fail("CLEANUP_OUTSIDE_GRID")
    area = rectangle(r*n+c, n, w, h)
    for i in area:
        if i in used or s["stash"][i] == "EMPTY":
            fail("CLEANUP_FOOTPRINT_CONFLICT")
        used[i] = True
    return area

def inspect(s, item):
    point = source(s, item)
    action.call(id="poe2/stash-move", inputs=point)
    task.sleep(milliseconds=120)
    for attempt in range(2):
        if attempt:
            event(s, "SETTLE", item)
            task.sleep(milliseconds=120)
        box = action.call(id="poe2/stash-footprint", inputs={
            "layout": s["layout"], "row": item["row"], "column": item["column"], "checkOrigin": True,
        })
        fresh(s, box, box["capturedAt"])
        if box["width"] and box["height"]:
            break
    if not box["width"] or not box["height"]:
        return dict(item, reason="FOOTPRINT")
    result = action.call(id="poe2/gear-copy", inputs=dict(point, modifier=s["modifier"]))
    if result["status"] != "FRESH":
        return dict(item, reason="NO_UPDATE")
    fields = result["fields"]
    return dict(item, width=box["width"], height=box["height"], fingerprint=result["fingerprint"],
                itemClass=fields[0], rarity=fields[1], name=fields[2], sections=result["sections"],
                restriction=restriction(fields, result["sections"], box))

def review(s):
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
            s["done"] += 1
    park(s)
    action.clear_on_failure()
    unchanged(s)
    result = "PARTIAL" if unresolved else "COMPLETE"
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
            fail("CLEANUP_NO_SPACE")

def check_source(s, req):
    observed = inspect(s, {"row": req["row"], "column": req["column"]})
    if "reason" in observed or any([observed[k] != req[k] for k in ["width", "height", "fingerprint"]]):
        fail("CLEANUP_SOURCE_CHANGED")
    if observed["restriction"] != "NONE" or (observed["itemClass"] in BELT_HEIGHT and req["decision"] != "SELL"):
        fail("CLEANUP_PROTECTED")

def locate(before, after, req):
    changed = [i for i in range(60) if before[i] != after[i]]
    w, h = req["width"], req["height"]
    if len(changed) != w*h or any([before[i] != "EMPTY" or after[i] != "OCCUPIED" for i in changed]):
        fail("CLEANUP_BAG_DELTA")
    dst = changed[0]
    if dst%12+w > 12 or dst//12+h > 5 or changed != rectangle(dst, 12, w, h):
        fail("CLEANUP_BAG_SHAPE")
    return dict(req, inventoryRow=dst//12+1, inventoryColumn=dst%12+1)

def transfer(s, req, area):
    event(s, "CHECK_SOURCE", req)
    action.on_failure(id="poe2/stash-move", inputs=s["footer"])
    start = elapsed()
    check_source(s, req)
    if elapsed()-start > 1500:
        fail("CLEANUP_SOURCE_EXPIRED")
    # No retry or compensating input while the click outcome is uncertain.
    action.clear_on_failure()
    s["pending"] = req
    event(s, "QUICK_CLICK", req)
    action.call(id="poe2/cleanup-quick-click", inputs=dict(source(s, req), modifier=s["modifier"]))
    park(s)
    panel(s)
    stash, bag = board(s)
    expected = list(s["stash"])
    for i in area:
        expected[i] = "EMPTY"
    if stash != expected:
        fail("CLEANUP_STASH_DELTA")
    moved = locate(s["bag"], bag, req)
    event(s, "CHECK_DESTINATION", moved)
    dest = {"expectedProcessId": s["pid"], "x": BAG_X[moved["inventoryColumn"]-1], "y": BAG_Y[moved["inventoryRow"]-1]}
    action.on_failure(id="poe2/stash-move", inputs=s["footer"])
    action.call(id="poe2/inventory-move", inputs=dest)
    task.sleep(milliseconds=160)
    copied = action.call(id="poe2/gear-copy", inputs=dict(dest, modifier=s["modifier"]))
    if copied["status"] != "FRESH" or copied["fingerprint"] != req["fingerprint"]:
        fail("CLEANUP_DESTINATION_MISMATCH")
    park(s)
    action.clear_on_failure()
    s["stash"], s["bag"] = stash, bag
    unchanged(s)
    s["done"] += 1
    s.pop("pending")
    event(s, "ITEM_VERIFIED", moved)
    return moved

def withdraw(s, args):
    requests = args["items"]
    event(s, "PREFLIGHT")
    used = {}
    areas = [claim(s, used, req) for req in requests]
    room(s["bag"], requests)
    # A stale later request must block the first click as well.
    action.on_failure(id="poe2/stash-move", inputs=s["footer"])
    for req in requests:
        check_source(s, req)
    park(s)
    action.clear_on_failure()
    unchanged(s)
    event(s, "READY")
    moved = []
    for i, req in enumerate(requests):
        room(s["bag"], requests[i:])
        moved.append(transfer(s, req, areas[i]))
    event(s, "VERIFIED")
    return {"result": "VERIFIED", "reviewInvocationId": args["reviewInvocationId"], "items": moved, "verified": s["done"]}

def main(ctx):
    args = ctx.inputs
    pid = args["expectedProcessId"]
    s = {"pid": pid, "mode": args["mode"], "layout": args["layout"], "index": args["tabIndex"],
         "size": 24 if args["layout"] == "QUAD" else 12, "modifier": args["modifier"],
         "footer": {"expectedProcessId": pid, "x": 440, "y": 1136}, "stamp": "", "done": 0}
    if s["mode"] == "WITHDRAW":
        if args["confirmation"] != "WITHDRAW_TO_BACKPACK_ONLY":
            fail("CLEANUP_CONFIRMATION_REQUIRED")
        s["tabs"], s["stamp"] = args["tabCount"], args["reviewedAt"]
    panel(s)
    event(s, "BASELINE")
    park(s)
    s["stash"], s["bag"] = board(s)
    result = review(s) if s["mode"] == "REVIEW" else withdraw(s, args)
    return dict(result, schemaVersion=1, source="resident-wgc", processId=pid, layout=s["layout"],
                tabIndex=s["index"], tabCount=s["tabs"], mode=s["mode"], modifier=s["modifier"],
                verifiedAt=s["stamp"], elapsedMs=elapsed())
