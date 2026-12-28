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
    r=verify(s,action.call(id="poe2/merchant-route",inputs=dict(mode=mode,expectedProcessId=s["pid"])))
    if r["mode"]!=mode or (mode=="SHOP" and r["selected"]!=6):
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
    if (a["confirmation"]!="LIST_EXACT_STASH_ITEM" or (w,h) not in [(1,1),(2,1),(2,2),(2,3),(2,4)] or
        item["tabIndex"]>item["tabCount"] or item["row"]+h-1>limit or item["column"]+w-1>limit):
        fail("MERCHANT_SELL_PLAN")
    # merchant-route observes keyboard HUD twice before its first input.
    stash=route(s,"STASH")
    select_source(s,stash,item,pid)
    req={k:item[k] for k in ["row","column","width","height","fingerprint"]}
    event(s,"WITHDRAW_PENDING")
    preserve=a.get("preserveBag",False)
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
    audit=verify(s,action.call(id="poe2/backpack-audit",inputs=dict(expectedProcessId=pid,modifier=a["modifier"])))
    if audit["result"]!="COMPLETE" or audit["unresolved"] or (not preserve and len(audit["items"])!=1) or audit["modifier"]!=a["modifier"]:
        fail("MERCHANT_SELL_SINGLE")
    bag={k:moved["items"][0][k] for k in ["inventoryRow","inventoryColumn","width","height","fingerprint"]}
    entry=delivery(audit,bag,baseline) if preserve else audit["items"][0]
    kind,rarity=entry["itemClass"],entry["rarity"]
    eligible=rarity in ["稀有","傳奇"] and (h>1 or (w==1 and kind in ["戒指","項鍊","珠寶"]))
    if (w,h)==(2,1):
        eligible=kind=="腰帶" and rarity in ["稀有","魔法","傳奇"]
    elif (w,h)==(1,1) and rarity=="魔法":
        eligible=kind in ["戒指","項鍊"]
    elif (w,h)==(2,4):
        eligible=kind=="弓" and rarity=="稀有"
    elif (w,h)==(2,3) and rarity=="魔法":
        eligible=kind=="胸甲"
    if any([entry[k]!=v for k,v in bag.items()]) or not eligible:
        fail("MERCHANT_SELL_AUDIT")
    if not preserve and not audit["soleItem"]:
        fail("MERCHANT_SELL_AUDIT_GRID")
    event(s,"AUDITED")
    plan=dict(item=bag,price=price,modifier=a["modifier"],inlineAuditAt=audit["verifiedAt"])
    if preserve:
        plan["bagBaseline"]=baseline
    event(s,"APPLY_PENDING")
    submitted=verify(s,action.call(id="poe2/merchant-list",inputs=dict(plan,mode="QUICK",expectedProcessId=pid,
        confirmation="QUICK_LIST_AT_PRICE")))
    if submitted["result"]!="SUBMITTED" or submitted["mode"]!="QUICK" or any([submitted[k]!=v for k,v in plan.items()]):
        fail("MERCHANT_SELL_UNVERIFIED")
    event(s,"SUBMITTED")
    event(s,"CLOSING")
    done=action.call(id="poe2/close-merchant",inputs=dict(expectedProcessId=pid,after=submitted["verifiedAt"],cursor="CLEAR_FOOTER"))
    stamp(s,done,done["capturedAt"])
    if done["panel"]!="HUD" or done["inputMode"]!="KEYBOARD":
        fail("MERCHANT_SELL_END_HUD")
    event(s,"VERIFIED")
    return dict(processId=pid,source="resident-wgc",verifiedAt=s["at"],item=item,price=price,
                panel="HUD",bag="RESTORED" if preserve else "EMPTY",result="SUBMITTED")
