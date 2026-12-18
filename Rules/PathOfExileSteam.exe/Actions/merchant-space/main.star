def main(ctx):
    pid,h=ctx.inputs["expectedProcessId"],ctx.inputs["height"]
    w=1 if h==1 else 2
    runs=[0]*12
    stamp=""
    for row in range(1,13):
        r=action.call(id="poe2/merchant-state",inputs=dict(mode="ROW",row=row))
        if r["processId"]!=pid or r["source"]!="resident-wgc" or r["state"]!="SHOP" or r["capturedAt"][:-1]<=stamp[:-1]:
            fail("MERCHANT_SPACE_FRAME")
        stamp=r["capturedAt"]
        stream.emit(type="action.poe2.merchant-space",payload=dict(phase="ROW",row=row,capturedAt=stamp))
        runs=[runs[i]+1 if c=="EMPTY" else 0 for i,c in enumerate(r["cells"])]
        for col in range(13-w):
            if min(runs[col:col+w])<h:
                continue
            target=dict(tab="6",row=row-h+1,column=col+1)
            last=action.call(id="poe2/merchant-state",inputs=dict(mode="SHOP",row=target["row"],column=target["column"],height=h))
            if last["processId"]!=pid or last["source"]!="resident-wgc" or last["state"]!="EMPTY" or last["capturedAt"][:-1]<=stamp[:-1]:
                fail("MERCHANT_SPACE_CHANGED")
            stream.emit(type="action.poe2.merchant-space",payload=dict(phase="AVAILABLE",row=target["row"],column=col+1,capturedAt=last["capturedAt"]))
            return dict(target=target,height=h,processId=pid,source="resident-wgc",verifiedAt=last["capturedAt"])
    fail("MERCHANT_SPACE_FULL_OR_UNKNOWN")
