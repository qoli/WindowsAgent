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

def dialogue(s,last=1):
    # Disjoint anchor rows. Each candidate must prove all three captions
    # together. On confirmation read the previously matched band last.
    first=sign(s,"DIALOGUE",1-last)
    second=sign(s,"DIALOGUE",last)
    if (first["reason"]=="AMBIGUOUS" or second["reason"]=="AMBIGUOUS" or
        (first["matched"] and second["matched"])):
        return dict(second,matched=False,reason="AMBIGUOUS",x=0,y=0,candidates=first["candidates"]+second["candidates"])
    if first["matched"] or (not second["matched"] and not second["candidates"]):
        return dict(first,band=1-last)
    return dict(second,band=last)

def observe(s,attempt=0,started=0):
    args=dict(expectedProcessId=s["pid"])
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

def context(s):
    r=action.call(id="poe2/merchant-state",inputs=dict(mode="CONTEXT"))
    check(s,r,r["capturedAt"])
    return r

def probe(s,stage):
    r=context(s)
    sample=dict(stage=stage,capturedAt=s["at"],panel=r["panel"],inputMode=r["inputMode"],state=r["state"])
    if "life" in r:
        sample["life"]=r["life"]
    stream.emit(type="action.poe2.merchant-route",payload=dict(sample,phase="HUD_PROBE",elapsedMs=task.elapsed_milliseconds()))
    return sample

def hud(s,guard):
    r=probe(s,"GUARD" if guard else "ENTRY")
    if r["panel"]!="HUD" or r["inputMode"]!="KEYBOARD":
        fail("MERCHANT_ROUTE_HUD")
    if not guard:
        return
    d=dialogue(s)
    if r["state"]!="HUD" or d["matched"] or d.get("reason")=="AMBIGUOUS":
        fail("MERCHANT_ROUTE_OVERLAY")

def confirmed(s,kind,i,previous):
    started=task.elapsed_milliseconds()
    r=dialogue(s,last=i) if kind=="DIALOGUE" else sign(s,kind,i)
    if kind=="DIALOGUE" and (r["reason"]=="AMBIGUOUS" or r.get("band")!=i):
        fail("MERCHANT_ROUTE_DIALOGUE_AMBIGUOUS" if r["reason"]=="AMBIGUOUS" else "MERCHANT_ROUTE_CHANGED")
    if not r["matched"] or (r["x"],r["y"])!=(previous["x"],previous["y"]):
        fail("MERCHANT_ROUTE_CHANGED")
    if task.elapsed_milliseconds()-started>1500:
        fail("MERCHANT_ROUTE_EXPIRED")
    return r,started

def interact(s,kind,i,previous,phase):
    r,started=confirmed(s,kind,i,previous)
    x,y=(3*r["x"]+2)//4,(3*r["y"]+2)//4
    world=kind in ["ANGE","STASH"]
    if world:
        # Use exactly the native pixel that click-reference will map to.
        px,py=x*4//3,y*4//3
        emit(s,"HOVER_PENDING",dict(x=px,y=py))
        if task.elapsed_milliseconds()-started>1500:
            fail("MERCHANT_ROUTE_EXPIRED")
        move=action.call(id="poe2/merchant-route-aim",inputs=dict(expectedProcessId=s["pid"],x=px,y=py))
        if (move["observedX"],move["observedY"])!=(px,py):
            fail("MERCHANT_ROUTE_CURSOR")
        task.sleep(milliseconds=120)
        r,started=confirmed(s,kind,i,previous)
        emit(s,"HOVER_VERIFIED",r)
    emit(s,phase,r)
    if task.elapsed_milliseconds()-started>1500:
        fail("MERCHANT_ROUTE_EXPIRED")
    click=action.call(id="poe2/merchant-interact",inputs=dict(expectedProcessId=s["pid"],x=x,y=y))
    if world:
        if (click["screenWidth"],click["screenHeight"],click["screenX"],click["screenY"])!=(2560,1440,px,py):
            fail("MERCHANT_ROUTE_CLICK_RECEIPT")
        emit(s,"INTERACT_SENT",dict(x=px,y=py))

def surface_ready(s,kind):
    if not s["memory"]:
        return True
    r=action.call(id="poe2/stash-page-memory",inputs=dict(
        surfaceOnly=True,surface=kind,expectedProcessId=s["pid"]))
    if r["processId"]!=s["pid"] or r["status"] not in ["SURFACE_VISIBLE","SURFACE_HIDDEN"]:
        fail("MERCHANT_ROUTE_MEMORY")
    return r["status"]=="SURFACE_VISIBLE"

def main(ctx):
    mode=ctx.inputs["mode"]
    s=dict(pid=ctx.inputs["expectedProcessId"],at="",memory=ctx.inputs.get("visibleContent",False))
    if mode=="CHECK_HUD":
        sample=probe(s,"CHECK")
        d=dialogue(s)
        return dict(processId=s["pid"],source="resident-wgc",mode=mode,verifiedAt=s["at"],
                    context=sample,dialogue=dict(capturedAt=s["at"],matched=d["matched"],
                    reason=d["reason"],candidates=d["candidates"]))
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
        p=None
        action.call(id="poe2/stash-move",inputs=dict(expectedProcessId=s["pid"],x=440,y=1136))
        for i in range(8):
            task.sleep(milliseconds=300 if i==0 else 400)
            if not surface_ready(s,"STASH"):
                continue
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
        if not p or p["panel"]!="STASH" or p["selected"]<1 or p["selected"]>p["tabCount"]:
            fail("MERCHANT_ROUTE_NO_STASH")
        selected,count=p["selected"],p["tabCount"]
    else:
        for i in range(1 if mode=="MANAGE" else 8):
            if mode!="MANAGE":
                task.sleep(milliseconds=200 if i==0 else 450)
            dialog=dialogue(s)
            if dialog.get("reason")=="AMBIGUOUS":
                fail("MERCHANT_ROUTE_DIALOGUE_AMBIGUOUS")
            if dialog["matched"]:
                break
        if not dialog["matched"]:
            fail("MERCHANT_ROUTE_NO_DIALOGUE_"+dialog.get("reason","UNKNOWN"))
        label=dialog
        emit(s,"LOCATED",label)
        interact(s,"DIALOGUE",dialog["band"],dialog,"MANAGE_PENDING")
        r=None
        for attempt in range(3):
            task.sleep(milliseconds=250)
            if not surface_ready(s,"SHOP"):
                r=None
                continue
            r=context(s)
            sample=dict(phase="SHOP_PROBE",attempt=attempt+1,capturedAt=s["at"],elapsedMs=task.elapsed_milliseconds(),
                        state=r["state"],panel=r["panel"],inputMode=r["inputMode"])
            if "life" in r:
                sample["life"]=r["life"]
            stream.emit(type="action.poe2.merchant-route",payload=sample)
            if r["state"]!="UNKNOWN":
                break
        if not r:
            fail("MERCHANT_ROUTE_SHOP_HIDDEN")
        if r["state"]!="SHOP" or r["panel"]!="INVENTORY" or r["inputMode"]!="KEYBOARD":
            fail("MERCHANT_ROUTE_NO_SHOP state=%s panel=%s inputMode=%s shopReason=%s" % (r["state"],r["panel"],r["inputMode"],r.get("life",{}).get("shopReason","UNKNOWN")))
        selected,count=1,1
    emit(s,"OPEN",label)
    return dict(mode=mode,processId=s["pid"],source="resident-wgc",verifiedAt=s["at"],selected=selected,tabCount=count,layout=p["layout"] if mode=="STASH" else "NONE")
