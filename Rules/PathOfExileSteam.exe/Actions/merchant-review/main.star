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

def digits(s):
    return len(s)>0 and all([c in "0123456789" for c in s.elems()])

def whole(s):
    return digits(s) and s[0]!="0"

def exact_amount(s):
    # Keep JSON safe integers compatible. Never parse a decimal as float.
    if whole(s):
        return int(s) if int(s)<=9007199254740991 else s
    ratio=s.split("/")
    if len(ratio)==2 and whole(ratio[0]) and whole(ratio[1]):
        return s
    decimal=s.split(".")
    if (len(decimal)==2 and (decimal[0]=="0" or whole(decimal[0])) and digits(decimal[1])
        and (decimal[0]!="0" or decimal[1].strip("0")!="")):
        return s
    fail("LIST_NOTE_INVALID")

def asking(post,source):
    sections=post["sections"]
    if source!=None:
        if post["fields"]!=source["fields"]:
            fail("LIST_TARGET_IDENTITY")
        if sections[:-1]!=source["sections"] or post["fingerprint"]==source["fingerprint"]:
            fail("LIST_TARGET_CONTENT")
    if len(sections)<3 or len(sections[-1])!=1:
        fail("LIST_NOTE_MISSING")
    if any([line.startswith(("Note:","備註:")) for group in sections[:-1] for line in group]):
        fail("LIST_NOTE_DUPLICATE")
    parts=sections[-1][0].split(" ")
    if (len(parts)!=4 or parts[0] not in ["備註:","Note:"] or parts[1] not in ["~b/o","~price"] or
        (source!=None and parts[1]!="~b/o")):
        fail("LIST_NOTE_INVALID")
    token=parts[3]
    allowed="abcdefghijklmnopqrstuvwxyz0123456789"
    if (not token or token[0] not in allowed or token[-1] not in allowed or
        any([c not in allowed+"-_" for c in token.elems()])):
        fail("LIST_NOTE_INVALID")
    return dict(currency=token,amount=exact_amount(parts[2]))

def main(ctx):
    a=ctx.inputs
    if a["target"]["row"]+a["height"]>13 or (a["height"]>1 and a["target"]["column"]>11):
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
    price=asking(post,a.get("sourceItem"))
    note=post["sections"][-1][0]
    stream.emit(type="action.poe2.merchant-note",payload=dict(price=price,note=note,sourceChecked="sourceItem" in a))
    park(s)
    state(s,"SHOP","OCCUPIED")
    return dict(result="OBSERVED",target=t,height=s["h"],processId=s["pid"],source="resident-wgc",
                verifiedAt=s["at"],price=price,note=note,fields=post["fields"],fingerprint=post["fingerprint"])
