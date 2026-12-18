def deadline():
    if task.elapsed_milliseconds() >= 60000:
        fail("LIST_DEADLINE")

def fresh(s,pid,t):
    deadline()
    if pid!=s["pid"] or not t.endswith("Z") or t[:-1]<=s["at"][:-1]:
        fail("LIST_STALE")
    s["at"]=t

def pointer(s,x,y):
    return dict(expectedProcessId=s["pid"],x=x,y=y)

def park(s):
    action.call(id="poe2/inventory-move",inputs=pointer(s,2170,1170))
    task.sleep(milliseconds=240)

def measure(s,mode):
    target=s["plan"]["target"]
    r=action.call(id="poe2/merchant-state",inputs=dict(mode=mode,height=s["h"],row=target["row"],column=target["column"]))
    fresh(s,r["processId"],r["capturedAt"])
    if r["source"]!="resident-wgc":
        fail("LIST_STATE_SOURCE")
    return r["state"]

def state(s,mode,expected):
    actual=measure(s,mode)
    if actual!=expected:
        fail("LIST_"+mode+"_EXPECTED_"+expected+"_GOT_"+actual)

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

def asking(s):
    t=s["plan"]["target"]
    center=23+70*t["column"]
    top=215+70*(t["row"]-1)
    tiles=[]
    if center>=320 and top>=300:
        prefix,x=("TIP2",128) if center<=600 else ("TIP0",320)
        for i in range(2):
            y=184+356*i
            if y<=top-60 and y+384>=top-230:
                tiles.append((prefix+str(i),x,y,center,True))
    side=center+390
    prefix,x=("TIP1",796) if side>848 else ("TIP0",320)
    for i in range(3):
        tiles.append((prefix+str(i),x,184+356*i,side,False))
    seen={}
    for region,x,y,cx,above in tiles:
        if region not in seen:
            seen[region]=lines(s,region)
        rows=seen[region]
        headings=[b for b in rows if b[0]=="詢求價格" and abs(b[1]+x-cx)<(25 if above else 76)
                  and (not above or (60<=top-y-b[2] and top-y-b[2]<=230))]
        if not headings:
            continue
        if len(headings)!=1 or not headings[0][3]:
            fail("LIST_ASK_AMBIGUOUS")
        _,mx,my,_=headings[0]
        if my>384:
            continue
        exact(rows,["崇高石"],mx+38,my+46,16,9,"ASK_CURRENCY")
        args=dict(expectedProcessId=s["pid"],headingX=mx+x,headingY=my+y)
        obs=action.call(id="poe2/merchant-amount",inputs=args)
        fresh(s,obs["processId"],obs["capturedAt"])
        if obs["source"]!="resident-wgc":
            fail("LIST_ASK_SOURCE")
        stream.emit(type="action.poe2.merchant-amount",payload=dict(obs,headingX=args["headingX"],headingY=args["headingY"]))
        if obs["reason"]!="MATCH" or obs["state"] not in ["ONE","TWO"]:
            fail("LIST_ASK_AMOUNT_"+obs["state"]+"_"+obs["reason"])
        amount=1 if obs["state"]=="ONE" else 2
        for text,bx,by,strong in rows:
            if strong and abs(bx-mx+60)<=15 and abs(by-my-46)<=9:
                value=text.lower().replace("×","x")
                digits=value[:-1] if value.endswith("x") else value
                if digits.isdigit() and digits!=str(amount):
                    fail("LIST_OCR_ASK_AMOUNT_"+obs["state"]+"_CONFLICT")
        return dict(currency="exalted",amount=amount)
    fail("LIST_ASK_MISSING")

def check_content(post,source):
    if post["status"]!="FRESH" or post["fields"]!=source["fields"]:
        fail("LIST_TARGET_IDENTITY")
    sections=source["sections"]
    tail=post["sections"][len(sections):]
    if ((not tail and post["fingerprint"]!=source["fingerprint"]) or
        post["sections"][:len(sections)]!=sections or
        (tail and (len(tail)!=1 or len(tail[0])!=1 or not tail[0][0].startswith(("Note: ","備註: "))))):
        fail("LIST_TARGET_CONTENT")

def main(ctx):
    a=ctx.inputs
    if a["target"]["row"]+a["height"]>13:
        fail("LIST_BOUNDS")
    s=dict(pid=a["expectedProcessId"],plan=a,h=a["height"],at=a.get("reviewedAt",""))
    park(s)
    state(s,"SHOP","OCCUPIED")
    t=s["plan"]["target"]
    origin=pointer(s,58+70*(t["column"]-1),250+70*(t["row"]-1))
    action.call(id="poe2/merchant-move",inputs=origin)
    task.sleep(milliseconds=300)
    post=action.call(id="poe2/merchant-copy",inputs=dict(origin,modifier=s["plan"]["modifier"]))
    if post["status"]!="FRESH":
        fail("LIST_TARGET_IDENTITY")
    if "sourceItem" in a:
        check_content(post,a["sourceItem"])
    price=asking(s)
    park(s)
    state(s,"SHOP","OCCUPIED")
    return dict(result="OBSERVED",target=t,height=s["h"],processId=s["pid"],source="resident-wgc",
                verifiedAt=s["at"],price=price,fields=post["fields"],fingerprint=post["fingerprint"])
