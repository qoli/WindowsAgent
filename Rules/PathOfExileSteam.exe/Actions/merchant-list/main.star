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
        result.append((b["text"].strip(),int((min(xs)+max(xs))/2),int((min(ys)+max(ys))/2),
                       b["recognitionConfidence"]>=0.85 and b["detectionConfidence"]>=0.65))
    return result

def exact(rows,words,x,y,dx,dy,code):
    hits=[b for b in rows if b[0] in words and abs(b[1]-x)<=dx and abs(b[2]-y)<=dy]
    if len(hits)!=1 or not hits[0][3]:
        fail("LIST_OCR_"+code)
    return hits[0]

LABELS={"exalted":"崇高石","chaos":"混沌石","divine":"神聖石"}
KEYS=["ZERO","ONE","TWO","THREE","FOUR","FIVE","SIX","SEVEN","EIGHT","NINE"]

def editor(s,expected):
    rows=lines(s,"EDITOR")
    dy=[-6,0,24][s["h"]-1]
    labels=[b for b in rows if abs(b[1]-126)<=26 and abs(b[2]-317-dy)<=12]
    if len(labels)!=1 or labels[0][0] not in LABELS.values() or not labels[0][3]:
        fail("LIST_OCR_CURRENCY")
    label=labels[0][0]
    if "label" in s and s["label"]!=label:
        fail("LIST_OCR_CURRENCY")
    if s["legacy"] and label!="崇高石":
        fail("LIST_OCR_CURRENCY")
    s["label"]=label
    if expected!="FOCUSED" and expected not in ["1","2","3"]:
        numbers=[b for b in rows if 6<=b[1] and b[1]<=54 and abs(b[2]-317-dy)<=12]
        if len(numbers)!=1 or numbers[0][0]!=expected or not numbers[0][3]:
            fail("LIST_OCR_NUMBER")
    exact(rows,["列出物品"],393,317+dy,20,10,"BUTTON")
    # The dimmed inventory has a distinct empty-cell signature.
    bag=action.call(id="poe2/merchant-state",inputs=dict(mode="EDITOR_BAG"))
    fresh(s,bag["processId"],bag["capturedAt"])
    if bag["source"]!="resident-wgc" or bag["state"]!="EMPTY":
        fail("LIST_EDITOR_BAG")
    start=task.elapsed_milliseconds()
    if expected!="FOCUSED":
        if expected in ["1","2","3"]:
            state(s,"EDITOR",KEYS[int(expected)])
        else:
            state(s,"NUMBER","LEN"+str(len(expected)))
        return start
    for i in range(5):
        actual=measure(s,"EDITOR")
        if actual=="CARET" or (i==0 and actual=="FOCUSED"):
            return start
        if actual!="BLANK":
            fail("LIST_EDITOR_EXPECTED_FOCUSED_GOT_"+actual)
        if i==4 or task.elapsed_milliseconds()-start>=1250:
            fail("LIST_EDITOR_CARET_TIMEOUT")
        task.sleep(milliseconds=160)
    fail("LIST_EDITOR_CARET_TIMEOUT")

def verify(s,source,bag):
    event(s,"VERIFY")
    park(s)
    if grid(s)!=bag:
        fail("LIST_BAG_POST")
    plan=s["plan"]
    args=dict(expectedProcessId=s["pid"],target=plan["target"],height=s["h"],modifier=plan["modifier"],
              sourceItem={k:source[k] for k in ["fields","sections","fingerprint"]},reviewedAt=s["at"])
    review=action.call(id="poe2/merchant-review",inputs=args)
    fresh(s,review["processId"],review["verifiedAt"])
    if (review["result"]!="OBSERVED" or review["source"]!="resident-wgc" or review["target"]!=plan["target"] or
        review["height"]!=s["h"] or review["price"]!=plan["price"]):
        fail("LIST_REVIEW_MISMATCH")

def option(s,label):
    rows=lines(s,"MENU")
    # Require distinct aligned currency rows outside the closed selector.
    y=[647,653,677][s["h"]-1]
    candidates=[b for b in rows if b[0] in LABELS.values() and 24<=b[1] and b[1]<=108 and
                5<=b[2] and b[2]<=855 and abs(b[2]+150-y)>19]
    hits=[b for b in rows if b[0]==label]
    if len(hits)!=1 or hits[0] not in candidates or not hits[0][3]:
        fail("LIST_MENU_OPTION")
    hit=hits[0]
    if not any([b[3] and b[0]!=label and abs(b[1]-hit[1])<=12 and abs(b[2]-hit[2])>=20 for b in candidates]):
        fail("LIST_MENU_CONTEXT")
    return (792+hit[1],150+hit[2])

def currency(s,start,amount):
    label=LABELS[s["plan"]["price"]["currency"]]
    if label==s["label"]:
        return start
    pending(s,"MENU_PENDING",start)
    action.call(id="poe2/merchant-click",inputs=pointer(s,1026,[647,653,677][s["h"]-1]))
    task.sleep(milliseconds=300)
    point=option(s,label)
    start=task.elapsed_milliseconds()
    if option(s,label)!=point:
        fail("LIST_MENU_CHANGED")
    bag=action.call(id="poe2/merchant-state",inputs=dict(mode="EDITOR_BAG"))
    fresh(s,bag["processId"],bag["capturedAt"])
    if bag["source"]!="resident-wgc" or bag["state"]!="EMPTY":
        fail("LIST_MENU_BAG")
    pending(s,"CURRENCY_PENDING",start)
    action.call(id="poe2/merchant-click",inputs=pointer(s,point[0],point[1]))
    task.sleep(milliseconds=300)
    s["label"]=label
    return editor(s,amount)

def confirm(s,source,after,result):
    plan,h=s["plan"],s["h"]
    amount=str(int(plan["price"]["amount"]))
    start=editor(s,"FOCUSED")
    for i in range(len(amount)):
        pending(s,"DIGIT_PENDING",start)
        action.call(id="poe2/merchant-digit",inputs=dict(key=KEYS[int(amount[i])]))
        task.sleep(milliseconds=220)
        start=editor(s,amount[:i+1])
    start=currency(s,start,amount)
    pending(s,"CONFIRM_PENDING",start)
    action.call(id="poe2/merchant-click",inputs=pointer(s,1118,[647,653,677][h-1]))
    task.sleep(milliseconds=500)
    verify(s,source,after)
    event(s,"LISTED")
    return dict(result,result="LISTED",verifiedAt=s["at"])

def supported(source,h):
    groups=source["sections"]
    if (len(groups)>=16 or len([line for group in groups for line in group])>=48 or
        any([line.startswith(("Note:","備註:")) for group in groups for line in group])):
        return False
    return (source["fields"][1]=="稀有" and len(source["sections"][0])==1 and
            (h>1 or source["fields"][0] in ["戒指","項鍊","珠寶"]))

def main(ctx):
    a=ctx.inputs
    ref="inlineAuditAt" if "inlineAuditAt" in a else "auditInvocationId"
    plan={k:a[k] for k in ["item","target","price","modifier",ref]}
    item,t=plan["item"],plan["target"]
    row,col,h=item["inventoryRow"]-1,item["inventoryColumn"]-1,item["height"]
    w=item["width"]
    if (w,h) not in [(1,1),(2,2),(2,3)] or row+h>5 or col+w>12 or t["row"]+h>13 or t["column"]+w>13:
        fail("LIST_BOUNDS")
    apply=a["mode"]=="APPLY"
    if apply and a["confirmation"]!="LIST_ONE_AT_PRICE" and not (
        a["confirmation"]=="LIST_ONE_FOR_EXALTED" and plan["price"]["currency"]=="exalted"):
        fail("LIST_APPROVAL")
    s=dict(plan=plan,legacy=a.get("confirmation")=="LIST_ONE_FOR_EXALTED",pid=a["expectedProcessId"],h=h,at=a.get("reviewedAt",a.get("inlineAuditAt","")))
    result=dict(plan,mode=a["mode"],processId=s["pid"],source="resident-wgc")
    if a["mode"]=="CONFIRM_EDITOR":
        source=a["sourceItem"]
        if (a["confirmation"]!="CONFIRM_OPEN_EDITOR" or source["fingerprint"]!=item["fingerprint"] or
            not supported(source,h)):
            fail("LIST_EDITOR_BINDING")
        if a["bagAfter"]!=["EMPTY"]*60:
            fail("LIST_EDITOR_BAG")
        return confirm(s,source,a["bagAfter"],result)
    state(s,"SHOP","EMPTY")
    event(s,"CHECK")
    park(s)
    before=grid(s)
    after=list(before)
    for y in range(h):
        for x in range(w):
            i=(row+y)*12+col+x
            if before[i]!="OCCUPIED":
                fail("LIST_SOURCE_EMPTY")
            after[i]="EMPTY"
    if after!=["EMPTY"]*60:
        fail("LIST_BAG_NOT_SINGLE")
    state(s,"SHOP","EMPTY")
    pos=pointer(s,X[col],Y[row])
    action.on_failure(id="poe2/inventory-move",inputs=pointer(s,2170,1170))
    start=task.elapsed_milliseconds()
    action.call(id="poe2/inventory-move",inputs=pos)
    task.sleep(milliseconds=200)
    box=action.call(id="poe2/stash-footprint",inputs=dict(layout="BACKPACK",row=row+1,column=col+1,checkOrigin=True))
    fresh(s,box["processId"],box["capturedAt"])
    if (box["width"],box["height"])!=(w,h):
        fail("LIST_SHAPE")
    source=action.call(id="poe2/gear-copy",inputs=dict(pos,modifier=a["modifier"]))
    if source["status"]!="FRESH" or source["fingerprint"]!=item["fingerprint"]:
        fail("LIST_SOURCE_CHANGED")
    if not supported(source,h):
        fail("LIST_UNSUPPORTED_ITEM")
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
    x,y=23+70*(t["column"]-1)+35*w,215+70*(t["row"]-1)+35*h
    pending(s,"PLACE_PENDING",start)
    action.call(id="poe2/merchant-click",inputs=pointer(s,(x*3+2)//4,(y*3+2)//4))
    task.sleep(milliseconds=400)
    return confirm(s,source,after,result)
