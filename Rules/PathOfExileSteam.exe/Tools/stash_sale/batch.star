# Group once in first-seen order. Keep source plans private to this invocation.
def batch_tab(current, index, stamp):
    if current["selected"] == index:
        return current
    r = action.call(id="poe2/select-stash-tab", inputs=dict(
        expectedProcessId=current["processId"], expectedTab=current["selected"],
        tabCount=current["tabCount"], tabIndex=index, after=stamp))
    if (r["processId"] != current["processId"] or r["tabCount"] != current["tabCount"] or
        r["capturedAt"][:-1] <= stamp[:-1] or r["selected"] != index or
        r["panel"] != "STASH" or r["inputMode"] != "KEYBOARD"):
        fail("BATCH_TAB_CHANGED")
    return r

# Only reviewed, non-stackable objects. Empty boards need affirmative
# evidence: a memory miss alone never proves an empty bag or source.
def memory_rows(s, surface, allow_empty):
    bag = surface == "BACKPACK"
    cols, rows = (12,5) if bag else (s["size"],s["size"])
    args = dict(expectedProcessId=s["pid"],surface=surface,details=True,
                mode="MEMORY_THEN_GRID" if allow_empty else "MEMORY_ONLY")
    if not bag:
        args["layout"] = s["layout"]
    v = action.call(id="poe2/stash-page-read",inputs=args)
    if v["processId"]!=s["pid"] or v.get("surface")!=surface:
        fail("BATCH_MEMORY_BINDING")
    if allow_empty and v["source"]=="resident-wgc":
        if (v["status"]!="OCCUPANCY_ONLY" or v["states"]!="E"*(rows*cols) or
            v["attempts"][0]["status"]!="NO_VISIBLE_ITEMS" or
            (not bag and (v["tabIndex"],v["tabCount"],v["layout"])!=(s["index"],s["tabs"],s["layout"]))):
            fail("BATCH_MEMORY_EMPTY_UNPROVEN")
        fresh(s,v,v["before"])
        fresh(s,v,v["after"])
        return {}
    if (v["source"]!="process-memory" or v["status"]!="PARTIAL_ITEMS" or
        v["geometry"]!="%dx%d"%(cols,rows) or not v["items"]):
        fail("BATCH_MEMORY_SOURCE")
    result, used = {}, {}
    for it in v["items"]:
        r,c,w,h = it["row"],it["column"],it["width"],it["height"]
        if min(r,c,w,h)<1 or r+h>rows+1 or c+w>cols+1:
            fail("BATCH_MEMORY_EXTENT")
        for cell in rectangle((r-1)*cols+c-1,cols,w,h):
            if cell in used:
                fail("BATCH_MEMORY_OVERLAP")
            used[cell]=True
        result[(r,c)] = {k:value for k,value in it.items() if k not in ["row","column","missing"]}
    return result

def memory_guard(s):
    p=action.call(id="poe2/snapshot-panel",inputs=dict(verifyLayout=s["layout"],
        expectedTab=dict(index=s["index"],count=s["tabs"])))
    fresh(s,p,p["capturedAt"])
    if (p.get("stashKind") or p["panel"]!="STASH" or p["inputMode"]!="KEYBOARD" or
        (p["selected"],p["tabCount"],p["layout"])!=(s["index"],s["tabs"],s["layout"])):
        fail("BATCH_MEMORY_PAGE")

def memory_page(s,current,index,group):
    current=batch_tab(current,index,s["stamp"])
    if current["layout"]!=group[0]["layout"] or current.get("stashKind"):
        fail("BATCH_MEMORY_PAGE")
    s.update(index=index,layout=current["layout"],size=12 if current["layout"]=="NORMAL" else 24)
    if current["capturedAt"][:-1]>s["stamp"][:-1]:
        fresh(s,current,current["capturedAt"])
    return current

def memory_targets(s,group):
    board=memory_rows(s,"STASH",False)
    for req in group:
        origin=(req["row"],req["column"])
        if board.get(origin)!=req["target"]:
            fail("BATCH_MEMORY_IDENTITY tab=%d row=%d column=%d"%(s["index"],origin[0],origin[1]))
        board.pop(origin)
    return board

def memory_batch(a):
    # Schema integers may arrive as integral floats from a JSON handoff.
    a=dict(a,tabCount=int(a["tabCount"]),expectedProcessId=int(a["expectedProcessId"]))
    pages, targets = {}, []
    for i,it in enumerate(a["items"]):
        it=dict(it,tabIndex=int(it["tabIndex"]),width=int(it["width"]),height=int(it["height"]),
                row=int(it["row"]),column=int(it["column"]))
        index=it["tabIndex"]
        identity=it["memoryIdentity"]
        if (index>a["tabCount"] or "stackCount" in identity or
            (identity["identification"]=="UNKNOWN" and any([k in identity for k in ["rarity","itemLevel","affixes"]]))):
            fail("BATCH_MEMORY_INCOMPLETE")
        target=dict(identity,width=it["width"],height=it["height"])
        if target in targets:
            fail("BATCH_MEMORY_AMBIGUOUS")
        targets.append(target)
        group=pages.setdefault(index,[])
        size=12 if it["layout"]=="NORMAL" else 24
        if (it["row"]+it["height"]>size+1 or it["column"]+it["width"]>size+1 or
            (group and group[0]["layout"]!=it["layout"])):
            fail("BATCH_LAYOUT")
        group.append(dict(it,itemIndex=i+1,target=target))
    pid=a["expectedProcessId"]
    current=action.call(id="poe2/open-stash",inputs=dict(expectedProcessId=pid))["opened"]
    if (current["processId"]!=pid or current.get("stashKind") or current["panel"]!="STASH" or
        current["inputMode"]!="KEYBOARD" or current["tabCount"]!=a["tabCount"]):
        fail("BATCH_STASH_CHANGED")
    s=dict(pid=pid,tabs=a["tabCount"],stamp="",started=task.elapsed_milliseconds(),done=0,mode="WITHDRAW")
    fresh(s,current,current["capturedAt"])
    before=memory_rows(s,"BACKPACK",True)
    bag=["EMPTY"]*60
    for (r,c),it in before.items():
        if it in targets:
            fail("BATCH_MEMORY_AMBIGUOUS")
        for cell in rectangle((r-1)*12+c-1,12,it["width"],it["height"]):
            bag[cell]="OCCUPIED"
    ordered=[it for group in pages.values() for it in group]
    room(bag,ordered)
    # Check all selected origins before a cross-page burst. Revisit only
    # when needed, with a fresh map on each actual transfer page.
    if len(pages)>1:
        for index,group in pages.items():
            current=memory_page(s,current,index,group)
            memory_targets(s,group)
    intents=[]
    for index,group in pages.items():
        current=memory_page(s,current,index,group)
        memory_guard(s)
        remaining=memory_targets(s,group)
        for req in group:
            start=elapsed(s)
            point=transfer_point(s,req)
            moved=action.call(id="poe2/stash-move",inputs=point)
            if (moved["observedX"],moved["observedY"])!=(point["x"],point["y"]):
                fail("WITHDRAW_CURSOR_CHANGED")
            task.sleep(milliseconds=50)
            s["batch"]=dict(transferIndex=len(intents)+1,unitIndex=1,itemIndex=req["itemIndex"],
                tabIndex=index,sourceRow=req["row"],sourceColumn=req["column"],
                width=req["width"],height=req["height"],source="process-memory")
            intents.append(s["batch"])
            event(s,"QUICK_CLICK",req)
            require_fresh_source(s,start)
            click=action.call(id="poe2/withdraw-item",inputs=dict(point,modifier=a["modifier"]))
            if (not click["ctrlVerified"] or not click["released"] or
                (click["screenX"],click["screenY"])!=(point["x"],point["y"])):
                fail("BATCH_MEMORY_CLICK")
        action.call(id="poe2/stash-move",inputs=dict(expectedProcessId=pid,x=440,y=1136))
        task.sleep(milliseconds=450)
        memory_guard(s)
        if memory_rows(s,"STASH",not remaining)!=remaining:
            fail("BATCH_MEMORY_SOURCE_DELTA")
    after=memory_rows(s,"BACKPACK",False)
    if any([after.get(loc)!=it for loc,it in before.items()]) or len(after)!=len(before)+len(ordered):
        fail("BATCH_MEMORY_BAG_DELTA")
    receipts=[]
    for req,intent in zip(ordered,intents):
        hits=[loc for loc,it in after.items() if loc not in before and it==req["target"]]
        if len(hits)!=1:
            fail("BATCH_MEMORY_DELIVERY")
        r,c=hits[0]
        receipts.append(dict(row=req["row"],column=req["column"],width=req["width"],height=req["height"],
            inventoryRow=r,inventoryColumn=c,batch=dict(intent,inventoryRow=r,inventoryColumn=c)))
    for receipt in receipts:
        s["index"]=receipt["batch"]["tabIndex"]
        s["done"]+=1
        s["batch"]=receipt["batch"]
        event(s,"ITEM_VERIFIED",receipt)
    return dict(result="VERIFIED",processId=pid,source="process-memory",panel="STASH",
                selected=current["selected"],tabCount=s["tabs"],verifiedAt=s["stamp"],
                verified=len(receipts),items=receipts,modifier=a["modifier"])

def main(ctx):
    a = ctx.inputs
    if a["confirmation"] != "WITHDRAW_TO_BACKPACK_ONLY":
        fail("WITHDRAW_CONFIRMATION_REQUIRED")
    if a.get("source")=="process-memory":
        return memory_batch(a)
    pages, units = {}, {}
    count = 0
    for i, entry in enumerate(a["items"]):
        index = entry["tabIndex"]
        if "itemName" in entry and not entry["itemName"].strip():
            fail("BATCH_NAME")
        src = {k:v for k,v in entry.items() if k != "tabIndex"}
        if "origin" in entry:
            src = dict(entry["origin"], fingerprint=entry["fingerprint"], itemName=entry["itemName"])
        pages.setdefault(index, []).append(src)
        for j in range(entry.get("quantity", 1)):
            count += 1
            if count > 12:
                fail("WITHDRAW_BATCH_SIZE")
            units.setdefault(index, []).append(dict(itemIndex=i+1, unitIndex=j+1))

    pid = a["expectedProcessId"]
    current = action.call(id="poe2/open-stash", inputs=dict(expectedProcessId=pid))["opened"]
    tabs = current["tabCount"]
    if (current["processId"] != pid or current["panel"] != "STASH" or current["inputMode"] != "KEYBOARD" or
        max(pages.keys()) > tabs or a.get("tabCount", tabs) != tabs):
        fail("BATCH_STASH_CHANGED")
    stamp = current["capturedAt"]
    plans, remaining, bag = {}, [], None
    for index, entries in pages.items():
        current = batch_tab(current, index, stamp)
        if current["layout"] not in ["NORMAL","QUAD"]:
            fail("BATCH_LAYOUT")
        args = dict(expectedProcessId=pid, mode="WITHDRAW", modifier=a["modifier"],
                    confirmation=a["confirmation"], layout=current["layout"], tabIndex=index,
                    tabCount=tabs, items=entries)
        s = begin_withdrawal(args, current["capturedAt"])
        if bag != None and bag != s["bag"]:
            fail("BATCH_BAG_CHANGED")
        bag = s["bag"]
        requests, areas = preflight(s, args, immediate=len(pages)==1)
        if len(requests) != len(units[index]):
            fail("WITHDRAW_BATCH_MISMATCH")
        plans[index] = (s, requests, areas)
        remaining.extend(requests)
        stamp = s["stamp"]
    room(bag, remaining)
    receipts = []
    for index, plan in plans.items():
        s, requests, areas = plan
        if current["selected"] != index:
            current = batch_tab(current, index, stamp)
            if current["layout"] != s["layout"]:
                fail("BATCH_LAYOUT_CHANGED")
            # Keep the preflight source map and neighbour identities. Only
            # verified preceding transfers may change the backpack baseline.
            s["stamp"], s["bag"] = current["capturedAt"], bag
            park(s, True)
            unchanged(s)
        room(s["bag"],remaining[len(receipts):])
        group = [dict(unit,transferIndex=len(receipts)+i+1,width=req["width"],height=req["height"],
                      fingerprint=req["fingerprint"]) for i,(req,unit) in enumerate(zip(requests,units[index]))]
        result = take_checked(s,requests,areas,group,revisit=len(plans)>1)
        receipts.extend(result["items"])
        stamp, bag = s["stamp"], s["bag"]
    return dict(result="VERIFIED", processId=pid, source="resident-wgc", panel="STASH",
                selected=current["selected"], tabCount=tabs, verifiedAt=stamp,
                verified=len(receipts), items=receipts, modifier=a["modifier"])
