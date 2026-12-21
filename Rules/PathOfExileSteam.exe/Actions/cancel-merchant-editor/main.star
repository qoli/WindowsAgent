def fresh(s,r,source):
    t=r["capturedAt"]
    if r["processId"]!=s["pid"] or r["source"]!=source or t[:-1]<=s["at"][:-1]:
        fail("CANCEL_EDITOR_EVIDENCE")
    s["at"]=t

def editor(s,region,expanded=False):
    r=action.call(id="poe2/merchant-ocr",inputs=dict(region=region,expectedProcessId=s["pid"]))
    fresh(s,r,"PP-OCRv6/DirectML")
    if r["region"]!=region or (r["width"],r["height"])!=(468,372):
        fail("CANCEL_EDITOR_REGION")
    prompt,button,currency=[],[],[]
    for b in r["regions"]:
        xs=[p["x"] for p in b["points"]]
        ys=[p["y"] for p in b["points"]]
        if min(xs)<0 or max(xs)>468 or min(ys)<0 or max(ys)>372 or min(xs)>=max(xs) or min(ys)>=max(ys):
            fail("CANCEL_EDITOR_BOUNDS")
        x,y=int((min(xs)+max(xs))/2),int((min(ys)+max(ys))/2)
        text=b["text"].strip()
        good=b["recognitionConfidence"]>=0.85 and b["detectionConfidence"]>=0.65
        if "必須先選擇" in text and "買斷價" in text:
            prompt.append(good and abs(x-234)<=40 and y<=134)
        if text=="列出物品":
            button.append((good and abs(x-393)<=20 and 263<=y and y<=356,y))
        if text in ["崇高石","混沌石","神聖石"]:
            currency.append((good and abs(x-126)<=26,y,text))
    if expanded:
        if prompt!=[True] or len(button)!=1 or not button[0][0]:
            fail("CANCEL_EDITOR_CONTEXT")
        return button[0][1]
    if (prompt!=[True] or len(button)!=1 or len(currency)!=1 or not button[0][0] or
        not currency[0][0] or abs(button[0][1]-currency[0][1])>12):
        fail("CANCEL_EDITOR_UNVERIFIED")
    return button[0][1],currency[0][2]

def event(s,phase):
    stream.emit(type="action.poe2.cancel-merchant-editor",payload=dict(phase=phase,capturedAt=s["at"],elapsedMs=task.elapsed_milliseconds()))

def menu(s,y):
    start=task.elapsed_milliseconds()
    if abs(editor(s,"EDITOR",True)+336-y)>6:
        fail("CANCEL_EDITOR_ROW")
    if task.elapsed_milliseconds()-start>5000:
        fail("CANCEL_EDITOR_EXPIRED")
    s["menuStart"]=task.elapsed_milliseconds()
    r=action.call(id="poe2/merchant-ocr",inputs=dict(region="MENU",expectedProcessId=s["pid"]))
    fresh(s,r,"PP-OCRv6/DirectML")
    if r["region"]!="MENU" or (r["nativeX"],r["nativeY"])!=(1056,560):
        fail("CANCEL_MENU_REGION")
    rows=[]
    for b in r["regions"]:
        xs=[p["x"] for p in b["points"]]
        ys=[p["y"] for p in b["points"]]
        x,dy=int((min(xs)+max(xs))/2),int((min(ys)+max(ys))/2)+420-y
        text=b["text"].strip()
        if (text in ["崇高石","高階崇高石","完美崇高石","神聖石","混沌石","高階混沌石","完美混沌石"] and
            24<=x and x<=108 and 20<=dy and dy<=220 and abs((dy+15)%30-15)<=7 and
            b["recognitionConfidence"]>=0.85 and b["detectionConfidence"]>=0.65):
            rows.append(((dy+15)//30,text))
    if len({i:True for i,label in rows})<2 or len({label:True for i,label in rows})<2:
        fail("CANCEL_MENU_UNVERIFIED")
    return sorted(rows)

def collapse(s,h):
    if h>3:
        fail("CANCEL_MENU_HEIGHT")
    y=[647,653,677][h-1]
    before=menu(s,y)
    task.sleep(milliseconds=150)
    if menu(s,y)!=before:
        fail("CANCEL_MENU_CHANGED")
    if task.elapsed_milliseconds()-s["menuStart"]>5000:
        fail("CANCEL_MENU_EXPIRED")
    event(s,"MENU_CLOSE_PENDING")
    click=action.call(id="poe2/merchant-click",inputs=dict(expectedProcessId=s["pid"],x=1026,y=y))
    if (click["screenWidth"],click["screenHeight"],click["x"],click["y"])!=(2560,1440,1026,y):
        fail("CANCEL_MENU_RECEIPT")
    task.sleep(milliseconds=350)

def main(ctx):
    s=dict(pid=ctx.inputs["expectedProcessId"],at="")
    region="EDITOR_TALL" if ctx.inputs["height"]==4 else "EDITOR"
    if ctx.inputs.get("menuOpen",False):
        collapse(s,ctx.inputs["height"])
    y,label=editor(s,region)
    task.sleep(milliseconds=150)
    start=task.elapsed_milliseconds()
    other,currency=editor(s,region)
    if abs(other-y)>5 or label!=currency:
        fail("CANCEL_EDITOR_CHANGED")
    if task.elapsed_milliseconds()-start>5000:
        fail("CANCEL_EDITOR_EXPIRED")
    event(s,"CANCEL_PENDING")
    action.call(id="poe2/snapshot-key",inputs=dict(key="ESCAPE"))
    for delay in [600,250]:
        task.sleep(milliseconds=delay)
        r=action.call(id="poe2/merchant-state",inputs=dict(mode="PAGE"))
        fresh(s,r,"resident-wgc")
        if r["state"]!="SHOP":
            fail("CANCEL_EDITOR_NO_SHOP")
    event(s,"VERIFIED")
    return r
