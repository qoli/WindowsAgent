X = [1731,1801,1871,1942,2012,2082,2152,2222,2293,2363,2433,2503]
Y = [823,893,963,1033,1103]

def fresh(s,r,t):
    if r["processId"]!=s["pid"] or not t.endswith("Z") or t[:-1]<=s["at"][:-1]:
        fail("QUICK_STALE")
    s["at"]=t

def page(s):
    r=action.call(id="poe2/merchant-state",inputs=dict(mode="PAGE"))
    fresh(s,r,r["capturedAt"])
    if r["source"]!="resident-wgc" or r["state"]!="SHOP":
        fail("QUICK_PAGE")

def main(ctx):
    a=ctx.inputs
    pid,item,modifier=a["expectedProcessId"],a["item"],a["modifier"]
    row,col=item["inventoryRow"],item["inventoryColumn"]
    if a["confirmation"]!="QUICK_PLACE_ONCE" or row+item["height"]>6 or col+item["width"]>13:
        fail("QUICK_PLAN")
    s=dict(pid=pid,at="")
    page(s)
    audit=action.call(id="poe2/backpack-audit",inputs=dict(expectedProcessId=pid,modifier=modifier))
    fresh(s,audit,audit["verifiedAt"])
    if (audit["source"]!="resident-wgc" or audit["modifier"]!=modifier or audit["result"]!="COMPLETE" or
        not audit["soleItem"] or audit["unresolved"] or len(audit["items"])!=1 or
        any([audit["items"][0][k]!=v for k,v in item.items()])):
        fail("QUICK_SOURCE")
    page(s)
    point=dict(expectedProcessId=pid,x=X[col-1],y=Y[row-1])
    action.call(id="poe2/inventory-move",inputs=point)
    task.sleep(milliseconds=160)
    start=task.elapsed_milliseconds()
    box=action.call(id="poe2/stash-footprint",inputs=dict(layout="BACKPACK",row=row,column=col,checkOrigin=True))
    fresh(s,box,box["capturedAt"])
    if (box["width"],box["height"])!=(item["width"],item["height"]):
        fail("QUICK_SHAPE")
    inputs=dict(point,modifier=modifier)
    copy=action.call(id="poe2/gear-copy",inputs=inputs)
    if copy["status"]!="FRESH" or copy["fingerprint"]!=item["fingerprint"]:
        fail("QUICK_IDENTITY")
    stream.emit(type="action.poe2.merchant-quick-place",payload=dict(phase="QUICK_CLICK_PENDING",item=item,processId=pid))
    if task.elapsed_milliseconds()-start>1500:
        fail("QUICK_EXPIRED")
    result=action.call(id="poe2/merchant-quick-click",inputs=inputs)
    if (not result["released"] or not result["ctrlVerified"] or result["modifier"]!=modifier or
        (result["screenX"],result["screenY"])!=(point["x"],point["y"])):
        fail("QUICK_RECEIPT")
    stream.emit(type="action.poe2.merchant-quick-place",payload=dict(phase="INPUT_RELEASED",item=item,processId=pid))
    return dict(result="INPUT_RELEASED",placement="UNVERIFIED",item=item,processId=pid,modifier=modifier)
