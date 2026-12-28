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

def sale_board(s, target=[]):
    r = action.call(id="poe2/inventory-grid", inputs=dict(
        layout="KEYBOARD", expectedProcessId=s["pid"], after=s["at"]))
    if len(r["times"]) != 6 or r["source"] != "resident-wgc" or len(r["cells"]) != 60:
        fail("VENDOR_GRID")
    for stamp in r["times"]:
        sale_fresh(s, r["processId"], stamp)
    if any([v not in ["EMPTY", "OCCUPIED"] and i not in target for i,v in enumerate(r["cells"])]):
        fail("VENDOR_GRID_UNCERTAIN")
    return r["cells"]

def sale_park(s):
    action.call(id="poe2/inventory-move", inputs=s["park"])
    task.sleep(milliseconds=180)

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
    if gold != None:
        payload.update(gold=gold,price=price)
    stream.emit(type="action.poe2.vendor-sale", payload=payload)

def sell_one(a, covered=[], expected_name=None, batch=None):
    item = a["item"]
    pid = a["expectedProcessId"]
    direct = a["mode"] == "DIRECT"
    apply = direct or a["mode"] == "APPLY"
    if direct and a["confirmation"] != "SELL_ONE_FOR_GOLD":
        fail("VENDOR_AUTHORIZATION")
    s = {"pid":pid, "batch":batch, "at":a.get("reviewedAt",""), "park":dict(expectedProcessId=pid,x=2170,y=1170)}
    row,col = item["inventoryRow"]-1,item["inventoryColumn"]-1
    if batch != None and (not direct or batch["inventoryRow"] != row+1 or batch["inventoryColumn"] != col+1):
        fail("VENDOR_BATCH_MISMATCH")
    if row+item["height"]>5 or col+item["width"]>12:
        fail("VENDOR_RECTANGLE")
    dest = dict(expectedProcessId=pid,x=SALE_X[col],y=SALE_Y[row])
    sale_park(s)
    sale_shop(s)
    area = [(row+y)*12+col+x for y in range(item["height"]) for x in range(item["width"])]
    # Only the calling workflow can supply coverage from its own audit.
    initial = sale_board(s, area + covered)
    expected = list(initial)
    for dy in range(item["height"]):
        for dx in range(item["width"]):
            i = (row+dy)*12+col+dx
            if expected[i] not in ["OCCUPIED","UNKNOWN"]:
                fail("VENDOR_ITEM_MISSING")
            expected[i] = "EMPTY"
    before = None if direct else sale_balance(s)
    if apply and not direct and (a["confirmation"] != "SELL_ONE_FOR_GOLD" or a["expectedGold"] != before):
        fail("VENDOR_BALANCE_CHANGED")
    sale_shop(s)
    action.on_failure(id="poe2/inventory-move", inputs=s["park"])
    action.call(id="poe2/inventory-move", inputs=dest)
    task.sleep(milliseconds=220)
    box = action.call(id="poe2/stash-footprint",inputs=dict(layout="BACKPACK",row=row+1,column=col+1,checkOrigin=True))
    sale_fresh(s,box["processId"],box["capturedAt"])
    if (box["width"],box["height"]) != (item["width"],item["height"]):
        fail("VENDOR_FOOTPRINT_CHANGED")
    quote = None if direct else sale_offer(s, dest)
    price = None if direct else quote[0]
    if apply and not direct and a["expectedPrice"] != price:
        fail("VENDOR_PRICE_CHANGED")
    if not direct and before + price > 999999999:
        fail("VENDOR_GOLD_RANGE")
    start = task.elapsed_milliseconds()
    copy = action.call(id="poe2/gear-copy", inputs=dict(dest,modifier=a["modifier"]))
    if (copy["status"] != "FRESH" or copy["fingerprint"] != item["fingerprint"] or
        (expected_name != None and copy["fields"][2] != expected_name)):
        fail("VENDOR_ITEM_CHANGED")
    sale_shop(s, quote)
    if task.elapsed_milliseconds()-start > 1500:
        fail("VENDOR_EXPIRED")
    if not direct:
        sale_emit(s,"QUOTE",before,price)
    action.clear_on_failure()
    if apply:
        sale_emit(s,"SALE_PENDING",before,price)
        action.call(id="poe2/vendor-quick-click", inputs=dict(dest,modifier=a["modifier"]))
        task.sleep(milliseconds=450)
    sale_park(s)
    sale_shop(s)
    after = None if direct else sale_balance(s)
    if not direct and after != before+(price if apply else 0):
        fail("VENDOR_GOLD_DELTA")
    if apply:
        previous = initial
        for attempt in range(3):
            if attempt:
                task.sleep(milliseconds=200)
                sale_shop(s)
            current = sale_board(s, area + covered)
            if current == expected:
                break
            # Never mask unrelated changes or the return of a cleared cell.
            for i,v in enumerate(current):
                if v != previous[i] and (i not in area or v != "EMPTY"):
                    fail("VENDOR_BAG_DELTA")
            previous = current
        if current != expected:
            fail("VENDOR_BAG_DELTA")
    sale_shop(s)
    if apply:
        sale_emit(s,"SOLD",after,price)
    receipt = dict(processId=pid, source="resident-wgc", mode=a["mode"], item=item,
                result="SOLD" if apply else "QUOTED", name=copy["fields"][2],
                modifier=a["modifier"], verifiedAt=s["at"])
    if not direct:
        receipt.update(price=price,goldBefore=before,goldAfter=after)
    return receipt

def main(ctx):
    a = ctx.inputs
    return dict(sell_one(a), openInvocationId=a["openInvocationId"], auditInvocationId=a["auditInvocationId"])
