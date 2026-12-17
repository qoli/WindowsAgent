X = [1731,1801,1871,1942,2012,2082,2152,2222,2293,2363,2433,2503]
Y = [823,893,963,1033,1103]

def event(s, phase, index=0):
    ms = task.elapsed_milliseconds()
    if ms >= 120000:
        fail("AUDIT_DEADLINE")
    stream.emit(type="action.poe2.backpack-audit", payload=dict(
        phase=phase, index=index, copied=len(s["items"]), elapsedMs=ms))

def fresh(s, r, t):
    if r["processId"] != s["pid"] or not t.endswith("Z") or t[:-1] <= s["at"][:-1]:
        fail("AUDIT_STALE")
    s["at"] = t

def board(s):
    action.call(id="poe2/inventory-move", inputs=s["park"])
    task.sleep(milliseconds=180)
    r = action.call(id="poe2/inventory-grid", inputs={"layout":"KEYBOARD"})
    if len(r["times"]) != 6 or r["source"] != "resident-wgc" or len(r["cells"]) != 60:
        fail("AUDIT_GRID")
    for t in r["times"]:
        fresh(s,r,t)
    return r["cells"]

def inspect(s, i, cell):
    row,col = i//12,i%12
    point = dict(expectedProcessId=s["pid"], x=X[col], y=Y[row])
    event(s,"HOVER",i+1)
    action.call(id="poe2/inventory-move",inputs=point)
    task.sleep(milliseconds=160)
    r = action.call(id="poe2/stash-footprint", inputs=dict(
        layout="BACKPACK", row=row+1, column=col+1, checkOrigin=True))
    fresh(s,r,r["capturedAt"])
    w,h = r["width"],r["height"]
    if not w or not h or col+w>12 or row+h>5:
        return "SHAPE"
    area = [i+12*y+x for y in range(h) for x in range(w)]
    if any([j in s["used"] or s["cells"][j] != "OCCUPIED" for j in area]):
        return "SHAPE"
    event(s,"COPY",i+1)
    result = action.call(id="poe2/gear-copy",inputs=dict(point,modifier=s["modifier"]))
    if result["status"] != "FRESH":
        return "NO_UPDATE"
    kind,rarity,name = result["fields"]
    s["items"].append(dict(cell,width=w,height=h,itemClass=kind,rarity=rarity,name=name,
                           sections=result["sections"],fingerprint=result["fingerprint"]))
    for j in area:
        s["used"][j] = True
    return None

def main(ctx):
    pid = ctx.inputs["expectedProcessId"]
    s = dict(pid=pid, at="", modifier=ctx.inputs["modifier"], items=[], used={},
             park=dict(expectedProcessId=pid,x=2170,y=1170))
    event(s,"INITIAL")
    # Check the rail and PID before moving the cursor.
    initial = action.call(id="poe2/inventory-grid", inputs={"layout":"KEYBOARD"})
    fresh(s,initial,initial["times"][-1])
    action.on_failure(id="poe2/inventory-move",inputs=s["park"])
    s["cells"] = board(s)
    gaps = []
    for i,state in enumerate(s["cells"]):
        if i in s["used"] or state == "EMPTY":
            continue
        cell = dict(inventoryRow=i//12+1, inventoryColumn=i%12+1)
        reason = "UNKNOWN" if state=="UNKNOWN" else inspect(s,i,cell)
        if reason:
            gaps.append(dict(cell,reason=reason))
    event(s,"VERIFY",60)
    if board(s) != s["cells"]:
        fail("AUDIT_CHANGED")
    action.clear_on_failure()
    status = "PARTIAL" if gaps else "COMPLETE"
    event(s,status,60)
    return dict(modifier=s["modifier"],result=status,processId=pid,verifiedAt=s["at"],source="resident-wgc",
                items=s["items"],cells=s["cells"],unresolved=gaps)
