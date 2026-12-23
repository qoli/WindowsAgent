X = [1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503]
Y = [823, 893, 963, 1033, 1103]

def fresh(s, r):
    at = r["capturedAt"]
    if r["processId"] != s["pid"] or not at.endswith("Z") or at[:-1] <= s["at"][:-1]:
        fail("WAYSTONE_STALE_OR_FOREIGN")
    s["at"] = at


def park(s):
    action.call(id="poe2/stash-move", inputs=dict(expectedProcessId=s["pid"], x=440, y=1136))
    task.sleep(milliseconds=150)

def panel(s):
    tab = s["tab"]
    p = action.call(id="poe2/snapshot-panel", inputs=dict(verifyLayout="WAYSTONES", expectedTab=tab))
    fresh(s, p)
    if (p.get("stashKind") or p["panel"] != "STASH" or p["inputMode"] != "KEYBOARD" or
        p["layout"] != "WAYSTONES" or p["selected"] != tab["index"] or
        p["tabCount"] != tab["count"] or p.get("section") != 1):
        fail("WAYSTONE_PANEL")

def bag(s):
    r = action.call(id="poe2/settled-backpack", inputs=dict(expectedProcessId=s["pid"], after=s["at"]))
    fresh(s, r)
    if r["source"] != "resident-wgc" or len(r["cells"]) != 60 or "UNKNOWN" in r["cells"]:
        fail("WAYSTONE_BAG_UNCERTAIN")
    return r["cells"]

def view(s, tier=0, page=0, released=False):
    panel(s)
    args = dict(layout="WAYSTONES", section=1)
    for attempt in range(3):
        r = action.call(id="poe2/stash-special", inputs=args)
        fresh(s, r)
        counts = r["counts"]
        if r["measurement"] != "COUNTERS" or r["checked"] != 16 or len(counts) != 16:
            fail("WAYSTONE_COUNTER_LAYOUT")
        expected = s.get("counts", counts)
        diff = [i+1 for i in range(16) if counts[i] != expected[i]]
        if not diff:
            break
        if (not released or attempt == 2 or diff != [tier] or
            counts[tier-1] not in [None, expected[tier-1]+1]):
            fail("WAYSTONE_COUNTS tiers="+str(diff)+" expected="+str(expected)+" observed="+str(counts)+" at="+s["at"])
        # Only the just-released tier may still display its old count or
        # an incomplete badge. Never issue another input while settling.
        task.sleep(milliseconds=160)
        panel(s)
    s["counts"] = list(r["counts"])
    g = action.call(id="poe2/stash-special", inputs=dict(args, grid=True))
    fresh(s, g)
    if (g["measurement"] != "ENDGAME_GRID" or g["checked"] != 96 or
        (tier and g["group"] != tier) or (page and g["page"] != page)):
        fail("WAYSTONE_SELECTION")
    return g

def select(s, item):
    t, p = item["tier"], item["page"]
    g = view(s)
    if g["group"] != t:
        action.call(id="poe2/stash-section-click", inputs=dict(expectedProcessId=s["pid"], x=88+70*((t-1)%8), y=181 if t <= 8 else 246))
        park(s)
        g = view(s, t)
    if g["page"] != p:
        action.call(id="poe2/stash-section-click", inputs=dict(expectedProcessId=s["pid"], x=185+60*(p-1), y=322))
        park(s)
        g = view(s, t, p)
    return g["candidates"]

def identity(copy, tier):
    if copy["status"] != "FRESH" or copy["fields"][0] != "換界石":
        fail("WAYSTONE_COPY")
    header = copy["sections"][0] or [copy["fields"][2]]
    if "換界石（階級 "+str(tier)+"）" not in header[0]:
        fail("WAYSTONE_TIER")
    return copy["fingerprint"]

def probe(s, c, tier):
    if c["state"] != "OCCUPIED":
        fail("WAYSTONE_UNCERTAIN")
    point = dict(expectedProcessId=s["pid"], x=c["x"], y=c["y"])
    start = task.elapsed_milliseconds()
    action.call(id="poe2/stash-move", inputs=point)
    task.sleep(milliseconds=180)
    gesture = dict(point, modifier=s["modifier"])
    fp = identity(action.call(id="poe2/snapshot-copy", inputs=gesture), tier)
    return fp, gesture, start

def locate(cells, item):
    for c in cells:
        if (c["row"], c["column"]) == (item["row"], item["column"]):
            return c
    return None

def event(s, phase, record):
    stream.emit(type="action.poe2.withdraw-waystones", payload=dict(record, phase=phase, capturedAt=s["at"]))

# Rebind only after a verified removal, with complete coverage and no spare identical copy.
def rebind(s, cells, item, remaining):
    t = item["tier"]
    if len(cells) != s["counts"][t-1] or len(cells) > 96-s["extra"]:
        fail("WAYSTONE_REORDER_COVERAGE")
    matches = []
    for c in cells:
        if probe(s, c, t)[0] == item["fingerprint"]:
            matches.append(c)
    s["extra"] += len(cells)
    park(s)
    if view(s, t, item["page"])["candidates"] != cells:
        fail("WAYSTONE_REORDER_CHANGED")
    if not matches or len(matches) != remaining:
        fail("WAYSTONE_REORDER_AMBIGUOUS")
    return matches[-1]

def transfer(s, record, remaining, moved):
    item = record["requested"]
    t = item["tier"]
    cells = select(s, item)
    if bag(s) != s["bag"]:
        fail("WAYSTONE_BAG_CHANGED")
    c = locate(cells, item)
    proof = probe(s, c, t) if c else None
    if not proof or proof[0] != item["fingerprint"]:
        if not moved:
            fail("WAYSTONE_CHANGED")
        park(s)
        c = rebind(s, cells, item, remaining)
        record["actual"] = dict(item, row=c["row"], column=c["column"])
        if bag(s) != s["bag"]:
            fail("WAYSTONE_BAG_CHANGED")
        proof = probe(s, c, t)
    fp, gesture, start = proof
    if fp != item["fingerprint"]:
        fail("WAYSTONE_CHANGED")
    event(s, "CLICK_PENDING", record)
    if task.elapsed_milliseconds()-start > 3000:
        fail("WAYSTONE_EXPIRED")
    r = action.call(id="poe2/waystone-quick-click", inputs=gesture)
    if (not r["ctrlVerified"] or not r["released"] or r["modifier"] != s["modifier"] or
        (r["screenX"],r["screenY"]) != (c["x"],c["y"])):
        fail("WAYSTONE_RECEIPT")
    event(s, "CLICK_RELEASED", record)
    park(s)
    s["counts"][t-1] -= 1
    view(s, t, item["page"], released=True)
    after = bag(s)
    delta = [i for i in range(60) if after[i] != s["bag"][i]]
    if len(delta) != 1 or s["bag"][delta[0]] != "EMPTY" or after[delta[0]] != "OCCUPIED":
        fail("WAYSTONE_BAG_DELTA")
    row, col = delta[0]//12, delta[0]%12
    dest = dict(expectedProcessId=s["pid"], x=X[col], y=Y[row])
    action.call(id="poe2/inventory-move", inputs=dest)
    task.sleep(milliseconds=180)
    if identity(action.call(id="poe2/gear-copy", inputs=dict(dest, modifier=s["modifier"])), t) != fp:
        fail("WAYSTONE_DESTINATION")
    park(s)
    panel(s)
    if bag(s) != after:
        fail("WAYSTONE_BAG_CHANGED")
    s["bag"] = after
    record.update(inventoryRow=row+1, inventoryColumn=col+1)
    event(s, "VERIFIED", record)

def main(ctx):
    a = ctx.inputs
    items = a["maps"]
    tab = a["tab"]
    order, needed, copies = {}, {}, {}
    for i, item in enumerate(items):
        t = item["tier"]
        key = (t, item["page"], item["column"], item["row"])
        if key in order or tab > a["tabCount"]:
            fail("WAYSTONE_PLAN")
        order[key] = dict(index=i+1, requested=item, actual=item)
        needed[t] = needed.get(t, 0)+1
        fp = item["fingerprint"]
        copies[(t,fp)] = copies.get((t,fp), 0)+1
    s = dict(pid=a["expectedProcessId"], at="", modifier=a["modifier"], tab=dict(index=tab, count=a["tabCount"]), extra=0)
    park(s)
    panel(s)
    s["bag"] = bag(s)
    if len([x for x in s["bag"] if x == "EMPTY"]) < len(items):
        fail("WAYSTONE_CAPACITY")
    keys = sorted(order.keys(), reverse=True)
    for key in keys:
        record = order[key]
        item = record["requested"]
        t = item["tier"]
        c = locate(select(s, item), item)
        count = s["counts"][t-1]
        if count == None or count < needed[t] or not c or probe(s, c, t)[0] != item["fingerprint"]:
            fail("WAYSTONE_ORIGIN")
        event(s, "PREFLIGHT", record)
        park(s)
    verified, moved = [], {}
    for key in keys:
        record = order[key]
        k = (key[0], record["requested"]["fingerprint"])
        transfer(s, record, copies[k], key[0] in moved)
        moved[key[0]] = True
        copies[k] -= 1
        verified.append(record)
    return dict(processId=s["pid"], result="VERIFIED", verified=verified)
