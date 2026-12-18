X = [1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503]
Y = [823, 893, 963, 1033, 1103]

def deadline():
    if task.elapsed_milliseconds() >= 60000:
        fail("LIST_DEADLINE")

def fresh(s,pid,t):
    deadline()
    if pid!=s["pid"] or not t.endswith("Z") or t[:-1]<=s["at"][:-1]:
        fail("LIST_STALE")
    s["at"]=t

def event(s,phase):
    deadline()
    stream.emit(type="action.poe2.merchant-list",payload=dict(s["plan"],phase=phase,capturedAt=s["at"]))

def pending(s,phase,start):
    event(s,phase)
    if task.elapsed_milliseconds()-start>1500:
        fail("LIST_EXPIRED_"+phase)

def pointer(s,x,y):
    return dict(expectedProcessId=s["pid"],x=x,y=y)

def park(s):
    action.call(id="poe2/inventory-move",inputs=pointer(s,2170,1170))
    task.sleep(milliseconds=240)

def grid(s):
    args=dict(expectedProcessId=s["pid"],layout="KEYBOARD",after=s["at"])
    g=action.call(id="poe2/inventory-grid",inputs=args)
    if g["source"]!="resident-wgc" or len(g["times"])!=6 or len(g["cells"])!=60 or "UNKNOWN" in g["cells"]:
        fail("LIST_BAG_UNCERTAIN")
    for t in g["times"]:
        fresh(s,g["processId"],t)
    return g["cells"]

def state(s,mode,expected):
    target=s["plan"]["target"]
    r=action.call(id="poe2/merchant-state",inputs=dict(mode=mode,height=s["h"],row=target["row"],column=target["column"]))
    fresh(s,r["processId"],r["capturedAt"])
    if r["source"]!="resident-wgc" or r["state"]!=expected:
        fail("LIST_"+mode+"_EXPECTED_"+expected+"_GOT_"+r["state"])

def lines(s,region):
    r=action.call(id="poe2/merchant-ocr",inputs=dict(region=region,expectedProcessId=s["pid"]))
    if r["region"]!=region or r["source"]!="PP-OCRv6/DirectML":
        fail("LIST_OCR_SOURCE")
    fresh(s,r["processId"],r["capturedAt"])
    stream.emit(type="action.poe2.merchant-ocr",payload=dict(region=region,capturedAt=s["at"],regions=r["regions"]))
    w,h=r["width"],r["height"]
    result=[]
    for b in r["regions"]:
        xs=[p["x"] for p in b["points"]]
        ys=[p["y"] for p in b["points"]]
        if min(xs)<0 or max(xs)>w or min(ys)<0 or max(ys)>h or min(xs)>=max(xs) or min(ys)>=max(ys):
            fail("LIST_OCR_BOUNDS")
        result.append(("".join(b["text"].split()),int((min(xs)+max(xs))/2),int((min(ys)+max(ys))/2),
                       b["recognitionConfidence"]>=0.85 and b["detectionConfidence"]>=0.65))
    return result

def exact(rows,words,x,y,dx,dy,code):
    hits=[b for b in rows if b[0] in words and abs(b[1]-x)<=dx and abs(b[2]-y)<=dy]
    if len(hits)!=1 or not hits[0][3]:
        fail("LIST_OCR_"+code)
    return hits[0]

def editor(s,expected):
    rows=lines(s,"EDITOR")
    dy=0 if s["h"]==2 else 24
    exact(rows,["設定物品價格"],234,69-dy,20,10,"EDITOR")
    exact(rows,[s["name"]],234,169-dy,25,12,"ITEM")
    exact(rows,["崇高石"],126,317+dy,18,10,"CURRENCY")
    exact(rows,["列出物品"],393,317+dy,20,10,"BUTTON")
    start=task.elapsed_milliseconds()
    state(s,"EDITOR",expected)
    return start

def asking(s):
    cx=23+70*(s["plan"]["target"]["column"]+1)+320
    right=cx>848
    x=cx-(796 if right else 320)
    amount=str(s["plan"]["price"]["amount"])
    for i in range(3):
        rows=lines(s,("TIP1" if right else "TIP0")+str(i))
        headings=[b for b in rows if b[0]=="詢求價格" and abs(b[1]-x)<76]
        if not headings:
            continue
        if len(headings)!=1 or not headings[0][3]:
            fail("LIST_ASK_AMBIGUOUS")
        _,mx,my,_=headings[0]
        if my>384 and i<2:
            continue
        exact(rows,["崇高石"],mx+38,my+46,16,9,"ASK_CURRENCY")
        # Region OCR stretches short lines. Never infer a digit from a
        # letter. A confident, contradictory numeric reading is a veto.
        for text,bx,by,strong in rows:
            if strong and abs(bx-mx+60)<=15 and abs(by-my-46)<=9:
                value=text.lower().replace("×","x")
                digits=value[:-1] if value.endswith("x") else value
                if digits.isdigit() and digits!=amount:
                    fail("LIST_OCR_ASK_AMOUNT_CONFLICT")
        args=dict(expectedProcessId=s["pid"],headingX=mx+(796 if right else 320),headingY=my+184+356*i)
        obs=action.call(id="poe2/merchant-amount",inputs=args)
        fresh(s,obs["processId"],obs["capturedAt"])
        if obs["source"]!="resident-wgc":
            fail("LIST_ASK_SOURCE")
        stream.emit(type="action.poe2.merchant-amount",payload=dict(obs,headingX=args["headingX"],headingY=args["headingY"]))
        if obs["reason"]!="MATCH" or obs["state"]!=("ONE" if amount=="1" else "TWO"):
            fail("LIST_ASK_AMOUNT_"+obs["state"]+"_"+obs["reason"])
        return
    fail("LIST_ASK_MISSING")

def verify(s,source,bag):
    event(s,"VERIFY")
    park(s)
    if grid(s)!=bag:
        fail("LIST_BAG_POST")
    state(s,"SHOP","OCCUPIED")
    t=s["plan"]["target"]
    origin=pointer(s,58+70*(t["column"]-1),250+70*(t["row"]-1))
    action.call(id="poe2/merchant-move",inputs=origin)
    task.sleep(milliseconds=300)
    post=action.call(id="poe2/merchant-copy",inputs=dict(origin,modifier=s["plan"]["modifier"]))
    if post["status"]!="FRESH" or post["fields"]!=source["fields"]:
        fail("LIST_TARGET_IDENTITY")
    sections=source["sections"]
    tail=post["sections"][len(sections):]
    if ((not tail and post["fingerprint"]!=source["fingerprint"]) or
        post["sections"][:len(sections)]!=sections or
        (tail and (len(tail)!=1 or len(tail[0])!=1 or not tail[0][0].startswith(("Note: ","備註: "))))):
        fail("LIST_TARGET_CONTENT")
    asking(s)

def confirm(s,source,after,result):
    plan,h=s["plan"],s["h"]
    digit="ONE" if plan["price"]["amount"]==1 else "TWO"
    start=editor(s,"FOCUSED")
    pending(s,"DIGIT_PENDING",start)
    action.call(id="poe2/merchant-digit",inputs=dict(key=digit))
    task.sleep(milliseconds=220)
    start=editor(s,digit)
    pending(s,"CONFIRM_PENDING",start)
    action.call(id="poe2/merchant-click",inputs=pointer(s,1118,653 if h==2 else 677))
    task.sleep(milliseconds=500)
    verify(s,source,after)
    event(s,"LISTED")
    return dict(result,result="LISTED",verifiedAt=s["at"])

def main(ctx):
    a=ctx.inputs
    plan={k:a[k] for k in ["item","target","price","modifier","auditInvocationId"]}
    item,t=plan["item"],plan["target"]
    row,col,h=item["inventoryRow"]-1,item["inventoryColumn"]-1,item["height"]
    if row+h>5 or col+2>12 or t["row"]+h>13:
        fail("LIST_BOUNDS")
    apply=a["mode"]=="APPLY"
    if apply and a["confirmation"]!="LIST_ONE_FOR_EXALTED":
        fail("LIST_APPROVAL")
    s=dict(plan=plan,pid=a["expectedProcessId"],h=h,at=a.get("reviewedAt",""))
    result=dict(plan,mode=a["mode"],processId=s["pid"],source="resident-wgc")
    if a["mode"]=="CONFIRM_EDITOR":
        source=a["sourceItem"]
        if (a["confirmation"]!="CONFIRM_OPEN_EDITOR" or source["fingerprint"]!=item["fingerprint"] or
            source["fields"][1]!="稀有" or len(source["sections"][0])!=1):
            fail("LIST_EDITOR_BINDING")
        for y in range(h):
            for x in range(2):
                if a["bagAfter"][(row+y)*12+col+x]!="EMPTY":
                    fail("LIST_EDITOR_BAG")
        s["name"]="".join((source["fields"][2]+source["sections"][0][0]).split())
        return confirm(s,source,a["bagAfter"],result)
    state(s,"SHOP","EMPTY")
    event(s,"CHECK")
    park(s)
    before=grid(s)
    after=list(before)
    for y in range(h):
        for x in range(2):
            i=(row+y)*12+col+x
            if before[i]!="OCCUPIED":
                fail("LIST_SOURCE_EMPTY")
            after[i]="EMPTY"
    state(s,"SHOP","EMPTY")
    pos=pointer(s,X[col],Y[row])
    action.on_failure(id="poe2/inventory-move",inputs=pointer(s,2170,1170))
    start=task.elapsed_milliseconds()
    action.call(id="poe2/inventory-move",inputs=pos)
    task.sleep(milliseconds=200)
    box=action.call(id="poe2/stash-footprint",inputs=dict(layout="BACKPACK",row=row+1,column=col+1,checkOrigin=True))
    fresh(s,box["processId"],box["capturedAt"])
    if (box["width"],box["height"])!=(2,h):
        fail("LIST_SHAPE")
    source=action.call(id="poe2/gear-copy",inputs=dict(pos,modifier=a["modifier"]))
    if source["status"]!="FRESH" or source["fingerprint"]!=item["fingerprint"]:
        fail("LIST_SOURCE_CHANGED")
    if source["fields"][1]!="稀有" or len(source["sections"][0])!=1:
        fail("LIST_UNSUPPORTED_ITEM")
    s["name"]="".join((source["fields"][2]+source["sections"][0][0]).split())
    action.clear_on_failure()
    if not apply:
        park(s)
        if grid(s)!=before:
            fail("LIST_PREVIEW_CHANGED")
        state(s,"SHOP","EMPTY")
        event(s,"PLANNED")
        return dict(result,result="PLANNED",verifiedAt=s["at"])

    state(s,"SHOP","EMPTY")
    pending(s,"PICK_PENDING",start)
    action.call(id="poe2/return-item-click",inputs=pointer(s,(X[col]*3+2)//4,(Y[row]*3+2)//4))
    # A held 2x3 icon overlaps the bottom bag row at the usual footer.
    action.call(id="poe2/merchant-move",inputs=pointer(s,1280,720))
    task.sleep(milliseconds=240)
    if grid(s)!=after:
        fail("LIST_PICK_DELTA")
    start=task.elapsed_milliseconds()
    state(s,"SHOP","EMPTY")
    x,y=23+70*t["column"],215+70*(t["row"]-1)+35*h
    pending(s,"PLACE_PENDING",start)
    action.call(id="poe2/merchant-click",inputs=pointer(s,(x*3+2)//4,(y*3+2)//4))
    task.sleep(milliseconds=400)
    return confirm(s,source,after,result)
