def stamp(at, previous):
    if not at.endswith("Z") or at[:-1] <= previous[:-1]:
        fail("PAGE_TIME")
    return at

def guard(pid, previous, page=None):
    args = {}
    if page:
        args = dict(expectedTab=dict(index=page["selected"],count=page["tabCount"]),verifyLayout=page["layout"])
    p = action.call(id="poe2/snapshot-panel", inputs=args)
    if (p["processId"] != pid or p["panel"] != "STASH" or p["inputMode"] != "KEYBOARD" or
        p["layout"] not in ["QUAD","NORMAL"] or p["selected"] < 1 or p["selected"] > p["tabCount"] or
        (page and any([p[k] != page[k] for k in ["selected","tabCount","layout"]]))):
        fail("PAGE_BINDING")
    stamp(p["capturedAt"],previous)
    return p

def screen(pid, attempts):
    page = guard(pid,"")
    layout = page["layout"]
    states, times, last = "", [], page["capturedAt"]
    for i,part in enumerate(["NORMAL"] if layout == "NORMAL" else ["QUAD_TOP","QUAD_BOTTOM"]):
        if i:
            last = guard(pid,last,page)["capturedAt"]
        g = action.call(id="poe2/stash-grid",inputs=dict(layout=part,compact=True))
        if (g["processId"] != pid or g["layout"] != part or g["source"] != "resident-wgc" or
            len(g["times"]) != 1 or len(g["states"]) != (144 if part == "NORMAL" else 288)):
            fail("PAGE_GRID")
        last = stamp(g["times"][0],last)
        times.append(last)
        states += g["states"]
    after = guard(pid,last,page)
    attempts.append(dict(source="resident-wgc",status="OCCUPANCY_ONLY"))
    return dict(processId=pid,source="resident-wgc",status="OCCUPANCY_ONLY",attempts=attempts,
                layout=layout,tabIndex=page["selected"],tabCount=page["tabCount"],
                before=page["capturedAt"],after=after["capturedAt"],states=states,times=times)

def visible_guard(pid, surface, last, layout, page):
    if surface == "STASH":
        p = guard(pid,last,page)
        if layout and p["layout"] != layout:
            fail("PAGE_LAYOUT")
        return p
    if surface == "SHOP":
        p = action.call(id="poe2/merchant-state",inputs=dict(mode="CONTEXT"))
        if p["processId"] != pid or p["state"] != "SHOP" or p["inputMode"] != "KEYBOARD" or p["panel"] != "INVENTORY":
            fail("PAGE_SHOP")
        stamp(p["capturedAt"],last)
        return p
    p = action.call(id="poe2/inventory-grid",inputs=dict(layout="PROBE",expectedProcessId=pid))
    if p["processId"] != pid or (layout!="SIDE_BAG" and p["rail"] != "KEYBOARD"):
        fail("PAGE_BAG")
    return dict(capturedAt=stamp(p["capturedAt"],last))

def patch_screen(pid, surface, layout, attempts):
    page = visible_guard(pid,surface,"",layout,None)
    kind = page["layout"] if surface == "STASH" else surface
    profile = "SIDE_BAG" if layout=="SIDE_BAG" else kind
    h,w = (5,12) if kind == "BACKPACK" else (24,24) if kind == "QUAD" else (12,12)
    last, times, states, votes = page["capturedAt"], [], "", []
    for i in range(0,h,6):
        g = action.call(id="poe2/stash-grid",inputs=dict(patchLayout=profile,startRow=i))
        if (g["processId"] != pid or g["patchLayout"] != profile or g["startRow"] != i or
            g["source"] != "resident-wgc" or len(g["times"]) != 1 or
            len(g["states"]) != min(6,h-i)*w or len(g["votes"]) != len(g["states"])):
            fail("PAGE_PATCH")
        last = stamp(g["times"][0],last)
        times.append(last)
        states += g["states"]
        votes.extend(g["votes"])
        last = visible_guard(pid,surface,last,profile,page)["capturedAt"]
    attempts.append(dict(source="resident-wgc",status="OCCUPANCY_ONLY"))
    result = dict(processId=pid,source="resident-wgc",status="OCCUPANCY_ONLY",attempts=attempts,
                  surface=surface,layout=kind,before=page["capturedAt"],after=last,states=states,times=times,votes=votes)
    if surface == "STASH":
        result.update(tabIndex=page["selected"],tabCount=page["tabCount"])
    return result

def main(ctx):
    pid = ctx.inputs["expectedProcessId"]
    mode = ctx.inputs.get("mode","MEMORY_FIRST")
    surface = ctx.inputs.get("surface","STASH")
    args = {k:v for k,v in ctx.inputs.items() if k != "mode"}
    attempts = []
    if args.get("layout","NORMAL") not in ["NORMAL","QUAD"] and (mode!="MEMORY_ONLY" or not args.get("details")):
        fail("PAGE_SPECIAL_MODE")
    if mode != "SCREEN_ONLY":
        m = action.call(id="poe2/stash-page-memory",inputs=args)
        if m["processId"] != pid:
            fail("PAGE_PROCESS")
        status = m["status"]
        if status not in ["PARTIAL_ITEMS","NO_SIGNATURE","NO_VISIBLE_ITEMS","AMBIGUOUS_SCALE"] or ("items" in m) != (status == "PARTIAL_ITEMS"):
            fail("PAGE_PROTOCOL")
        attempts.append(dict(source="process-memory",status=status))
        if status == "PARTIAL_ITEMS":
            if not m["items"]:
                fail("PAGE_EMPTY")
            geometry = "12x5" if surface == "BACKPACK" else "12x12" if surface == "SHOP" or args.get("layout") == "NORMAL" else "24x24"
            if "special" in m:
                geometry="SPECIAL"
            gaps = ["pageName","tabIndex","tabCount","fingerprint"]
            if not args.get("details"):
                gaps.extend(["baseName","rarity","itemLevel","identification","affixes","rolls","stackCount"])
            return dict(m,source="process-memory",attempts=attempts,geometry=geometry,surface=surface,missing=gaps)
        if m.get("sideBag"):
            if not args.get("visibleBag") or status!="NO_VISIBLE_ITEMS":
                fail("PAGE_BAG_BINDING")
            if mode!="MEMORY_ONLY":
                patch=patch_screen(pid,surface,"SIDE_BAG",attempts)
                after=action.call(id="poe2/stash-page-memory",inputs=args)
                if after!=m:
                    fail("PAGE_BAG_CHANGED")
                return patch
            m={k:v for k,v in m.items() if k!="sideBag"}
        if mode == "MEMORY_ONLY":
            return dict(m,source="process-memory",attempts=attempts)
    if args.get("details") or surface != "STASH" or "layout" in args:
        return patch_screen(pid,surface,args.get("layout"),attempts)
    return screen(pid,attempts)
