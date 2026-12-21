# Group once in first-seen order. Keep source plans private to this invocation.
def batch_tab(current, index, stamp):
    if current["selected"] == index:
        return current
    r = action.call(id="poe2/select-stash-tab", inputs=dict(
        expectedProcessId=current["processId"], expectedTab=current["selected"],
        tabCount=current["tabCount"], tabIndex=index, after=stamp))
    if (r["processId"] != current["processId"] or r["tabCount"] != current["tabCount"] or
        r["capturedAt"][:-1] <= stamp[:-1] or r["selected"] != index or
        r["panel"] != "STASH" or r["inputMode"] != "KEYBOARD"):
        fail("BATCH_TAB_CHANGED")
    return r

def main(ctx):
    a = ctx.inputs
    if a["confirmation"] != "WITHDRAW_TO_BACKPACK_ONLY":
        fail("WITHDRAW_CONFIRMATION_REQUIRED")
    pages, units = {}, {}
    count = 0
    for i, entry in enumerate(a["items"]):
        index = entry["tabIndex"]
        if "itemName" in entry and not entry["itemName"].strip():
            fail("BATCH_NAME")
        src = {k:v for k,v in entry.items() if k != "tabIndex"}
        if "origin" in entry:
            src = dict(entry["origin"], fingerprint=entry["fingerprint"], itemName=entry["itemName"])
        pages.setdefault(index, []).append(src)
        for j in range(entry.get("quantity", 1)):
            count += 1
            if count > 12:
                fail("WITHDRAW_BATCH_SIZE")
            units.setdefault(index, []).append(dict(itemIndex=i+1, unitIndex=j+1))

    pid = a["expectedProcessId"]
    current = action.call(id="poe2/open-stash", inputs=dict(expectedProcessId=pid))["opened"]
    tabs = current["tabCount"]
    if (current["processId"] != pid or current["panel"] != "STASH" or current["inputMode"] != "KEYBOARD" or
        max(pages.keys()) > tabs or a.get("tabCount", tabs) != tabs):
        fail("BATCH_STASH_CHANGED")
    stamp = current["capturedAt"]
    plans, remaining, bag = {}, [], None
    for index, entries in pages.items():
        current = batch_tab(current, index, stamp)
        if current["layout"] not in ["NORMAL","QUAD"]:
            fail("BATCH_LAYOUT")
        args = dict(expectedProcessId=pid, mode="WITHDRAW", modifier=a["modifier"],
                    confirmation=a["confirmation"], layout=current["layout"], tabIndex=index,
                    tabCount=tabs, items=entries)
        s = begin_withdrawal(args, current["capturedAt"])
        if bag != None and bag != s["bag"]:
            fail("BATCH_BAG_CHANGED")
        bag = s["bag"]
        requests, areas = preflight(s, args)
        if len(requests) != len(units[index]):
            fail("WITHDRAW_BATCH_MISMATCH")
        plans[index] = (s, requests, areas)
        remaining.extend(requests)
        stamp = s["stamp"]
    room(bag, remaining)
    receipts = []
    for index, plan in plans.items():
        s, requests, areas = plan
        if current["selected"] != index:
            current = batch_tab(current, index, stamp)
            if current["layout"] != s["layout"]:
                fail("BATCH_LAYOUT_CHANGED")
            # Keep the preflight source map and neighbour identities. Only
            # verified preceding transfers may change the backpack baseline.
            s["stamp"], s["bag"] = current["capturedAt"], bag
            park(s, True)
            unchanged(s)
        for req, area, unit in zip(requests, areas, units[index]):
            room(s["bag"], remaining[len(receipts):])
            s["batch"] = dict(unit, transferIndex=len(receipts)+1, tabIndex=index,
                              sourceRow=req["row"], sourceColumn=req["column"],
                              width=req["width"], height=req["height"], fingerprint=req["fingerprint"])
            receipts.append(transfer(s, req, area))
        event(s, "VERIFIED")
        stamp, bag = s["stamp"], s["bag"]
    return dict(result="VERIFIED", processId=pid, source="resident-wgc", panel="STASH",
                selected=current["selected"], tabCount=tabs, verifiedAt=stamp,
                verified=len(receipts), items=receipts, modifier=a["modifier"])
