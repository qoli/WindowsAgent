def check(s,r,stamp):
    if task.elapsed_milliseconds()>60000:
        fail("MERCHANT_ROUTE_DEADLINE")
    if r["processId"]!=s["pid"] or r["source"]!="resident-wgc" or not stamp.endswith("Z") or stamp[:-1]<=s["at"][:-1]:
        fail("MERCHANT_ROUTE_STALE")
    s["at"]=stamp

def mark(s,phase):
    stream.emit(type="action.poe2.merchant-route",payload=dict(phase=phase,capturedAt=s["at"],elapsedMs=task.elapsed_milliseconds()))

def emit(s,phase,r):
    stream.emit(type="action.poe2.merchant-route",payload=dict(phase=phase,elapsedMs=task.elapsed_milliseconds(),capturedAt=s["at"],x=r["x"],y=r["y"]))

def sign(s,kind,i):
    r=action.call(id="poe2/merchant-sign",inputs=dict(kind=kind,band=i))
    check(s,r,r["capturedAt"])
    if kind.startswith("DIALOGUE"):
        stream.emit(type="action.poe2.merchant-route",payload=dict(phase="DIALOGUE_SCAN",elapsedMs=task.elapsed_milliseconds(),capturedAt=s["at"],
                    bounds=r["bounds"],candidates=r["candidates"],reason=r["reason"],x=r["x"],y=r["y"]))
    return r

def observe(s,hud_only=False,attempt=0,started=0):
    args=dict(expectedProcessId=s["pid"])
    if hud_only:
        args["verifyHUD"]=True
    p=action.call(id="poe2/observe-ui",inputs=args)
    title=p.get("titleAt",p["capturedAt"])
    if not title.endswith("Z") or title[:-1]<=s["at"][:-1] or title[:-1]>p["capturedAt"][:-1]:
        fail("MERCHANT_ROUTE_STALE")
    check(s,p,p["capturedAt"])
    if attempt:
        now=task.elapsed_milliseconds()
        stream.emit(type="action.poe2.merchant-route",payload=dict(phase="STASH_PROBE",attempt=attempt,
            panel=p["panel"],inputMode=p["inputMode"],titleAt=title,capturedAt=s["at"],
            selected=p["selected"],tabCount=p["tabCount"],elapsedMs=now,afterClickMs=now-started))
        if p["panel"]=="UNKNOWN" and p["inputMode"]=="UNKNOWN":
            return p
    if p["inputMode"]!="KEYBOARD":
        fail("MERCHANT_ROUTE_KEYBOARD")
    return p

def hud(s,guard):
    if observe(s,True)["panel"]!="HUD":
        fail("MERCHANT_ROUTE_HUD")
    if not guard:
        return
    r=action.call(id="poe2/merchant-state",inputs=dict(mode="CLOSE"))
    check(s,r,r["capturedAt"])
    d=sign(s,"DIALOGUE",0)
    if r["state"]!="HUD" or d["matched"] or d.get("reason")=="AMBIGUOUS":
        fail("MERCHANT_ROUTE_OVERLAY")

def interact(s,kind,i,previous,phase):
    started=task.elapsed_milliseconds()
    r=sign(s,kind,i)
    if not r["matched"] or (r["x"],r["y"])!=(previous["x"],previous["y"]):
        fail("MERCHANT_ROUTE_CHANGED")
    emit(s,phase,r)
    if task.elapsed_milliseconds()-started>1500:
        fail("MERCHANT_ROUTE_EXPIRED")
    action.call(id="poe2/merchant-interact",inputs=dict(expectedProcessId=s["pid"],x=(3*r["x"]+2)//4,y=(3*r["y"]+2)//4))

def main(ctx):
    mode=ctx.inputs["mode"]
    s=dict(pid=ctx.inputs["expectedProcessId"],at="")
    if mode=="MANAGE":
        if observe(s)["panel"]!="HUD":
            fail("MERCHANT_ROUTE_DIALOGUE_PANEL")
    else:
        kind="STASH" if mode=="STASH" else "ANGE"
        hud(s,False)
        mark(s,"HUD")
        candidates={}
        for part in range(2):
            scan=sign(s,kind+"_SCAN",part)
            for band in scan["bands"]:
                candidates[band]=True
        bands=sorted(candidates.keys())
        stream.emit(type="action.poe2.merchant-route",payload=dict(phase="CANDIDATES",capturedAt=s["at"],
                    bands=bands,elapsedMs=task.elapsed_milliseconds()))
        hits={}
        for i in bands:
            r=sign(s,kind,i)
            if r["matched"]:
                hits[(r["x"],r["y"])]=(r,i)
        if len(hits)!=1:
            fail("MERCHANT_ROUTE_"+kind+"_MATCHES_"+str(len(hits)))
        label,band=hits.values()[0]
        emit(s,"LOCATED",label)
        hud(s,True)
        mark(s,"GUARDED")
        interact(s,kind,band,label,"INTERACT_PENDING")
    if mode=="STASH":
        started=task.elapsed_milliseconds()
        splits,inventory=0,0
        action.call(id="poe2/stash-move",inputs=dict(expectedProcessId=s["pid"],x=440,y=1136))
        for i in range(8):
            task.sleep(milliseconds=300 if i==0 else 400)
            p=observe(s,attempt=i+1,started=started)
            if p["panel"]=="STASH":
                break
            if p["panel"]=="HUD":
                continue
            # Only a later rail can straddle the opening. Never accept it as STASH.
            if p["panel"] not in ["INVENTORY","UNKNOWN"] or p.get("titleAt",s["at"])[:-1]>=s["at"][:-1]:
                fail("MERCHANT_ROUTE_PANEL")
            splits+=1
            if p["panel"]=="INVENTORY":
                inventory+=1
            if inventory>1 or splits>2:
                fail("MERCHANT_ROUTE_PANEL")
        if p["panel"]!="STASH" or p["selected"]<1 or p["selected"]>p["tabCount"]:
            fail("MERCHANT_ROUTE_NO_STASH")
        selected,count=p["selected"],p["tabCount"]
    else:
        for i in range(1 if mode=="MANAGE" else 8):
            if mode!="MANAGE":
                task.sleep(milliseconds=200 if i==0 else 450)
            search="DIALOGUE_NEAR"
            dialog=sign(s,search,0)
            if not dialog["matched"]:
                search="DIALOGUE"
                dialog=sign(s,search,0)
            if dialog.get("reason")=="AMBIGUOUS":
                fail("MERCHANT_ROUTE_DIALOGUE_AMBIGUOUS")
            if dialog["matched"]:
                break
        if not dialog["matched"]:
            fail("MERCHANT_ROUTE_NO_DIALOGUE_"+dialog.get("reason","UNKNOWN"))
        label=dialog
        emit(s,"LOCATED",label)
        interact(s,search,0,dialog,"MANAGE_PENDING")
        for attempt in range(3):
            task.sleep(milliseconds=250)
            r=action.call(id="poe2/merchant-state",inputs=dict(mode="CLOSE"))
            check(s,r,r["capturedAt"])
            if r["state"]!="UNKNOWN":
                break
        if r["state"]!="SHOP" or observe(s)["panel"]!="INVENTORY":
            fail("MERCHANT_ROUTE_NO_SHOP")
        selected,count=6,1
    emit(s,"OPEN",label)
    return dict(mode=mode,processId=s["pid"],source="resident-wgc",verifiedAt=s["at"],selected=selected,tabCount=count,layout=p["layout"] if mode=="STASH" else "NONE")
