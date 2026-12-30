def area(n, r, c, w, h):
    if r+h-1 > n or c+w-1 > n:
        fail("SWAP_BOUNDS")
    return [i*n+j for i in range(r-1,r-1+h) for j in range(c-1,c-1+w)]

# Validate the whole schedule before moving the pointer. A later move
# touching any staged item must take exactly that entire item.
def plan(a, n):
    if a["tabIndex"] > a["tabCount"] or len(a["occupancy"]) != n*n:
        fail("SWAP_PAGE")
    cells = list(a["occupancy"].elems())
    owners, result = {}, []
    for m in a["steps"]:
        w, h = m["width"], m["height"]
        src = area(n,m["row"],m["column"],w,h)
        dst = area(n,m["toRow"],m["toColumn"],w,h)
        if any([cells[i] != "O" for i in src]) or any([cells[i] != "E" for i in dst]):
            fail("SWAP_PLAN_OCCUPANCY")
        for i in src:
            if i in owners and owners.pop(i) != (src,m["fingerprint"]):
                fail("SWAP_PLAN_IDENTITY")
            cells[i] = "E"
        for i in dst:
            owners[i] = (dst,m["fingerprint"])
            cells[i] = "O"
        result.append("".join(cells))
    return result

def fresh(s, obs, stamp):
    if task.elapsed_milliseconds() >= 600000:
        fail("SWAP_DEADLINE")
    if obs["processId"] != s["pid"] or not stamp.endswith("Z") or stamp[:-1] <= s["at"][:-1]:
        fail("SWAP_STALE")
    s["at"] = stamp

def panel(s):
    a = s["a"]
    p = action.call(id="poe2/snapshot-panel", inputs=dict(verifyLayout=a["layout"],
        expectedTab=dict(index=a["tabIndex"],count=a["tabCount"])))
    fresh(s,p,p["capturedAt"])
    if (p["panel"] != "STASH" or p.get("stashKind","PERSONAL") != "PERSONAL" or
        p["inputMode"] != "KEYBOARD" or p["layout"] != a["layout"] or
        p["selected"] != a["tabIndex"] or p["tabCount"] != a["tabCount"]):
        fail("SWAP_PAGE")

def sweep(s):
    panel(s)
    n, pitch = s["n"], s["pitch"]
    actual = ""
    for part in (["QUAD_TOP","QUAD_BOTTOM"] if n == 24 else ["NORMAL"]):
        g = action.call(id="poe2/stash-grid", inputs=dict(layout=part,compact=True))
        first = len(actual)//n
        if (g["source"] != "resident-wgc" or g["layout"] != part or len(g["times"]) != 1 or
            len(g["states"]) != 12*n or g["xs"] != [23+pitch//2+i*pitch for i in range(n)] or
            g["ys"] != [168+(pitch+1)//2+(first+j)*pitch for j in range(12)]):
            fail("SWAP_GRID")
        fresh(s,g,g["times"][0])
        actual += g["states"]
    panel(s)
    return actual

def board(s, expected, phase, previous=None, landing=[]):
    n = s["n"]
    for attempt in range(3):
        actual = sweep(s)
        if actual == expected:
            return actual
        if actual == previous and attempt < 2:
            task.sleep(milliseconds=120)
            continue
        for i in range(n*n):
            if actual[i] != expected[i]:
                # Provisional only. The next operation must verify the
                # whole landed item before this raw map can be committed.
                if i in landing and actual[i] == "U" and expected[i] == "O":
                    continue
                fail("SWAP_DELTA %s R%dC%d expected=%s got=%s" % (phase,i//n+1,i%n+1,expected[i],actual[i]))
        return actual

def initial(s):
    raw = sweep(s)
    expected, n = s["occupancy"], s["n"]
    for i in range(n*n):
        if raw[i] != expected[i] and (raw[i],expected[i]) != ("U","O"):
            fail("SWAP_DELTA INITIAL R%dC%d expected=%s got=%s" % (i//n+1,i%n+1,expected[i],raw[i]))
    if "U" not in raw:
        return raw
    seen = {}
    for i in range(n*n):
        if raw[i] != "U" or i in seen:
            continue
        r,c = i//n+1,i%n+1
        point = hover(s,r,c)
        # Hold the pointer on the unknown cell. Only the highlighted
        # item's true top left may yield a guarded rectangle covering it.
        matches = []
        for y in range(max(1,r-3),r+1):
            for x in range(max(1,c-1),c+1):
                if expected[(y-1)*n+x-1] != "O":
                    continue
                b = footprint(s,y,x)
                if b.get("issue") or not b["width"] or not b["height"]:
                    continue
                cells = area(n,y,x,b["width"],b["height"])
                if i in cells:
                    matches.append(cells)
        if len(matches) != 1 or any([expected[j] != "O" or j in seen for j in matches[0]]):
            fail("SWAP_UNPROVEN R%dC%d matches=%d" % (r,c,len(matches)))
        digest = fingerprint(s,point)
        for j in matches[0]:
            seen[j] = (matches[0],digest)
        park(s)
        panel(s)
    # A moved rectangle may not split an independently observed item.
    for m in s["a"]["steps"]:
        src = area(n,m["row"],m["column"],m["width"],m["height"])
        for i in src:
            if i in seen and seen.pop(i) != (src,m["fingerprint"]):
                fail("SWAP_INITIAL_IDENTITY")
    return board(s,raw,"INITIAL_STABLE")

def changed(raw, cells, code):
    out = list(raw.elems())
    for i in cells:
        out[i] = code
    return "".join(out)

def event(s, phase, cursor):
    stream.emit(type="action.poe2.stash-swap", payload=dict(phase=phase,step=s["step"],
        completed=s["completed"],cursor=cursor,occupancy=s["occupancy"],capturedAt=s["at"],
        tabIndex=s["a"]["tabIndex"],move=s["move"]))

def hover(s,r,c):
    p = s["pitch"]
    point = dict(expectedProcessId=s["pid"],x=23+p//2+(c-1)*p,y=168+(p+1)//2+(r-1)*p)
    action.call(id="poe2/stash-move", inputs=point)
    task.sleep(milliseconds=160)
    return point

def footprint(s,r,c):
    obs = action.call(id="poe2/stash-footprint", inputs=dict(layout=s["a"]["layout"],row=r,column=c,checkOrigin=True))
    fresh(s,obs,obs["capturedAt"])
    return obs

def fingerprint(s,point):
    copy = action.call(id="poe2/gear-copy", inputs=dict(point,modifier=s["a"]["modifier"]))
    if copy["status"] != "FRESH" or not copy.get("fingerprint"):
        fail("SWAP_IDENTITY")
    return copy["fingerprint"]

def verify_box(s,r,c):
    m = s["move"]
    box = footprint(s,r,c)
    if box.get("issue") or (box["width"],box["height"]) != (m["width"],m["height"]):
        fail("SWAP_FOOTPRINT")

def identity(s,r,c):
    point = hover(s,r,c)
    start = task.elapsed_milliseconds()
    verify_box(s,r,c)
    if fingerprint(s,point) != s["move"]["fingerprint"]:
        fail("SWAP_IDENTITY")
    return start

def park(s):
    action.call(id="poe2/stash-move", inputs=dict(expectedProcessId=s["pid"],x=440,y=1136))
    task.sleep(milliseconds=180)

def dispatch_guard(s,phase,start,stage):
    now = task.elapsed_milliseconds()
    if now-start > 1500 or now >= 600000:
        fail("SWAP_EXPIRED step=%d phase=%s stage=%s ageMs=%d limitMs=1500 elapsedMs=%d dispatched=false" % (
            s["step"],phase,stage,now-start,now))

def click(s,point,phase,start):
    dispatch_guard(s,phase,start,"BEFORE_EVENT")
    event(s,phase,"UNKNOWN")
    dispatch_guard(s,phase,start,"AFTER_EVENT")
    if phase == "PICK_PENDING":
        action.call(id="poe2/stash-swap-pick",inputs=point)
    else:
        action.call(id="poe2/return-item-click",inputs=point)
    park(s)

def preview(s,drop):
    action.call(id="poe2/return-item-aim",inputs=dict(expectedProcessId=s["pid"],x=drop["x"]*4//3,y=drop["y"]*4//3))
    task.sleep(milliseconds=160)
    m = s["move"]
    start = task.elapsed_milliseconds()
    obs = action.call(id="poe2/return-item-highlight",inputs=dict(layout=s["a"]["layout"],
        row=m["toRow"],column=m["toColumn"],width=m["width"],height=m["height"]))
    fresh(s,obs,obs["capturedAt"])
    if obs["source"] != "resident-wgc" or not obs["matches"]:
        fail("SWAP_PREVIEW")
    return start

def point(s,r,c,w,h):
    x = 23+(2*c-2+w)*s["pitch"]//2
    y = 168+(2*r-2+h)*s["pitch"]//2
    return dict(expectedProcessId=s["pid"],x=(x*3+2)//4,y=(y*3+2)//4)

def move(s,placed):
    m = s["move"]
    r,c,tr,tc = m["row"],m["column"],m["toRow"],m["toColumn"]
    drop = point(s,tr,tc,m["width"],m["height"])
    event(s,"CHECK","UNKNOWN")
    # The last parked FINAL grid is a reference, never a dispatch permit.
    # VACANCY re-reads the entire page after the empty-hand probe.
    raw = initial(s) if s["step"] == 1 else s["raw"]
    src = area(s["n"],r,c,m["width"],m["height"])
    dst = area(s["n"],tr,tc,m["width"],m["height"])
    if any([raw[i] != "E" for i in dst]):
        fail("SWAP_VACANCY")
    picked = changed(raw,src,"E")
    hover(s,tr,tc)
    empty = footprint(s,tr,tc)
    if empty.get("issue") != "NO_HIGHLIGHT" or empty["width"] or empty["height"]:
        fail("SWAP_CURSOR")
    park(s)
    board(s,raw,"VACANCY")
    # VACANCY ends with a parked page check. Keep the final guarded
    # hover and fresh copy uninterrupted through pickup.
    start = identity(s,r,c)
    click(s,point(s,r,c,1,1),"PICK_PENDING",start)
    board(s,picked,"PICK",raw)
    preview(s,drop)
    event(s,"HELD","HELD")
    park(s)
    panel(s)
    start = preview(s,drop)
    click(s,drop,"PLACE_PENDING",start)
    landed = board(s,changed(picked,dst,"O"),"PLACE",picked,dst)
    identity(s,tr,tc)
    park(s)
    s["raw"] = board(s,landed,"FINAL")
    s["completed"] = s["step"]
    s["occupancy"] = placed
    event(s,"VERIFIED","EMPTY")

def main(ctx):
    a = ctx.inputs
    n = 24 if a["layout"] == "QUAD" else 12
    schedule = plan(a,n)
    s = dict(a=a,n=n,pitch=840//n,pid=a["expectedProcessId"],at=a["reviewedAt"],completed=0,occupancy=a["occupancy"])
    park(s)
    panel(s)
    for i,m in enumerate(a["steps"]):
        s["step"],s["move"] = i+1,m
        move(s,schedule[i])
    return dict(result="VERIFIED",completed=s["completed"],occupancy=s["occupancy"],
                tabIndex=a["tabIndex"],verifiedAt=s["at"],processId=s["pid"])
