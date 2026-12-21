# Parent owns the only invocation. Every stage uses the pinned PID and Rule.
def stage(name, count, round_index):
    payload = dict(stage=name, completed=count)
    if round_index:
        payload["roundIndex"] = round_index
    stream.emit(type="action.poe2.stash-sale", payload=payload)

def select_page(panel, index, after):
    if panel["selected"] != index:
        prior = panel
        panel = action.call(id="poe2/select-stash-tab", inputs=dict(
            expectedProcessId=prior["processId"], expectedTab=prior["selected"],
            tabCount=prior["tabCount"], tabIndex=index, after=after))
        if (panel["processId"] != prior["processId"] or panel["tabCount"] != prior["tabCount"] or
            panel["capturedAt"][:-1] <= after[:-1]):
            fail("SALE_TAB_CHANGED")
        after = panel["capturedAt"]
    if panel["selected"] != index or panel["layout"] not in ["NORMAL","QUAD"]:
        fail("SALE_TAB")
    return panel, after

def withdrawal(panel, modifier, sources):
    return dict(expectedProcessId=panel["processId"],mode="WITHDRAW",modifier=modifier,
        layout=panel["layout"],tabIndex=panel["selected"],tabCount=panel["tabCount"],items=sources,
        confirmation="WITHDRAW_TO_BACKPACK_ONLY")

def sale_plan(a):
    if a["confirmation"] != "SELL_SELECTED_FOR_GOLD":
        fail("SALE_AUTHORIZATION")
    pages, positions = {}, {}
    count,slots = 0,0
    full = a.get("requireFullBag",False)
    for i, entry in enumerate(a["items"]):
        index = entry["tabIndex"]
        count += entry["quantity"]
        if count > 12 or not entry["itemName"].strip():
            fail("SALE_SELECTION")
        if "origin" in entry:
            if entry["quantity"] != 1 or "fingerprint" not in entry:
                fail("SALE_ORIGIN")
            slots += entry["origin"]["width"]*entry["origin"]["height"]
        elif full:
            fail("SALE_ORIGIN")
        source = (dict(entry["origin"],fingerprint=entry["fingerprint"],itemName=entry["itemName"])
                  if "origin" in entry else {k:v for k,v in entry.items() if k != "tabIndex"})
        pages.setdefault(index,[]).append(source)
        positions.setdefault(index,[]).append(i+1)

    if full and (slots != 60 or len(pages) != 1):
        fail("SALE_CAPACITY")
    return pages, positions, count

def sell_round(a, plan, round_index=0, after=""):
    pid, modifier = a["expectedProcessId"], a["modifier"]
    full = a.get("requireFullBag", False)
    pages, positions, count = plan
    stage("OPEN_STASH",0, round_index)
    panel = action.call(id="poe2/open-stash", inputs=dict(expectedProcessId=pid))["opened"]
    if after and (not panel["capturedAt"].endswith("Z") or panel["capturedAt"][:-1] <= after[:-1]):
        fail("SALE_STALE_ROUND")
    tabs = panel["tabCount"]
    if panel["processId"] != pid or max(pages.keys()) > tabs:
        fail("SALE_TAB_MISSING")
    targets, names, batches = [], [], []
    stamp = panel["capturedAt"]
    # A conflict on a later tab must block the first transfer. Pin resolved
    # identities and recheck them on return. Never reuse a prior hover.
    plans = {}
    if len(pages) > 1:
        stage("PREFLIGHT",0, round_index)
        pending = []
        for index,entries in pages.items():
            panel, stamp = select_page(panel,index,stamp)
            request = withdrawal(panel,modifier,entries)
            state = begin_withdrawal(request, stamp)
            sources,_ = preflight(state,request)
            plans[index] = (panel["layout"],sources)
            pending.extend(sources)
            stamp = state["stamp"]
        room(state["bag"],pending)
    stage("WITHDRAW",0, round_index)
    for index,entries in pages.items():
        panel, stamp = select_page(panel,index,stamp)
        layout,sources = plans.get(index,(panel["layout"],entries))
        if layout != panel["layout"]:
            fail("SALE_TAB")
        # Tab grouping changes execution order. Keep the original selection
        # and duplicate number alongside the one-based order of execution.
        units = []
        for item_index, entry in zip(positions[index], entries):
            for unit in range(entry.get("quantity", 1)):
                units.append(dict(itemIndex=item_index, unitIndex=unit+1, saleIndex=len(targets)+len(units)+1))
                if round_index:
                    units[-1]["roundIndex"] = round_index
                names.append(entry["itemName"])
        moved = withdraw_page(withdrawal(panel,modifier,sources), stamp, units)
        if moved["result"] != "VERIFIED" or moved["verifiedAt"][:-1] <= stamp[:-1]:
            fail("SALE_WITHDRAW")
        stamp = moved["verifiedAt"]
        for v in moved["items"]:
            batches.append(v["batch"])
            targets.append({k:v[k] for k in ["inventoryRow","inventoryColumn","width","height","fingerprint"]})
    if len(targets) != count:
        fail("SALE_COUNT")
    stage("CLOSE_STASH",0, round_index)
    hud = action.call(id="poe2/close-panel", inputs=dict(expectedProcessId=pid,panel="STASH",after=stamp))
    if hud["processId"] != pid or hud["panel"] != "HUD" or hud["inputMode"] != "KEYBOARD":
        fail("SALE_HUD")
    stage("OPEN_SHOP",0, round_index)
    shop = action.call(id="poe2/vendor-trade", inputs=dict(
        expectedProcessId=pid, mode="OPEN", after=hud["capturedAt"]))
    if shop["processId"] != pid or shop["mode"] != "OPEN" or shop["state"] != "SHOP" or shop["verifiedAt"][:-1] <= hud["capturedAt"][:-1]:
        fail("SALE_SHOP")
    stage("AUDIT",0, round_index)
    audit = audit_backpack(dict(expectedProcessId=pid,modifier=modifier), shop["verifiedAt"])
    if audit["verifiedAt"][:-1] <= shop["verifiedAt"][:-1]:
        fail("SALE_STALE_AUDIT")
    seen = {}
    for name,target in zip(names,targets):
        pos = (target["inventoryRow"],target["inventoryColumn"])
        matches = [v for v in audit["items"] if (v["inventoryRow"],v["inventoryColumn"]) == pos]
        reason = ""
        if pos in seen or len(matches)>1:
            reason = "DUPLICATE"
        elif not matches:
            gaps = [v["reason"] for v in audit["unresolved"] if (v["inventoryRow"],v["inventoryColumn"]) == pos]
            reason = gaps[0] if gaps else "MISSING"
        elif matches[0]["name"] != name:
            reason = "NAME"
        elif matches[0]["fingerprint"] != target["fingerprint"]:
            reason = "FINGERPRINT"
        elif (matches[0]["width"],matches[0]["height"]) != (target["width"],target["height"]):
            reason = "SIZE"
        if reason:
            fail("SALE_TARGET_CHANGED origin=R%dC%d expected=%dx%d reason=%s" % (
                pos[0],pos[1],target["width"],target["height"],reason))
        seen[pos] = True
    # Retain only uncertain cells actually covered by a verified hover/copy.
    covered = [i for i,v in enumerate(audit["cells"]) if v=="UNKNOWN" and audit["occupancy"][i]=="OCCUPIED"]
    if full:
        if audit["result"] != "COMPLETE" or len(audit["items"]) != count or "EMPTY" in audit["cells"]:
            fail("SALE_NOT_FULL")
        # Each audited footprint is in bounds and non-overlapping.
        stage("FULL_BAG",0, round_index)
    sold = []
    stamp = audit["verifiedAt"]
    for name, target, batch in zip(names, targets, batches):
        stage("SELL",len(sold), round_index)
        result = sell_one(dict(expectedProcessId=pid,modifier=modifier,item=target,
            mode="DIRECT",confirmation="SELL_ONE_FOR_GOLD",reviewedAt=stamp), covered, name, batch)
        stamp = result["verifiedAt"]
        if result["result"] != "SOLD" or result["name"] != name:
            fail("SALE_RECEIPT")
        sold.append(dict(result, batch=batch))
        origin = (target["inventoryRow"]-1)*12 + target["inventoryColumn"]-1
        cleared = [origin+y*12+x for y in range(target["height"]) for x in range(target["width"])]
        covered = [i for i in covered if i not in cleared]
    stage("CLOSE_SHOP",len(sold), round_index)
    closed = action.call(id="poe2/vendor-trade", inputs=dict(
        expectedProcessId=pid, mode="CLOSE", after=stamp))
    if closed["processId"] != pid or closed["mode"] != "CLOSE" or closed["state"] != "HUD" or closed["verifiedAt"][:-1] <= sold[-1]["verifiedAt"][:-1]:
        fail("SALE_CLOSE")
    stage("VERIFIED",len(sold), round_index)
    return dict(processId=pid, source="resident-wgc", result="VERIFIED",state="HUD",
                verifiedAt=closed["verifiedAt"],sold=sold)


def main(ctx):
    return sell_round(ctx.inputs, sale_plan(ctx.inputs))
