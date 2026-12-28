def event(s,phase):
    stream.emit(type="action.poe2.close-merchant",payload=dict(phase=phase,capturedAt=s["at"],elapsedMs=task.elapsed_milliseconds()))

def instant(t):
    if not t.endswith("Z") or t[10]!="T":
        fail("MERCHANT_CLOSE_TIME")
    return t[:19]+"."+((t[20:-1] if t[19]=="." else "")+"000000000")[:9]

def observe(s):
    s["nativeStart"]=task.elapsed_milliseconds()
    r=action.call(id="poe2/merchant-state",inputs=dict(mode="CONTEXT"))
    if (r["processId"]!=s["pid"] or r["source"]!="resident-wgc" or r["inputMode"]!="KEYBOARD" or
        instant(r["capturedAt"])<=instant(s["at"])):
        fail("MERCHANT_CLOSE_EVIDENCE")
    state=r["state"]
    if state not in ["SHOP","HUD","INVENTORY"] or r["panel"]!=("INVENTORY" if state=="SHOP" else state):
        fail("MERCHANT_CLOSE_UNSAFE_"+state)
    s["at"]=r["capturedAt"]
    return state,dict(processId=s["pid"],source=r["source"],capturedAt=s["at"],titleAt=s["at"],
                      inputMode=r["inputMode"],panel=r["panel"],layout="NONE",selected=0,section=0,tabCount=0)

def pair(s):
    state,_=observe(s)
    task.sleep(milliseconds=250)
    other,p=observe(s)
    if state!=other:
        fail("MERCHANT_CLOSE_UNSTABLE")
    return state,p

def nanos(t):
    u=instant(t)
    seconds=int(u[11:13],10)*3600+int(u[14:16],10)*60+int(u[17:19],10)
    return seconds*1000000000+int(u[20:],10)

def current(s,after):
    elapsed=task.elapsed_milliseconds()
    lag=elapsed-s["nativeStart"]
    t=s["at"]
    if elapsed>12000 or t[:10]!=after[:10] or nanos(t)-nanos(after)+lag*1000000>12000000000:
        fail("MERCHANT_CLOSE_EXPIRED")
    return lag<=2000 and nanos(t)-nanos(s["previous"])+lag*1000000<=6000000000

def main(ctx):
    a=ctx.inputs
    s=dict(pid=a["expectedProcessId"],at=a["after"])
    state,_=observe(s)
    if state!="SHOP" or a["cursor"]!="CLEAR_FOOTER":
        fail("MERCHANT_CLOSE_SHOP_REQUIRED")
    if s["at"][:10]!=a["after"][:10] or nanos(s["at"])-nanos(a["after"])>6000000000:
        fail("MERCHANT_CLOSE_EXPIRED")
    # Roll forward only on positive, consecutive shop and clear-footer
    # observations. Never issue another pending event or replay input.
    for attempt in range(3):
        s["previous"]=s["at"]
        task.sleep(milliseconds=250)
        state,_=observe(s)
        if state!="SHOP":
            fail("MERCHANT_CLOSE_UNSTABLE")
        if current(s,a["after"]):
            break
    if not current(s,a["after"]):
        fail("MERCHANT_CLOSE_EXPIRED")
    event(s,"CLOSE_PENDING")
    if not current(s,a["after"]):
        fail("MERCHANT_CLOSE_EXPIRED")
    click=action.call(id="poe2/merchant-dismiss",inputs=dict(expectedProcessId=s["pid"],x=629,y=68))
    if (click["screenWidth"],click["screenHeight"])!=(2560,1440) or abs(click["screenX"]-838)>2 or abs(click["screenY"]-90)>2:
        fail("MERCHANT_CLOSE_RECEIPT")
    task.sleep(milliseconds=600)
    state,p=pair(s)
    if state=="INVENTORY":
        event(s,"INVENTORY_PENDING")
        result=action.call(id="poe2/close-panel",inputs=dict(expectedProcessId=s["pid"],panel="INVENTORY",after=s["at"]))
        if result["panel"]!="HUD" or result["processId"]!=s["pid"] or instant(result["capturedAt"])<=instant(s["at"]):
            fail("MERCHANT_CLOSE_PANEL_RESULT")
        s["at"]=result["capturedAt"]
        task.sleep(milliseconds=150)
        state,p=pair(s)
    if state!="HUD":
        fail("MERCHANT_CLOSE_NO_HUD")
    # A dialogue can coexist with an intact game HUD. Never dismiss it.
    for band in [0,1]:
        d=action.call(id="poe2/merchant-sign",inputs=dict(kind="DIALOGUE",band=band))
        if d["processId"]!=s["pid"] or d["source"]!="resident-wgc" or instant(d["capturedAt"])<=instant(s["at"]):
            fail("MERCHANT_CLOSE_EVIDENCE")
        if d["matched"] or d["reason"]=="AMBIGUOUS":
            fail("MERCHANT_CLOSE_DIALOGUE")
        s["at"]=d["capturedAt"]
    event(s,"VERIFIED")
    return p
