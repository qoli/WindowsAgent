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

def main(ctx):
    pid = ctx.inputs["expectedProcessId"]
    mode = ctx.inputs.get("mode","MEMORY_FIRST")
    attempts = []
    if mode != "SCREEN_ONLY":
        m = action.call(id="poe2/stash-page-memory",inputs=dict(expectedProcessId=pid))
        if m["processId"] != pid:
            fail("PAGE_PROCESS")
        status = m["status"]
        if status not in ["PARTIAL_ITEMS","NO_SIGNATURE","NO_VISIBLE_ITEMS","AMBIGUOUS_SCALE"] or ("items" in m) != (status == "PARTIAL_ITEMS"):
            fail("PAGE_PROTOCOL")
        attempts.append(dict(source="process-memory",status=status))
        if status == "PARTIAL_ITEMS":
            if not m["items"]:
                fail("PAGE_EMPTY")
            return dict(m,source="process-memory",attempts=attempts,geometry="24x24",
                        missing=["pageName","tabIndex","tabCount","baseName","rarity","itemLevel","identification","affixes","rolls","stackCount","fingerprint"])
        if mode == "MEMORY_ONLY":
            return dict(m,source="process-memory",attempts=attempts)
    return screen(pid,attempts)
