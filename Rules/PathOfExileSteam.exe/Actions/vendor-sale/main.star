SALE_X = [1731,1801,1871,1942,2012,2082,2152,2222,2293,2363,2433,2503]
SALE_Y = [823,893,963,1033,1103]

def sale_fresh(s, pid, t):
    if pid != s["pid"] or not t.endswith("Z") or t[:-1] <= s["at"][:-1]:
        fail("VENDOR_STALE")
    s["at"] = t

def sale_shop(s, quote=None):
    args = dict(expectedProcessId=s["pid"], mode="PANEL")
    if quote:
        args.update(mode="QUOTE", textX=quote[1], textY=quote[2])
    r = action.call(id="poe2/observe-vendor", inputs=args)
    sale_fresh(s, r["processId"], r["capturedAt"])
    if r["state"] != ("QUOTE" if quote else "SHOP"):
        fail("VENDOR_NOT_STOCK_OR_NO_COIN")

def sale_board(s, target=[], expected=None):
    args = dict(layout="KEYBOARD_FRAME", expectedProcessId=s["pid"], after=s["at"])
    if expected != None:
        args["diagnoseAgainst"] = "".join([v[0] for v in expected])
    r = action.call(id="poe2/inventory-grid", inputs=args)
    if len(r["times"]) != 1 or r["source"] != "resident-wgc" or len(r["cells"]) != 60:
        fail("VENDOR_GRID")
    for stamp in r["times"]:
        sale_fresh(s, r["processId"], stamp)
    if any([v not in ["EMPTY", "OCCUPIED"] and i not in target for i,v in enumerate(r["cells"])]):
        fail("VENDOR_GRID_UNCERTAIN")
    if expected != None:
        s["differenceSamples"] = r.get("diagnostics",[])
    return r["cells"]

def sale_park(s, delay=180):
    action.call(id="poe2/inventory-move", inputs=s["park"])
    task.sleep(milliseconds=delay)

def sale_numeric(s, result, bounds, expected):
    e, m = result["evidence"], result["models"]
    f = e["frame"]
    ox, oy, w, h = bounds
    if (f["foreground"]["executableName"].lower() != "pathofexilesteam.exe" or
        (f["width"],f["height"]) != (2560,1440) or (e["image"]["width"],e["image"]["height"]) != (w,h) or
        m["provider"] != "DirectML" or m["adapterIndex"] != 0 or
        m["detectionArtifactId"] != "ppocrv6-small-det-onnx-official" or
        m["recognitionArtifactId"] != "ppocrv6-small-rec-onnx-official-w480"):
        fail("VENDOR_OCR_SOURCE")
    sale_fresh(s, f["foreground"]["processId"], e["capturedAt"])
    hits = []
    for r in result["regions"]:
        xs = [p["x"] for p in r["points"]]
        ys = [p["y"] for p in r["points"]]
        x,y = ox+int(min(xs)),oy+int((min(ys)+max(ys))/2)
        if abs(y-expected) > 9 or min(xs)<0 or max(xs)>w or min(ys)<0 or max(ys)>h:
            continue
        text = r["text"].strip()
        for n, digit in enumerate("０１２３４５６７８９".codepoints()):
            text = text.replace(digit, str(n))
        groups = text.replace("，", ",").split(",")
        digits = "".join(groups)
        if not digits or not digits.isdigit():
            continue
        if (r["recognitionConfidence"] < 0.92 or r["detectionConfidence"] < 0.70 or
            # isdigit accepts Unicode decimals that Starlark int cannot parse.
            len(digits)>9 or not all([c in "0123456789" for c in digits.elems()]) or
            (len(digits)>1 and digits.startswith("0")) or
            (len(groups)>1 and (len(groups[0]) < 1 or len(groups[0]) > 3 or any([len(g)!=3 for g in groups[1:]])))):
            fail("VENDOR_NUMBER_UNCERTAIN")
        hits.append((int(digits),x,y))
    if len(hits) != 1:
        fail("VENDOR_NUMBER_AMBIGUOUS")
    return hits[0]

def sale_balance(s):
    return sale_numeric(s, action.call(id="poe2/vendor-gold", inputs={}), (1736,1148,108,52),1174)[0]

def sale_offer(s, dest):
    if dest["y"] < 1000:
        data = action.call(id="poe2/vendor-price-top", inputs={})
        bounds = (1408,704,1152,224)
    else:
        data = action.call(id="poe2/vendor-price-bottom", inputs={})
        bounds = (1408,920,1152,160)
    result = sale_numeric(s, data, bounds, dest["y"]-70)
    if result[0] < 1 or result[0] > 9999999 or abs(result[1]-dest["x"]) > 380:
        fail("VENDOR_PRICE_RANGE")
    return result

def sale_emit(s, phase, gold, price):
    payload = dict(phase=phase, capturedAt=s["at"])
    if s["batch"] != None:
        payload["batch"] = s["batch"]
    if s.get("selectionIndex"):
        payload["selectionIndex"] = s["selectionIndex"]
    if gold != None:
        payload.update(gold=gold,price=price)
    stream.emit(type="action.poe2.vendor-sale", payload=payload)

def sale_context(a, stamp=""):
    pid = a["expectedProcessId"]
    return dict(pid=pid, batch=None, at=stamp, park=dict(expectedProcessId=pid,x=2170,y=1170))

def sale_plan_cells(s, items, baseline=None, covered=[]):
    # Only an enclosing round can supply an in-memory, parked baseline.
    points, selected, shapes = [], {}, {}
    for item in items:
        row,col = item["inventoryRow"]-1,item["inventoryColumn"]-1
        if row < 0 or col < 0 or row+item["height"]>5 or col+item["width"]>12:
            fail("VENDOR_RECTANGLE")
        shape = (item["width"],item["height"])
        if shapes.setdefault(item["fingerprint"],shape) != shape:
            fail("VENDOR_FINGERPRINT_SHAPE")
        # Use the audited origin cell centre for both copy and click.
        points.append(dict(expectedProcessId=s["pid"],x=SALE_X[col],y=SALE_Y[row]))
        for dy in range(item["height"]):
            for dx in range(item["width"]):
                i = (row+dy)*12+col+dx
                if i in selected:
                    fail("VENDOR_ITEM_OVERLAP")
                selected[i] = len(points)-1
    if baseline == None:
        sale_park(s)
        sale_shop(s)
        baseline = sale_board(s, selected)
    uncertain = {}
    expected = list(baseline)
    for i,v in enumerate(baseline):
        if i in selected:
            if v not in ["OCCUPIED","UNKNOWN"]:
                fail("VENDOR_ITEM_MISSING R%dC%d" % (i//12+1,i%12+1))
            if v == "UNKNOWN":
                uncertain[selected[i]] = True
            expected[i] = "EMPTY"
        elif v == "UNKNOWN" and i not in covered:
            fail("VENDOR_GRID_UNCERTAIN")
    return points,expected,uncertain

def sale_move(dest):
    moved = action.call(id="poe2/inventory-move",inputs=dest)
    if (moved["observedX"],moved["observedY"]) != (dest["x"],dest["y"]):
        fail("VENDOR_CURSOR_CHANGED expected=(%d,%d)" % (dest["x"],dest["y"]))

def sale_hover(s, item, dest, ms, measure=True):
    sale_move(dest)
    task.sleep(milliseconds=ms)
    if not measure:
        return
    box = action.call(id="poe2/stash-footprint",inputs=dict(layout="BACKPACK",
        row=item["inventoryRow"],column=item["inventoryColumn"],checkOrigin=True))
    sale_fresh(s,box["processId"],box["capturedAt"])
    if (box["width"],box["height"]) != (item["width"],item["height"]):
        fail("VENDOR_FOOTPRINT_CHANGED origin=R%dC%d expected=%dx%d observed=%dx%d issue=%s" % (
            item["inventoryRow"],item["inventoryColumn"],item["width"],item["height"],
            box["width"],box["height"],box.get("issue","NONE")))

def sale_identity(dest, modifier, item, name=None):
    copied = action.call(id="poe2/gear-copy", inputs=dict(dest,modifier=modifier))
    if (copied["status"] != "FRESH" or copied["fingerprint"] != item["fingerprint"] or
        (name != None and copied["fields"][2] != name)):
        reason = "COPY" if copied["status"]!="FRESH" else ("FINGERPRINT" if copied["fingerprint"]!=item["fingerprint"] else "NAME")
        fail("VENDOR_ITEM_CHANGED origin=R%dC%d reason=%s" % (item["inventoryRow"],item["inventoryColumn"],reason))
    return copied["fields"][2]

def sale_difference(s, expected, released=None, last=None):
    # One final raw frame, including uncertainty in the diagnostic diff.
    read_start = task.elapsed_milliseconds()
    cells = sale_board(s, range(60), expected)
    diff = ["R%dC%d:%s>%s" % (i//12+1,i%12+1,v[0],cells[i][0])
            for i,v in enumerate(expected) if cells[i] != v]
    if diff:
        timing = ""
        if released != None:
            checked = task.elapsed_milliseconds()
            timing = " capturedAt=%s releaseToCheckMs=%d releaseToReadMs=%d readMs=%d last=R%dC%d:%dx%d" % (
                s["at"],checked-released,read_start-released,checked-read_start,
                last["inventoryRow"],last["inventoryColumn"],last["width"],last["height"])
        if s["differenceSamples"]:
            timing += " samples=" + ";".join(s["differenceSamples"][:4])
        fail("VENDOR_BAG_DELTA expected>observed=%s%s" % (",".join(diff),timing))

def sale_index(s, batches, i, standalone):
    if batches:
        s["batch"] = batches[i]
    elif standalone:
        s["selectionIndex"] = i+1

def sell_direct(a, items, names=[], batches=[], baseline=None, covered=[], stamp=""):
    # Resolve the entire order before dispatch. No intermediate observation
    # or source copy may split the foreground-pinned gesture sequence.
    standalone = a.get("mode") == "DIRECT_BATCH"
    if a["confirmation"] != ("SELL_SELECTED_FOR_GOLD" if batches or standalone else "SELL_ONE_FOR_GOLD"):
        fail("VENDOR_AUTHORIZATION")
    if (not items or len(items)>12 or (not standalone and not batches and len(items)!=1) or
        (batches and (len(items)!=len(batches) or len(items)!=len(names) or baseline==None))):
        fail("VENDOR_BATCH_MISMATCH")
    s = sale_context(a, stamp)
    points, expected, uncertain = sale_plan_cells(s, items, baseline, covered)
    receipts = []
    action.on_failure(id="poe2/inventory-move", inputs=s["park"])
    for i,item in enumerate(items):
        if batches and (batches[i]["saleIndex"]!=i+1 or batches[i]["inventoryRow"]!=item["inventoryRow"] or
                        batches[i]["inventoryColumn"]!=item["inventoryColumn"]):
            fail("VENDOR_BATCH_MISMATCH")
        sale_hover(s,item,points[i],100,measure=i in uncertain)
        name = sale_identity(points[i],a["modifier"],item,names[i] if batches else None)
        if not name or len(list(name.codepoints()))>80:
            fail("VENDOR_ITEM_NAME")
        receipts.append(dict(item=item,name=name))
    sale_shop(s)
    action.clear_on_failure()
    for i,point in enumerate(points):
        if len(points)>1:
            sale_move(point)
            task.sleep(milliseconds=50)
        sale_index(s,batches,i,standalone)
        sale_emit(s,"SALE_PENDING",None,None)
        action.call(id="poe2/vendor-quick-click", inputs=dict(point,modifier=a["modifier"]))
    # Request one fresh bag frame after the final gesture has settled.
    # The last stock observation is a precondition, never a receipt.
    released = task.elapsed_milliseconds()
    # Transient feedback can still span the last row and a neighbouring
    # empty cell after 450 ms. Delay only the one terminal batch sample.
    sale_park(s,750 if len(points)>1 else 180)
    sale_difference(s, expected, released, items[-1])
    for i,receipt in enumerate(receipts):
        sale_index(s,batches,i,standalone)
        sale_emit(s,"SOLD",None,None)
        if not standalone:
            receipt.update(processId=s["pid"],source="resident-wgc",mode="DIRECT",
                           result="SOLD",modifier=a["modifier"],verifiedAt=s["at"])
        if batches:
            receipt["batch"] = batches[i]
    return receipts,s["at"]

def sell_quoted(a):
    item = a["item"]
    apply = a["mode"] == "APPLY"
    s = sale_context(a,a.get("reviewedAt",""))
    points,expected,_ = sale_plan_cells(s,[item])
    dest = points[0]
    before = sale_balance(s)
    if apply and (a["confirmation"] != "SELL_ONE_FOR_GOLD" or a["expectedGold"] != before):
        fail("VENDOR_BALANCE_CHANGED")
    sale_shop(s)
    action.on_failure(id="poe2/inventory-move", inputs=s["park"])
    sale_hover(s,item,dest,220)
    quote = sale_offer(s, dest)
    price = quote[0]
    if apply and a["expectedPrice"] != price:
        fail("VENDOR_PRICE_CHANGED")
    if before + price > 999999999:
        fail("VENDOR_GOLD_RANGE")
    start = task.elapsed_milliseconds()
    name = sale_identity(dest,a["modifier"],item)
    sale_shop(s,quote)
    if task.elapsed_milliseconds()-start > 1500:
        fail("VENDOR_EXPIRED")
    sale_emit(s,"QUOTE",before,price)
    action.clear_on_failure()
    if apply:
        sale_emit(s,"SALE_PENDING",before,price)
        action.call(id="poe2/vendor-quick-click", inputs=dict(dest,modifier=a["modifier"]))
        task.sleep(milliseconds=450)
    sale_park(s)
    sale_shop(s)
    after = sale_balance(s)
    if apply:
        sale_difference(s,expected)
    if after != before+(price if apply else 0):
        fail("VENDOR_GOLD_DELTA")
    sale_shop(s)
    if apply:
        sale_emit(s,"SOLD",after,price)
    return dict(processId=s["pid"],source="resident-wgc",mode=a["mode"],item=item,
                result="SOLD" if apply else "QUOTED",name=name,modifier=a["modifier"],
                verifiedAt=s["at"],price=price,goldBefore=before,goldAfter=after)

def main(ctx):
    a = ctx.inputs
    if a["mode"] == "DIRECT_BATCH":
        sold,stamp = sell_direct(a,a["items"],stamp=a["reviewedAt"])
        result = dict(processId=a["expectedProcessId"],source="resident-wgc",mode=a["mode"],
                      result="SOLD",sold=sold,modifier=a["modifier"],verifiedAt=stamp)
    elif a["mode"] == "DIRECT":
        result = sell_direct(a,[a["item"]])[0][0]
    else:
        result = sell_quoted(a)
    return dict(result, openInvocationId=a["openInvocationId"], auditInvocationId=a["auditInvocationId"])
