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
    payload=dict(phase=phase,elapsedMs=task.elapsed_milliseconds(),capturedAt=s["at"],price=s["price"])
    if "target" in s:
        payload["target"]=s["target"]
    stream.emit(type="action.poe2.merchant-sell",payload=payload)

def empty(s):
    b=action.call(id="poe2/inventory-grid",inputs=dict(layout="KEYBOARD",expectedProcessId=s["pid"],after=s["at"]))
    if len(b["times"])!=6 or b["cells"]!=["EMPTY"]*60:
        fail("MERCHANT_SELL_BAG_NOT_EMPTY")
    for t in b["times"]:
        stamp(s,b,t)

def route(s,mode):
    r=verify(s,action.call(id="poe2/merchant-route",inputs=dict(mode=mode,expectedProcessId=s["pid"])))
    if r["mode"]!=mode or (mode=="SHOP" and r["selected"]!=6):
        fail("MERCHANT_SELL_ROUTE")
    event(s,mode)
    return r

def integer(v):
    if type(v) not in ["int","float"] or int(v)!=v:
        fail("MERCHANT_SELL_INTEGER")
    return int(v)

def main(ctx):
    a=ctx.inputs
    pid=integer(a["expectedProcessId"])
    item=dict(a["item"])
    for k in ["row","column","width","height","tabIndex","tabCount"]:
        item[k]=integer(item[k])
    price=dict(a["price"],amount=integer(a["price"]["amount"]))
    s=dict(pid=pid,price=price,at="")
    w,h=item["width"],item["height"]
    limit=12 if item["layout"]=="NORMAL" else 24
    if (a["confirmation"]!="LIST_EXACT_STASH_ITEM" or (w,h) not in [(1,1),(2,2),(2,3)] or
        item["tabIndex"]>item["tabCount"] or item["row"]+h-1>limit or item["column"]+w-1>limit):
        fail("MERCHANT_SELL_PLAN")
    # merchant-route observes keyboard HUD twice before its first input.
    stash=route(s,"STASH")
    if stash["tabCount"]!=item["tabCount"]:
        fail("MERCHANT_SELL_TAB_COUNT")
    tab=action.call(id="poe2/select-stash-tab",inputs=dict(expectedProcessId=pid,expectedTab=stash["selected"],
        tabIndex=item["tabIndex"],tabCount=item["tabCount"],after=s["at"]))
    stamp(s,tab,tab["capturedAt"])
    if (tab["panel"]!="STASH" or tab["selected"]!=item["tabIndex"] or tab["layout"]!=item["layout"] or
        tab["tabCount"]!=item["tabCount"] or tab["inputMode"]!="KEYBOARD"):
        fail("MERCHANT_SELL_SOURCE_TAB")
    req={k:item[k] for k in ["row","column","width","height","fingerprint"]}
    event(s,"WITHDRAW_PENDING")
    moved=verify(s,action.call(id="poe2/stash-withdraw",inputs=dict(expectedProcessId=pid,mode="WITHDRAW",requireEmptyAfter=s["at"],
        modifier=a["modifier"],tabIndex=item["tabIndex"],tabCount=item["tabCount"],layout=item["layout"],
        confirmation="WITHDRAW_TO_BACKPACK_ONLY",items=[req])))
    if (moved["result"]!="VERIFIED" or moved["verified"]!=1 or len(moved["items"])!=1 or
        any([moved[k]!=item[k] for k in ["layout","tabIndex","tabCount"]]) or
        any([moved["items"][0][k]!=v for k,v in req.items()])):
        fail("MERCHANT_SELL_WITHDRAW")
    event(s,"WITHDRAWN")
    hud=action.call(id="poe2/close-panel",inputs=dict(panel="STASH",expectedProcessId=pid,after=s["at"]))
    stamp(s,hud,hud["capturedAt"])
    if hud["panel"]!="HUD" or hud["inputMode"]!="KEYBOARD":
        fail("MERCHANT_SELL_CLOSE_STASH")
    route(s,"SHOP")
    audit=verify(s,action.call(id="poe2/backpack-audit",inputs=dict(expectedProcessId=pid,modifier=a["modifier"])))
    if audit["result"]!="COMPLETE" or audit["unresolved"] or len(audit["items"])!=1 or audit["modifier"]!=a["modifier"]:
        fail("MERCHANT_SELL_SINGLE")
    entry=audit["items"][0]
    bag={k:moved["items"][0][k] for k in ["inventoryRow","inventoryColumn","width","height","fingerprint"]}
    if (any([entry[k]!=v for k,v in bag.items()]) or entry["rarity"]!="稀有" or
        (h==1 and entry["itemClass"] not in ["戒指","項鍊","珠寶"])):
        fail("MERCHANT_SELL_AUDIT")
    expected=["EMPTY"]*60
    for j in range(h):
        for i in range(w):
            expected[(bag["inventoryRow"]-1+j)*12+bag["inventoryColumn"]-1+i]="OCCUPIED"
    if audit["cells"]!=expected:
        fail("MERCHANT_SELL_AUDIT_GRID")
    event(s,"AUDITED")
    space=verify(s,action.call(id="poe2/merchant-space",inputs=dict(expectedProcessId=pid,height=h)))
    if space["height"]!=h or space["target"]["tab"]!="6":
        fail("MERCHANT_SELL_SPACE")
    s["target"]=space["target"]
    event(s,"AVAILABLE")
    plan=dict(item=bag,target=s["target"],price=price,modifier=a["modifier"],inlineAuditAt=audit["verifiedAt"])
    event(s,"APPLY_PENDING")
    listed=verify(s,action.call(id="poe2/merchant-list",inputs=dict(plan,mode="APPLY",expectedProcessId=pid,
        reviewedAt=space["verifiedAt"],confirmation="LIST_ONE_AT_PRICE")))
    if listed["result"]!="LISTED" or listed["mode"]!="APPLY" or any([listed[k]!=v for k,v in plan.items()]):
        fail("MERCHANT_SELL_UNVERIFIED")
    event(s,"LISTED")
    empty(s)
    # The successful review parked the pointer after a fresh copy.
    # No intervening input, only the final empty-grid observation.
    event(s,"CLOSING")
    done=action.call(id="poe2/close-merchant",inputs=dict(expectedProcessId=pid,after=listed["verifiedAt"],cursor="CLEAR_FOOTER"))
    stamp(s,done,done["capturedAt"])
    if done["panel"]!="HUD" or done["inputMode"]!="KEYBOARD":
        fail("MERCHANT_SELL_END_HUD")
    event(s,"VERIFIED")
    return dict(processId=pid,source="resident-wgc",verifiedAt=s["at"],item=item,price=price,target=s["target"],
                panel="HUD",bag="EMPTY",result="LISTED")
