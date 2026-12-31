X = [1731,1801,1871,1942,2012,2082,2152,2222,2293,2363,2433,2503]
Y = [823,893,963,1033,1103]

def check(ok, reason):
    if not ok:
        fail("ORGANIZE_"+reason)

def event(s, phase, tab=0, r=0, c=0):
    stream.emit(type="action.poe2.stash-organize",payload=dict(phase=phase,sent=s["sent"],tab=tab,row=r,column=c))

def panel(s, p=None, settling=False):
    if p == None:
        p = action.call(id="poe2/snapshot-panel", inputs={})
    check(p["processId"]==s["pid"] and p["panel"]=="STASH" and not p.get("stashKind") and
          p["inputMode"]=="KEYBOARD" and p["tabCount"]==s["count"] and
          p["selected"]>0 and p["selected"]<=s["count"] and (settling or p["layout"]!="UNSUPPORTED"),"PANEL")
    check(p["capturedAt"].endswith("Z") and p["capturedAt"][:-1]>s["at"][:-1],"STALE")
    s.update(at=p["capturedAt"],current=p["selected"],layout=p["layout"])

def settle_affinity(s, predicted):
    # Auto-navigation may lag several releases. The prediction only permits
    # an earlier exit. Bind selection to the newest observed page.
    previous=None
    streak=0
    for delay in [160,180,220,260,300,340]:
        task.sleep(milliseconds=delay)
        panel(s,settling=True)
        event(s,"SETTLING",s["current"])
        current=(s["current"],s["layout"])
        streak=streak+1 if current==previous else 1
        previous=current
        if s["layout"]!="UNSUPPORTED" and streak>=2:
            if s["current"]==predicted or (delay>=260 and streak>=3):
                return
    fail("ORGANIZE_TAB_UNSTABLE last=%d layout=%s"%(s["current"],s["layout"]))

def select(s, page):
    tab=page["tab"]
    if s["current"]!=tab:
        check(s["apply"],"PLAN_NEEDS_HISTORY")
        event(s,"SELECT",tab)
        p=action.call(id="poe2/select-stash-tab",inputs=dict(expectedProcessId=s["pid"],
            tabCount=s["count"],expectedTab=s["current"],tabIndex=tab,after=s["at"]))
        panel(s,p)
    check(s["current"]==tab and s["layout"]==page["layout"],"DESTINATION")

def rect(it, rows, cols):
    r,c,w,h=it["row"]-1,it["column"]-1,it["width"],it["height"]
    check(min(r,c)>=0 and w in [1,2] and h in [1,2,3,4] and r+h<=rows and c+w<=cols,"GEOMETRY")
    return [(r+y)*cols+c+x for y in range(h) for x in range(w)]

def content(s, page=None):
    args=dict(expectedProcessId=s["pid"],details=True,surface="BACKPACK")
    if page:
        args.update(surface="STASH",layout=page["layout"])
    v=action.call(id="poe2/stash-page-read",inputs=dict(args,mode="MEMORY_THEN_GRID" if s["apply"] else "MEMORY_ONLY"))
    check(v["processId"]==s["pid"] and v.get("surface")==args["surface"],"BINDING")
    if v["source"]=="process-memory":
        check(v["status"]=="PARTIAL_ITEMS" and v.get("items"),"ITEMS")
        return v["items"]
    check(v["source"]=="resident-wgc" and v["status"]=="OCCUPANCY_ONLY","SOURCE")
    if page:
        check(v["tabIndex"]==page["tab"] and v["tabCount"]==s["count"] and v["layout"]==page["layout"],"PAGE")
        return v["states"]
    check(v["layout"]=="BACKPACK" and v["states"]=="E"*60,"BAG_UNKNOWN")
    return []

def bag(s):
    items={}
    used={}
    for it in content(s):
        check(it.get("metadataKey") and it.get("stackCount",1)>0,"IDENTITY")
        for cell in rect(it,5,12):
            check(cell not in used,"OVERLAP")
            used[cell]=True
        items[(it["row"],it["column"])]=it
    return items

def mask(s,page,n):
    raw=page["mask"]
    if not raw:
        check(s["apply"],"PLAN_NEEDS_HISTORY")
        select(s,page)
        values=content(s,page)
        panel(s)
        check(s["current"]==page["tab"] and s["layout"]==page["layout"],"CHANGED")
        if type(values)=="string":
            raw=values
        else:
            result=[False]*(n*n)
            for it in values:
                for k in rect(it,n,n):
                    check(not result[k],"STASH_OVERLAP")
                    result[k]=True
            return result
    check(len(raw)==n*n,"MASK")
    return [v!="E" for v in raw.elems()]

def reserve(used,n,w,h):
    # Column-major first fit is a capacity estimate only.
    for x in range(n-w+1):
        for y in range(n-h+1):
            start=y*n+x
            if used[start]:
                continue
            cells=[start+j*n+i for j in range(h) for i in range(w)]
            if not any([used[k] for k in cells]):
                for k in cells:
                    used[k]=True
                return y+1,x+1
    return 0,0

def rules(a):
    routes={}
    pages={}
    for p in a["pages"]:
        check(p["tab"]<=a["tabCount"] and p["tab"] not in pages,"PAGES")
        check(len(p["mask"]) in [0,576 if p["layout"]=="QUAD" else 144],"MASK")
        pages[p["tab"]]=p
    for r in a["routes"]:
        check(r["tab"]<=a["tabCount"] and r["category"] not in routes,"ROUTES")
        routes[r["category"]]=r["tab"]
    lookup={}
    for m in a["matches"]:
        k=(m["metadataKey"],m["rarity"])
        if k not in lookup:
            lookup[k]=[]
        if a["enabled"] and m["category"] in routes:
            lookup[k].append(routes[m["category"]])
    return pages,lookup,(routes if a["enabled"] else {})

def categories(it):
    key=it["metadataKey"]
    group=key.split("/")[0]
    result=[]
    if it.get("rarity")=="UNIQUE":
        result.append("Unique")
    if group in ["Gem","Gems"]:
        result.append("Gem")
    elif group=="SoulCores":
        result.append("Augment")
    elif group=="TowerAugment" or key in ["Sanctum/SanctumKey","Ultimatum/UltimatumKey","Ultimatum/UltimatumKeyNew"]:
        result.append("Fragment")
    elif key.startswith("Maps/MapKeyTier") and key[len("Maps/MapKeyTier"):].isdigit():
        result.append("Waystone")
    elif group in ["Flasks","Charms"]:
        result.append("Flask")
    elif key.startswith("Currency/OmenOnAbyss") or key.startswith("Currency/AbyssalBenchTicket"):
        result.append("Abyss")
    elif key.startswith("Currency/DistilledEmotion") or key in ["Currency/CurrencySimulacrumShard","MapFragments/Simulacrum"]:
        result.append("Delirium")
    elif any([key.startswith("Currency/"+prefix) for prefix in ["Essence","CurrencyEssence","CurrencyGreaterEssence","CurrencyPerfectEssence","CurrencyCorruptedEssence"]]):
        result.append("Essence")
    elif key.startswith("Currency/CurrencyVerisium") or group=="Expedition":
        result.append("Expedition")
    elif key.startswith("Currency/CurrencyBreachCatalyst") or key in ["Currency/CurrencyBreachShard","MapFragments/Breachstone"]:
        result.append("Breach")
    elif key=="MapFragments/CurrencyRitualBossFragment":
        result.append("Ritual")
    return result

def family(key):
    parts=key.split("/")
    group=parts[0]
    if group in ["Rings","Amulets"]:
        return "Jewellery"
    if group=="Currency":
        for prefix in ["Omen","DistilledEmotion","AbyssalBenchTicket","CurrencyVerisium"]:
            if parts[-1].startswith(prefix):
                return prefix
        return key
    if group=="Armours":
        return "/".join(parts[:2])
    if group=="Weapons":
        return "/".join(parts[:3])
    return group

def distribution(s,pages,history):
    stats={}
    totals={}
    for page in history:
        tab=page["tab"]
        check(tab<=s["count"] and tab not in stats,"HISTORY_TAB")
        if tab in pages:
            check(all([page[k]==pages[tab][k] for k in ["layout","mask"]]),"HISTORY_CHANGED")
        n=24 if page["layout"]=="QUAD" else 12
        check(len(page["mask"])==n*n and len(page["keys"])<=page["mask"].count("O"),"HISTORY_MASK")
        counts,exact={},{}
        for key in page["keys"]:
            group=family(key)
            counts[group]=counts.get(group,0)+1
            totals[group]=totals.get(group,0)+1
            exact[key]=exact.get(key,0)+1
        stats[tab]=dict(page=page,n=n,used=mask(s,page,n),counts=counts,exact=exact,size=len(page["keys"]))
    return stats,totals

def prefer(pending,initial,stats,totals,moves):
    buckets={}
    rest=[]
    for m in pending:
        it=initial[(m["row"],m["column"])]
        key=it["metadataKey"]
        group=family(key)
        order=[]
        for tab,h in stats.items():
            count=h["counts"].get(group,0)
            same=h["exact"].get(key,0)
            # Recurrent category in a dedicated tab, or a concentrated
            # collection distributed among other families on this tab.
            dedicated=count>=5 and 3*count>=2*h["size"]
            concentrated=count>=5 and 5*count>=4*totals[group]
            if not (dedicated or concentrated):
                continue
            stack=bool(same and it.get("stackCount") and m["width"]==1 and m["height"]==1)
            order.append((0 if stack else 1,0 if tab in buckets else 1,-count,-same,tab))
        placed=False
        for stack,_,_,_,tab in sorted(order):
            h=stats[tab]
            y,x=reserve(h["used"],h["n"],m["width"],m["height"])
            if not y:
                continue
            m.update(tab=tab,route="PREFERRED",predictedRow=y,predictedColumn=x,
                     evidence=dict(family=group,count=h["counts"][group],total=totals[group],
                                   pageItems=h["size"],sameKey=h["exact"].get(key,0),stackCandidate=stack==0))
            if tab not in buckets:
                buckets[tab]=[]
            buckets[tab].append(m)
            placed=True
            break
        if not placed:
            rest.append(m)
    for batch in buckets.values():
        moves.extend(batch)
    return rest

def plan(s,initial,pages,lookup,routes,stats,totals):
    keep={}
    moves=[]
    pending=[]
    for pos in sorted(initial.keys()):
        it=initial[pos]
        key=it["metadataKey"]
        if key.startswith("QuestItems/"):
            keep[pos]=it
            continue
        choices={tab:True for tag in ["ANY",it.get("rarity","")] for tab in lookup.get((key,tag),[])}
        for category in categories(it):
            if category in routes:
                choices[routes[category]]=True
        dest=choices.keys()[0] if len(choices)==1 else 0
        m=dict(row=pos[0],column=pos[1],width=it["width"],height=it["height"],tab=dest,
               route="AFFINITY" if choices else "OVERFLOW",affinity=bool(choices),predictedRow=0,predictedColumn=0)
        if choices:
            moves.append(m)
        else:
            pending.append(m)
    pending=prefer(pending,initial,stats,totals,moves)
    for page in pages.values():
        if not pending:
            break
        n=24 if page["layout"]=="QUAD" else 12
        used=stats[page["tab"]]["used"] if page["tab"] in stats else mask(s,page,n)
        rest=[]
        for m in pending:
            y,x=reserve(used,n,m["width"],m["height"])
            if y:
                m.update(tab=page["tab"],predictedRow=y,predictedColumn=x)
                moves.append(m)
            else:
                rest.append(m)
        pending=rest
    no_space=[]
    for m in pending:
        pos=(m["row"],m["column"])
        keep[pos]=initial[pos]
        no_space.append(dict(row=pos[0],column=pos[1],width=m["width"],height=m["height"]))
    return moves,keep,no_space

def send(s,m,modifier):
    r,c=m["row"],m["column"]
    point=dict(expectedProcessId=s["pid"],x=X[c-1],y=Y[r-1])
    start=task.elapsed_milliseconds()
    aim=action.call(id="poe2/inventory-move",inputs=point)
    check((aim["observedX"],aim["observedY"])==(point["x"],point["y"]),"AIM")
    event(s,"PENDING",m["tab"],r,c)
    check(task.elapsed_milliseconds()-start<=1500 and start<180000,"EXPIRED")
    click=action.call(id="poe2/return-item-quick-click",inputs=dict(point,modifier=modifier))
    check(click["released"] and click["ctrlVerified"] and click["modifier"]==modifier and
          (click["screenX"],click["screenY"])==(point["x"],point["y"]),"RECEIPT")
    s["sent"]+=1
    event(s,"SENT",m["tab"],r,c)

def park(s):
    action.call(id="poe2/inventory-move",inputs=dict(expectedProcessId=s["pid"],x=2170,y=1170))

def main(ctx):
    a=ctx.inputs
    pid=a["expectedProcessId"]
    s=dict(pid=pid,count=a["tabCount"],apply=a["mode"]=="APPLY",at="",sent=0)
    pages,lookup,routes=rules(a)
    stats,totals=distribution(s,pages,a.get("history",[]))
    if s["apply"]:
        check(a.get("confirmation")=="STORE_NON_QUEST","AUTHORIZATION")
        surface=action.call(id="poe2/stash-page-memory", inputs=dict(expectedProcessId=pid,
            surface="BACKPACK",visibleBag=True,surfaceOnly=True))
        check(surface["processId"]==pid and surface["status"] in ["SURFACE_VISIBLE","SURFACE_HIDDEN"],"SURFACE")
        if surface.get("sideBag"):
            witness=action.call(id="poe2/stash-side-entry",inputs=dict(expectedProcessId=pid))
            check(surface["status"]=="SURFACE_VISIBLE" and witness["processId"]==pid and
                  len(witness["votes"])==5 and min(witness["votes"])>=24,"SIDE_CONTROLS")
            event(s,"LEAVE_SIDE")
            action.call(id="poe2/snapshot-key",inputs=dict(key="ESCAPE"))
            task.sleep(milliseconds=750)
            hud=action.call(id="poe2/observe-ui",inputs=dict(expectedProcessId=pid))
            check(hud["processId"]==pid and hud["panel"]=="HUD" and hud["capturedAt"][:-1]>witness["capturedAt"][:-1],"SIDE_EXIT")
        ui=action.call(id="poe2/ensure-keyboard-ui",inputs=dict(expectedProcessId=pid))
        check(ui["processId"]==pid and ui["inputMode"]=="KEYBOARD" and ui["panel"] in ["STASH","HUD"],"ENTRY")
        if ui["panel"]=="HUD":
            action.call(id="poe2/open-stash",inputs=dict(expectedProcessId=pid))
        park(s)
        panel(s)
    initial=bag(s)
    moves,keep,no_space=plan(s,initial,pages,lookup,routes,stats,totals)
    event(s,"PLANNED")
    for m in no_space:
        event(s,"NO_SPACE",0,m["row"],m["column"])
    if not s["apply"]:
        return dict(processId=pid,result="PLAN",moves=moves,noSpace=no_space,retained=len(keep),sent=0)
    group=0
    before=s["current"]
    for m in moves:
        if not m["affinity"] and m["tab"]!=group:
            park(s)
            if not group and a["enabled"] and a["autoNavigate"] and s["sent"]:
                settle_affinity(s,moves[s["sent"]-1]["tab"])
            else:
                panel(s)
                if not group:
                    check(before==s["current"],"UNEXPECTED_TAB")
            group_tab=m["tab"]
            select(s,stats[group_tab]["page"] if m["route"]=="PREFERRED" else pages[group_tab])
            group=m["tab"]
        send(s,m,a["modifier"])
    if moves:
        park(s)
        task.sleep(milliseconds=500)
        event(s,"VERIFY")
        panel(s)
        actual=bag(s)
        if actual!=keep:
            diff=sorted([pos for pos in (keep|actual).keys() if actual.get(pos)!=keep.get(pos)])
            fail("ORGANIZE_BAG_DELTA "+",".join(["R%dC%d"%pos for pos in diff]))
    event(s,"BAG_VERIFIED")
    return dict(processId=pid,result="BAG_VERIFIED",moves=moves,noSpace=no_space,retained=len(keep),sent=s["sent"])
