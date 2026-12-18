AUDIT_X = [1731,1801,1871,1942,2012,2082,2152,2222,2293,2363,2433,2503]
AUDIT_Y = [823,893,963,1033,1103]

def audit_event(s, phase, index=0):
    ms = task.elapsed_milliseconds() - s["started"]
    if ms >= 120000:
        fail("AUDIT_DEADLINE")
    stream.emit(type="action.poe2.backpack-audit", payload=dict(
        phase=phase, index=index, copied=len(s["items"]), elapsedMs=ms))

def audit_fresh(s, r, t):
    if r["processId"] != s["pid"] or not t.endswith("Z") or t[:-1] <= s["at"][:-1]:
        fail("AUDIT_STALE")
    s["at"] = t

def audit_grid(s):
    args = dict(layout="KEYBOARD", expectedProcessId=s["pid"])
    if s["at"]:
        args["after"] = s["at"]
    r = action.call(id="poe2/inventory-grid", inputs=args)
    if len(r["times"]) != 6 or r["source"] != "resident-wgc" or len(r["cells"]) != 60:
        fail("AUDIT_GRID")
    for t in r["times"]:
        audit_fresh(s,r,t)
    return r["cells"]

def audit_board(s):
    action.call(id="poe2/inventory-move", inputs=s["park"])
    task.sleep(milliseconds=180)
    return audit_grid(s)

def audit_inspect(s, i, cell):
    row,col = i//12,i%12
    point = dict(expectedProcessId=s["pid"], x=AUDIT_X[col], y=AUDIT_Y[row])
    audit_event(s,"HOVER",i+1)
    action.call(id="poe2/inventory-move",inputs=point)
    task.sleep(milliseconds=160)
    r = action.call(id="poe2/stash-footprint", inputs=dict(
        layout="BACKPACK", row=row+1, column=col+1, checkOrigin=True))
    audit_fresh(s,r,r["capturedAt"])
    w,h = r["width"],r["height"]
    if not w or not h or col+w>12 or row+h>5:
        return "SHAPE"
    area = [i+12*y+x for y in range(h) for x in range(w)]
    if any([j in s["used"] or s["cells"][j] == "EMPTY" for j in area]):
        return "SHAPE"
    audit_event(s,"COPY",i+1)
    result = action.call(id="poe2/gear-copy",inputs=dict(point,modifier=s["modifier"]))
    if result["status"] != "FRESH":
        return "NO_UPDATE"
    kind,rarity,name = result["fields"]
    s["items"].append(dict(cell,width=w,height=h,itemClass=kind,rarity=rarity,name=name,
                           sections=result["sections"],fingerprint=result["fingerprint"]))
    for j in area:
        s["used"][j] = True
    return None

def audit_backpack(args, after=""):
    pid = args["expectedProcessId"]
    s = dict(pid=pid, at=after, started=task.elapsed_milliseconds(), modifier=args["modifier"], items=[], used={},
             park=dict(expectedProcessId=pid,x=2170,y=1170))
    audit_event(s,"INITIAL")
    # Check the rail and PID before moving the cursor.
    audit_grid(s)
    action.on_failure(id="poe2/inventory-move",inputs=s["park"])
    s["cells"] = audit_board(s)
    gaps = []
    for i,state in enumerate(s["cells"]):
        if i in s["used"] or state == "EMPTY":
            continue
        cell = dict(inventoryRow=i//12+1, inventoryColumn=i%12+1)
        reason = audit_inspect(s,i,cell)
        if reason:
            gaps.append(dict(cell,reason=reason))
    audit_event(s,"VERIFY",60)
    if audit_board(s) != s["cells"]:
        fail("AUDIT_CHANGED")
    action.clear_on_failure()
    status = "PARTIAL" if gaps else "COMPLETE"
    audit_event(s,status,60)
    return dict(modifier=s["modifier"],result=status,processId=pid,verifiedAt=s["at"],source="resident-wgc",
                items=s["items"],cells=s["cells"],unresolved=gaps)

def main(ctx):
    return audit_backpack(ctx.inputs)
