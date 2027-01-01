def select_source(s,stash,item,pid):
    if stash["tabCount"]!=item["tabCount"]:
        fail("MERCHANT_SELL_TAB_COUNT")
    if stash["selected"]==item["tabIndex"]:
        if stash["layout"]!=item["layout"]:
            fail("MERCHANT_SELL_SOURCE_TAB")
        return
    tab=action.call(id="poe2/select-stash-tab",inputs=dict(expectedProcessId=pid,expectedTab=stash["selected"],
        tabIndex=item["tabIndex"],tabCount=item["tabCount"],after=s["at"]))
    stamp(s,tab,tab["capturedAt"])
    if (tab["panel"]!="STASH" or tab["selected"]!=item["tabIndex"] or tab["layout"]!=item["layout"] or
        tab["tabCount"]!=item["tabCount"] or tab["inputMode"]!="KEYBOARD"):
        fail("MERCHANT_SELL_SOURCE_TAB")

def stamp(s,r,t):
    if task.elapsed_milliseconds()>420000:
        fail("MERCHANT_SELL_DEADLINE")
    if r["processId"]!=s["pid"] or r["source"]!="resident-wgc" or not t.endswith("Z") or t[:-1]<=s["at"][:-1]:
        fail("MERCHANT_SELL_STALE")
    s["at"]=t

def verify(s,r):
    stamp(s,r,r["verifiedAt"])
    return r

def event(s,phase):
    now=task.elapsed_milliseconds()
    payload=dict(phase=phase,elapsedMs=now,stageMs=now-s.get("previous",0),capturedAt=s["at"],price=s["price"])
    s["previous"]=now
    stream.emit(type="action.poe2.merchant-sell",payload=payload)

def route(s,mode):
    args=dict(mode=mode,expectedProcessId=s["pid"])
    if s["memory"]:
        args["visibleContent"]=True
    r=verify(s,action.call(id="poe2/merchant-route",inputs=args))
    if r["mode"]!=mode or (mode=="SHOP" and (r["selected"]!=1 or r["tabCount"]!=1)):
        fail("MERCHANT_SELL_ROUTE")
    event(s,mode)
    return r

def integer(v):
    if type(v) not in ["int","float"] or int(v)!=v:
        fail("MERCHANT_SELL_INTEGER")
    return int(v)

def delivery(audit,bag,baseline):
    # A verified withdrawal added exactly this rectangle. Match the audit
    # independently of traversal order and reject duplicate identities.
    row,col=bag["inventoryRow"]-1,bag["inventoryColumn"]-1
    w,h=bag["width"],bag["height"]
    if (len(baseline)!=60 or any([v not in ["EMPTY","OCCUPIED"] for v in baseline]) or
        row<0 or col<0 or row+h>5 or col+w>12):
        fail("MERCHANT_SELL_BASELINE")
    expected=list(baseline)
    for y in range(row,row+h):
        for x in range(col,col+w):
            if expected[y*12+x]!="EMPTY":
                fail("MERCHANT_SELL_DELTA_OVERLAP")
            expected[y*12+x]="OCCUPIED"
    if audit["occupancy"]!=expected:
        fail("MERCHANT_SELL_AUDIT_GRID")
    matches=[e for e in audit["items"] if e["fingerprint"]==bag["fingerprint"]]
    if len(matches)!=1:
        fail("MERCHANT_SELL_IDENTITY")
    return matches[0]

# Compare item fields across transfers, excluding row, column and missing.
def record(it):
    return {k:v for k,v in it.items() if k not in ["row","column","missing"]}

def live_items(s,surface,item):
    args=dict(surface=surface,expectedProcessId=s["pid"],details=True)
    bag=surface=="BACKPACK"
    if not bag:
        args["layout"]=item["layout"]
    view=action.call(id="poe2/stash-page-read",inputs=dict(args,mode="MEMORY_THEN_GRID"))
    if view["processId"]!=s["pid"] or view.get("surface")!=surface:
        fail("MERCHANT_MEMORY_BINDING")
    if view["source"]=="resident-wgc":
        # Only an entirely empty board may be established without identity.
        size=60 if bag else (144 if item["layout"]=="NORMAL" else 576)
        if (view["status"]!="OCCUPANCY_ONLY" or view["states"]!="E"*size or
            view["before"][:-1]<=s["at"][:-1] or (not bag and
            (view["tabIndex"]!=item["tabIndex"] or view["tabCount"]!=item["tabCount"] or view["layout"]!=item["layout"]))):
            fail("MERCHANT_MEMORY_UNCERTAIN")
        stamp(s,view,view["after"])
        return {}
    geometry="12x5" if bag else ("12x12" if item["layout"]=="NORMAL" else "24x24")
    if (view["source"]!="process-memory" or view["status"]!="PARTIAL_ITEMS" or
        view["geometry"]!=geometry or not view["items"]):
        fail("MERCHANT_MEMORY_SOURCE")
    rows={(it["row"],it["column"]):record(it) for it in view["items"]}
    if len(rows)!=len(view["items"]):
        fail("MERCHANT_MEMORY_DUPLICATE")
    return rows

def bag_cells(rows):
    cells=["EMPTY"]*60
    for (r,c),it in rows.items():
        if r<1 or c<1 or r+it["height"]>6 or c+it["width"]>13:
            fail("MERCHANT_MEMORY_EXTENT")
        for y in range(r-1,r-1+it["height"]):
            for x in range(c-1,c-1+it["width"]):
                if cells[12*y+x]!="EMPTY":
                    fail("MERCHANT_MEMORY_OVERLAP")
                cells[12*y+x]="OCCUPIED"
    return cells

def page_guard(s,item):
    p=action.call(id="poe2/snapshot-panel",inputs=dict(verifyLayout=item["layout"],expectedTab=dict(index=item["tabIndex"],count=item["tabCount"])))
    if p.get("stashKind") or p["processId"]!=s["pid"] or not p["capturedAt"].endswith("Z") or p["capturedAt"][:-1]<=s["at"][:-1]:
        fail("MERCHANT_MEMORY_PAGE")
    s["at"]=p["capturedAt"]
    if (p["panel"]!="STASH" or p["inputMode"]!="KEYBOARD" or p["layout"]!=item["layout"] or
        p["selected"]!=item["tabIndex"] or p["tabCount"]!=item["tabCount"]):
        fail("MERCHANT_MEMORY_PAGE")

def incomplete(it,target):
    if it and target.get("corrupted") and "corrupted" not in it and dict(it,corrupted=True)==target:
        return True
    return (it and it.get("identification")=="UNKNOWN" and target["identification"]=="IDENTIFIED" and
            it.get("baseName") and ("itemLevel" in it or "rarity" in it) and
            all([target.get(k)==v for k,v in it.items() if k!="identification"]))

def inspect_live(s,surface,item,rows,loc,target):
    r,c=loc
    args=dict(expectedProcessId=s["pid"],surface=surface,details=True,inspectAt=dict(row=r,column=c))
    if surface=="STASH":
        args["layout"]=item["layout"]
    else:
        xs=[1731,1801,1871,1942,2012,2082,2152,2222,2293,2363,2433,2503]
        ys=[823,893,963,1033,1103]
        action.call(id="poe2/inventory-move",inputs=dict(expectedProcessId=s["pid"],x=xs[c-1],y=ys[r-1]))
    task.sleep(milliseconds=310)
    obs=action.call(id="poe2/stash-page-memory",inputs=args)
    if obs["processId"]!=s["pid"] or obs["status"]!="PARTIAL_ITEMS":
        fail("MERCHANT_MEMORY_TIP_BINDING")
    actual={(v["row"],v["column"]):record(v) for v in obs["items"]}
    expected=dict(rows)
    expected[loc]=target
    if actual!=expected or len(actual)!=len(obs["items"]):
        fail("MERCHANT_MEMORY_TIP_CHANGED")
    if surface=="BACKPACK":
        action.call(id="poe2/inventory-move",inputs=dict(expectedProcessId=s["pid"],x=2170,y=1170))
    return actual

def delivered_items(s,item,before,target):
    rows=live_items(s,"BACKPACK",item)
    bag_cells(rows)
    added=[loc for loc in rows if loc not in before]
    if len(added)!=1 or any([rows.get(loc)!=v for loc,v in before.items()]):
        fail("MERCHANT_MEMORY_DELTA")
    loc=added[0]
    if incomplete(rows[loc],target):
        rows=inspect_live(s,"BACKPACK",item,rows,loc,target)
    return rows

def memory_delivery(s,a,item):
    identity=item["memoryIdentity"]
    w,h=item["width"],item["height"]
    # No Mods component is normal for many visible objects. Unknown flags
    # on an actual modifier record cannot establish its complete identity.
    if (identity["identification"]=="UNKNOWN" and
        any([k in identity for k in ["rarity","itemLevel","affixes"]])):
        fail("MERCHANT_MEMORY_INCOMPLETE")
    target=dict(identity,width=w,height=h)
    before=live_items(s,"BACKPACK",item)
    if (before and not a.get("preserveBag")) or target in before.values() or any([incomplete(it,target) for it in before.values()]):
        fail("MERCHANT_MEMORY_BASELINE")
    # A shortcut can merge a stack into a retained slot before its delta
    # can be checked. Never risk changing the original stack.
    if "stackCount" in identity and any([it["metadataKey"]==identity["metadataKey"] for it in before.values()]):
        fail("MERCHANT_MEMORY_STACK_MERGE")
    baseline=bag_cells(before)
    if not any([all([baseline[(y+j)*12+x+i]=="EMPTY" for j in range(h) for i in range(w)])
                for y in range(6-h) for x in range(13-w)]):
        fail("MERCHANT_MEMORY_CAPACITY")
    page_guard(s,item)
    start=task.elapsed_milliseconds()
    remaining=live_items(s,"STASH",item)
    origin=(item["row"],item["column"])
    # Equal records at other coordinates must remain there after transfer.
    probe=incomplete(remaining.get(origin),target)
    if not probe and remaining.get(origin)!=target:
        fail("MERCHANT_MEMORY_IDENTITY")
    pitch=70 if item["layout"]=="NORMAL" else 35
    point=dict(expectedProcessId=s["pid"],x=23+pitch//2+(item["column"]-1)*pitch,
               y=168+(pitch+1)//2+(item["row"]-1+(h-1)//2)*pitch)
    if probe:
        page_guard(s,item)
        start=task.elapsed_milliseconds()
    cursor=action.call(id="poe2/stash-move",inputs=point)
    if (cursor["observedX"],cursor["observedY"])!=(point["x"],point["y"]):
        fail("MERCHANT_MEMORY_CURSOR")
    if probe:
        inspect_live(s,"STASH",item,remaining,origin,target)
    else:
        task.sleep(milliseconds=50)
    remaining.pop(origin)
    event(s,"WITHDRAW_PENDING")
    if task.elapsed_milliseconds()-start>1500:
        fail("MERCHANT_MEMORY_EXPIRED")
    click=action.call(id="poe2/withdraw-item",inputs=dict(point,modifier=a["modifier"]))
    if not click["ctrlVerified"] or not click["released"] or (click["screenX"],click["screenY"])!=(point["x"],point["y"]):
        fail("MERCHANT_MEMORY_CLICK")
    action.call(id="poe2/stash-move",inputs=dict(expectedProcessId=s["pid"],x=440,y=1136))
    task.sleep(milliseconds=450)
    page_guard(s,item)
    if live_items(s,"STASH",item)!=remaining:
        fail("MERCHANT_MEMORY_SOURCE_DELTA")
    delivered=delivered_items(s,item,before,target)
    found=[loc for loc,it in delivered.items() if it==target]
    if len(found)!=1 or {loc:v for loc,v in delivered.items() if loc!=found[0]}!=before:
        fail("MERCHANT_MEMORY_DELTA")
    bag_cells(delivered)
    r,c=found[0]
    return dict(inventoryRow=r,inventoryColumn=c,width=w,height=h,memoryIdentity=identity),baseline,delivered,before

def main(ctx):
    a=ctx.inputs
    pid=integer(a["expectedProcessId"])
    item=dict(a["item"])
    for k in ["row","column","width","height","tabIndex","tabCount"]:
        item[k]=integer(item[k])
    price=dict(a["price"],amount=integer(a["price"]["amount"]))
    s=dict(pid=pid,price=price,at="",memory="memoryIdentity" in item)
    w,h=item["width"],item["height"]
    limit=12 if item["layout"]=="NORMAL" else 24
    if (a["confirmation"]!="LIST_EXACT_STASH_ITEM" or w<1 or w>2 or h<1 or h>4 or
        item["tabIndex"]>item["tabCount"] or item["row"]+h-1>limit or item["column"]+w-1>limit):
        fail("MERCHANT_SELL_PLAN")
    # merchant-route observes keyboard HUD twice before its first input.
    stash=route(s,"STASH")
    select_source(s,stash,item,pid)
    preserve=a.get("preserveBag",False)
    memory="memoryIdentity" in item
    if memory:
        bag,baseline,delivered,original=memory_delivery(s,a,item)
    else:
        req={k:item[k] for k in ["row","column","width","height","fingerprint"]}
        event(s,"WITHDRAW_PENDING")
        gate={"preserveBagAfter" if preserve else "requireEmptyAfter":s["at"]}
        moved=verify(s,action.call(id="poe2/stash-withdraw",inputs=dict(gate,expectedProcessId=pid,mode="WITHDRAW",
            modifier=a["modifier"],tabIndex=item["tabIndex"],tabCount=item["tabCount"],layout=item["layout"],
            confirmation="WITHDRAW_TO_BACKPACK_ONLY",items=[req])))
        if (moved["result"]!="VERIFIED" or moved["verified"]!=1 or len(moved["items"])!=1 or
            any([moved[k]!=item[k] for k in ["layout","tabIndex","tabCount"]]) or
            any([moved["items"][0][k]!=v for k,v in req.items()])):
            fail("MERCHANT_SELL_WITHDRAW")
        baseline=moved.get("bagBaseline")
        if preserve!=("bagBaseline" in moved):
            fail("MERCHANT_SELL_BASELINE")
    event(s,"WITHDRAWN")
    hud=action.call(id="poe2/close-panel",inputs=dict(panel="STASH",expectedProcessId=pid,after=s["at"]))
    stamp(s,hud,hud["capturedAt"])
    if hud["panel"]!="HUD" or hud["inputMode"]!="KEYBOARD":
        fail("MERCHANT_SELL_CLOSE_STASH")
    event(s,"STASH_CLOSED")
    route(s,"SHOP")
    if memory:
        if delivered_items(s,item,original,delivered[(bag["inventoryRow"],bag["inventoryColumn"])])!=delivered:
            fail("MERCHANT_MEMORY_AUDIT")
    else:
        audit=verify(s,action.call(id="poe2/backpack-audit",inputs=dict(expectedProcessId=pid,modifier=a["modifier"])))
        if audit["result"]!="COMPLETE" or audit["unresolved"] or (not preserve and len(audit["items"])!=1) or audit["modifier"]!=a["modifier"]:
            fail("MERCHANT_SELL_SINGLE")
        bag={k:moved["items"][0][k] for k in ["inventoryRow","inventoryColumn","width","height","fingerprint"]}
        entry=delivery(audit,bag,baseline) if preserve else audit["items"][0]
        if any([entry[k]!=v for k,v in bag.items()]):
            fail("MERCHANT_SELL_AUDIT")
        if not preserve and not audit["soleItem"]:
            fail("MERCHANT_SELL_AUDIT_GRID")
    event(s,"AUDITED")
    plan=dict(item=bag,price=price,modifier=a["modifier"],inlineAuditAt=s["at"])
    if preserve:
        plan["bagBaseline"]=baseline
    event(s,"APPLY_PENDING")
    submitted=verify(s,action.call(id="poe2/merchant-list",inputs=dict(plan,mode="QUICK",expectedProcessId=pid,
        confirmation="QUICK_LIST_AT_PRICE")))
    if submitted["result"]!="SUBMITTED" or submitted["mode"]!="QUICK" or any([submitted[k]!=v for k,v in plan.items()]):
        fail("MERCHANT_SELL_UNVERIFIED")
    if memory and live_items(s,"BACKPACK",item)!=original:
        fail("MERCHANT_MEMORY_RESTORE")
    event(s,"SUBMITTED")
    event(s,"CLOSING")
    done=action.call(id="poe2/close-merchant",inputs=dict(expectedProcessId=pid,after=submitted["verifiedAt"],cursor="CLEAR_FOOTER"))
    stamp(s,done,done["capturedAt"])
    if done["panel"]!="HUD" or done["inputMode"]!="KEYBOARD":
        fail("MERCHANT_SELL_END_HUD")
    event(s,"VERIFIED")
    return dict(processId=pid,source="resident-wgc",verifiedAt=s["at"],item=item,price=price,
                panel="HUD",bag="RESTORED" if preserve else "EMPTY",result="SUBMITTED")
