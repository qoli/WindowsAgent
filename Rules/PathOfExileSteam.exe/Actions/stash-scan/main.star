def progress(phase, index, copied, conflict=None):
    elapsed = task.elapsed_milliseconds()
    if elapsed >= 210000:
        fail("Stash scan deadline")
    payload = dict(phase=phase, index=index, copied=copied, elapsedMs=elapsed)
    if conflict:
        payload["conflict"] = conflict
    stream.emit(type="action.stash.scan", payload=payload)

def check_grid(layout, pid, after, expected, previous=None, stash_kind=None):
    # One owner for tab geometry, shared with the all-tabs navigator.
    inputs = {"verifyLayout": layout}
    if expected:
        inputs["expectedTab"] = expected
    if stash_kind:
        inputs["stashKind"] = stash_kind
    panel = action.call(id="poe2/snapshot-panel", inputs=inputs)
    if panel.get("stashKind") != stash_kind:
        fail("SNAPSHOT_STASH_KIND_CHANGED")
    if stash_kind and (panel["inputMode"] != "KEYBOARD" or panel["selected"] != expected["index"] or panel["tabCount"] != expected["count"]):
        fail("SNAPSHOT_TAB_CHANGED")
    if panel["panel"] != "STASH" or panel["layout"] != layout:
        fail("Stash grid layout not verified")
    if pid and pid != panel["processId"]:
        fail("Stash grid PID changed")
    stamp = panel["capturedAt"]
    if not stamp.endswith("Z") or (after and stamp[:-1] <= after[:-1]):
        fail("Stale stash panel")
    if previous and (previous["selected"], previous["tabCount"]) != (panel["selected"], panel["tabCount"]):
        fail("Stash selection changed")
    return panel

def sweep(layout, previous=None, panel=None, profiles=False):
    parts = ["QUAD_TOP", "QUAD_BOTTOM"] if layout == "QUAD" else [layout]
    pid = previous["processId"] if previous else panel["processId"] if panel else None
    last = previous["latest"] if previous else panel["capturedAt"] if panel else None
    cells, times, codes, extra = [], [], [], []
    details = None
    for part in parts:
        request = {"layout": part}
        if profiles:
            request["profiles"] = True
        obs = action.call(id="poe2/stash-grid", inputs=request)
        if pid and obs["processId"] != pid:
            fail("Stash PID changed")
        pid = obs["processId"]
        stamps = obs["times"]
        if len(stamps) != 1 or not stamps[0].endswith("Z") or (last and last[:-1] >= stamps[0][:-1]):
            fail("Stale stash sweep")
        last = stamps[0]
        cells.extend(obs["cells"])
        times.extend(stamps)
        if profiles:
            batches = (2 if layout == "QUAD" else 1) if any([s["state"] == "OCCUPIED" for s in obs["cells"]]) else 0
            if "details" in obs:
                details = obs["details"]
                columns = {s["column"]: True for s in obs["cells"] if s["state"] != "EMPTY"}
                if not batches or layout != "NORMAL" or len(details) != 144 or len(columns) > 8:
                    fail("Invalid stash column samples")
                batches = (len(columns)+3)//4
            if len(obs["profiles"]) != len(obs["cells"]) or len(obs["profileTimes"]) != batches:
                fail("Incomplete stash profiles")
            for stamp in obs["profileTimes"]:
                if not stamp.endswith("Z") or stamp[:-1] <= last[:-1]:
                    fail("Stale stash profiles")
                last = stamp
                extra.append(stamp)
            for slot, code in zip(obs["cells"], obs["profiles"]):
                if (code == -1) != (slot["state"] == "EMPTY") or (code == -2) != (not batches and slot["state"] == "UNKNOWN"):
                    fail("Stash profile disagrees with occupancy")
            codes.extend(obs["profiles"])
    expected = {"NORMAL": 144, "QUAD": 576, "CURRENCY": 51, "GEMS_FIRST_ROW": 12}
    if layout == "GEMS_VISIBLE":
        if not cells or len(cells) > 84 or len(cells)%12:
            fail("Incomplete gem row")
    elif len(cells) != expected[layout]:
        fail("Incomplete stash layout")
    if layout in ["NORMAL", "QUAD"]:
        size = 24 if layout == "QUAD" else 12
        for i, slot in enumerate(cells):
            if (slot["row"], slot["column"]) != (1+i//size, 1+i%size):
                fail("Stash grid positions out of order")
    result = {"processId": pid, "times": times, "cells": cells, "latest": last}
    if profiles:
        result.update(profiles=codes, profileTimes=extra)
        if details:
            result["details"] = details
    if layout == "GEMS_VISIBLE" and "gemContinuationRow" in obs:
        result["gemContinuationRow"] = obs["gemContinuationRow"]
    return result

def landing_plan(layout, first):
    progress("PLAN", 0, 0)
    start = task.elapsed_milliseconds()
    request = {"layout": layout, "profiles": first["profiles"]}
    if "details" in first:
        request["details"] = first["details"]
    result = action.call(id="poe2/stash-plan", inputs=request)
    elapsed = task.elapsed_milliseconds()-start
    if result["sampling"] != ("CROSS_AND_COLUMNS" if "details" in first else "CROSS"):
        fail("Stash model sampling mismatch")
    size = 24 if layout == "QUAD" else 12
    points, planned, claimed = [], {}, {}
    previous = 0
    for pred in result["origins"]:
        index = pred["index"]
        if index <= previous or index > len(first["cells"]):
            fail("Invalid landing plan order")
        previous = index
        slot = first["cells"][index-1]
        width, height = max(1, pred["width"]), max(1, pred["height"])
        if slot["column"]+width-1 > size or slot["row"]+height-1 > size:
            fail("Landing outside stash grid")
        for y in range(height):
            for x in range(width):
                target = index+y*size+x
                if target in claimed or first["cells"][target-1]["state"] == "EMPTY":
                    fail("Landing conflicts with stash grid")
                claimed[target] = True
        # Native coordinates come exclusively from the measured grid.
        point = {k: slot[k] for k in ["row", "column", "x", "y"]}
        point.update({k: v for k, v in pred.items() if k != "index"})
        points.append(point)
        planned[index] = point
    if len(claimed) != len([s for s in first["cells"] if s["state"] != "EMPTY"]):
        fail("Incomplete stash plan")
    return planned, {"model": result["model"], "sampling": result["sampling"], "points": points, "profileTimes": first["profileTimes"],
                     "inferenceMs": elapsed, "readyMs": task.elapsed_milliseconds()}

def park(footer, planned=False):
    action.call(id="poe2/stash-move", inputs=footer)
    task.sleep(milliseconds=100 if planned else 180)

# Shared stack grammar. Validate grouping before converting, never rewrite sections.
def stack_number(token):
    groups = token.strip(" ").split(",")
    if len(groups) > 1 and (not groups[0] or len(groups[0]) > 3 or any([len(g) != 3 for g in groups[1:]])):
        return 0
    digits = "".join(groups)
    if not digits or len(digits) > 7 or digits.startswith("0") or not all([c in "0123456789" for c in digits.elems()]):
        return 0
    return int(digits)

def stack_values(fraction):
    if fraction == None:
        return None
    parts = fraction.split("/")
    if len(parts) != 2:
        return None
    size, limit = [stack_number(v) for v in parts]
    if not size or size > limit:
        return None
    return (size, limit)

def stack_fraction(sections):
    if len(sections) > 1 and sections[1]:
        line = sections[1][0]
        for prefix in ["堆疊數量:", "Stack Size:"]:
            if line.startswith(prefix):
                return line[len(prefix):]
    return None

def project(entry, result):
    entry["copy"] = result["status"]
    if result["status"] != "FRESH":
        return False
    if "sections" in result:
        item_class, rarity, name = result["fields"]
        fraction = stack_fraction(result["sections"])
        entry.update(sections=result["sections"], fingerprint=result["fingerprint"])
    else:
        item_class, rarity, name, fraction = result["fields"]
        if fraction == "-":
            fraction = None
    entry.update(itemClass=item_class, rarity=rarity, name=name)
    if fraction == None and item_class not in ["可堆疊通貨", "Stackable Currency"]:
        return True
    values = stack_values(fraction)
    if not values:
        if "sections" not in result and fraction != None:
            fail("Invalid stash stack fraction")
        entry.update(unresolved=True, stackIssue="MISSING_STACK" if fraction == None else "INVALID_STACK")
        return False
    size, limit = values
    entry.update(stackSize=size, stackLimit=limit)
    return True

# Only classes with a single base size. Require a fresh header plus
# either a physical page witness or an independent matching ML proposal.
FIXED_EXTENTS = {
    "頭部": (2, 2), "胸甲": (2, 3), "鞋子": (2, 2), "手套": (2, 2),
    "雙手劍": (2, 4), "弓": (2, 4), "戒指": (1, 1), "生命藥劑": (1, 2),
    "珠寶": (1, 1), "匕首": (1, 3), "陷阱": (2, 2), "魔力藥劑": (1, 2),
    "雙手錘": (2, 4), "項鍊": (1, 1), "護符": (1, 1), "輕盾": (2, 2),
    "單手劍": (2, 3), "十字弓": (2, 4), "單手錘": (2, 3), "箭袋": (2, 3),
    "腰帶": (2, 1), "長杖": (1, 4), "權杖": (2, 3), "長矛": (1, 4), "法器": (2, 3),
    "爪": (2, 2), "紋章盾": (2, 3), "鏈錘": (2, 3), "單手斧": (2, 3),
    "細杖": (2, 4), "魔符": (2, 2), "圓盾": (2, 3), "雙手斧": (2, 4),
}

def grid_conflict(entry, slots, covered, width, height):
    row, col = entry["row"], entry["column"]
    gap = None
    for y in range(row, row+height):
        for x in range(col, col+width):
            cell = (y, x)
            if cell not in slots:
                return "OUTSIDE", y, x
            if cell in covered:
                return "COVERED", y, x
            if not gap and slots[cell] == "EMPTY":
                gap = ("EMPTY", y, x)
    return gap

def conflict_message(entry, width, height, conflict, source):
    return "Stash footprint conflicts with grid source=%s origin=R%dC%d size=%dx%d reason=%s cell=R%dC%d" % (
        source, entry["row"], entry["column"], width, height, conflict[0], conflict[1], conflict[2])

def claim(entry, slots, covered, width, height, witness=None, predicted=False):
    row, col = entry["row"], entry["column"]
    conflict = grid_conflict(entry, slots, covered, width, height)
    if conflict:
        fail(conflict_message(entry, width, height, conflict, "CLASS_GRID" if witness else ("ML_GRID" if predicted else "MEASURE")))
    if witness or predicted:
        for y in range(row, row+height):
            for x in range(col, col+width):
                if slots[(y, x)] != "OCCUPIED":
                    return False
    for y in range(row, row+height):
        for x in range(col, col+width):
            covered[(y, x)] = True
    entry.update(width=width, height=height)
    if witness:
        entry["classWitness"] = witness
    if predicted:
        entry["mlExtent"] = True
    return True

def eligible_prediction(point, slots, covered):
    if not point or not point["width"] or not point["height"]:
        return False
    if point["predictedClass"] != "UNKNOWN" and FIXED_EXTENTS.get(point["predictedClass"]) != (point["width"], point["height"]):
        return False
    for y in range(point["row"], point["row"]+point["height"]):
        for x in range(point["column"], point["column"]+point["width"]):
            if (y, x) in covered or slots.get((y, x)) != "OCCUPIED":
                return False
    return True

def hover_time(box, pid, previous):
    if box["processId"] != pid:
        fail("Stash PID changed during hover")
    stamp = box["capturedAt"]
    if not stamp.endswith("Z") or stamp[:-1] <= previous[:-1]:
        fail("Stale stash hover")
    return stamp

def armour_candidate(entry, slots, covered):
    row, col = entry["row"], entry["column"]
    if grid_conflict(entry, slots, covered, 2, 3):
        return False
    for y in [row, row+2]:
        if slots[(y, col)] != "OCCUPIED" or slots[(y, col+1)] != "OCCUPIED":
            return False
    return sorted([slots[(row+1, col)], slots[(row+1, col+1)]]) == ["OCCUPIED", "UNKNOWN"]

def measure(layout, pid, entry, slots, covered, index, copied, previous, detailed_tab, probe_middle, budget, corners):
    row, col = entry["row"], entry["column"]
    width, height = 1, 1
    if layout != "GEMS_VISIBLE":
        # Include the first empty row as a guard. A rectangle cannot
        # extend past it without contradicting the baseline.
        scan_rows = min(4, (24 if layout == "QUAD" else 12)-row+1)
        for dy in range(1, scan_rows):
            if slots[(row+dy, col)] == "EMPTY":
                scan_rows = dy+1
                break
        request = dict(layout=layout, row=row, column=col, scanRows=scan_rows)
        if corners:
            request = dict(layout=layout, row=row, column=col, checkOrigin=True, cornerCheck=True)
        elif probe_middle:
            request = dict(layout=layout, row=row, column=col, checkOrigin=True, probeMiddle=True)
        first_gap = None
        reposition = False
        for attempt in range(2):
            if attempt:
                progress("SETTLE", index, copied, first_gap)
                task.sleep(milliseconds=120)
            box = action.call(id="poe2/stash-footprint", inputs=request)
            previous = hover_time(box, pid, previous)
            width, height = box["width"], box["height"]
            if probe_middle and not first_gap and box.get("middleGap"):
                return False, previous, box["middleGap"]
            if corners and box.get("issue") in ["ABOVE_GUARD", "LEFT_GUARD", "BOTH_GUARDS"]:
                return False, previous, 0
            insufficient = box.get("issue") in ["NO_HIGHLIGHT", "NON_RECTANGULAR"]
            if not attempt:
                reposition = insufficient
            elif reposition and insufficient and budget["left"]:
                args = dict(layout=layout, row=row, column=col, expectedProcessId=pid,
                            after=previous, maxAttempts=min(2, budget["left"]))
                if detailed_tab:
                    args["readOnlyScan"] = True
                recovery = action.call(id="poe2/probe-item-footprint", inputs=args)
                previous = hover_time(recovery, pid, previous)
                budget["left"] -= recovery["attempts"]
                if recovery["result"] == "VERIFIED":
                    width, height = recovery["width"], recovery["height"]
            if first_gap:
                # A zero, growing or still contradictory rectangle cannot clear the conflict.
                if not width or not height or width > first_gap["width"] or height > first_gap["height"]:
                    fail("Stash footprint conflicts with grid first=%s recheck=%dx%d at=%s" % (first_gap, width, height, previous))
            if width and height:
                conflict = grid_conflict(entry, slots, covered, width, height)
                if not conflict:
                    break
                if attempt or not detailed_tab or conflict[0] != "EMPTY":
                    fail("%s layout=%s tab=%d at=%s first=%s" % (
                        conflict_message(entry, width, height, conflict, "MEASURE"), layout, detailed_tab, previous, first_gap))
                first_gap = dict(layout=layout, tab=detailed_tab, row=row, column=col, width=width, height=height,
                                 reason="EMPTY", conflictRow=conflict[1], conflictColumn=conflict[2], capturedAt=previous)
                # Same pointer, full footprint and upper/left origin guards, no second copy.
                if not corners:
                    request = dict(layout=layout, row=row, column=col, checkOrigin=True)
        if not width or not height:
            return False, previous, 0
    return claim(entry, slots, covered, width, height), previous, 0

def copy_slot(point, inputs, index, copied, phase="COPY"):
    progress(phase, index, copied)
    request = dict(point, modifier=inputs["modifier"])
    if inputs.get("itemDetails"):
        return action.call(id="poe2/snapshot-copy", inputs=request)
    return action.call(id="poe2/stash-copy", inputs=request)

def interior_index(layout, entry, slots):
    # Only a physical measurement with no fresh header is eligible.
    row, col = entry["row"], entry["column"]
    bottom, right = row+entry["height"]-1, col+entry["width"]-1
    if (row, col) == (bottom, right) or "classWitness" in entry or "mlExtent" in entry:
        return 0
    for y in range(row, bottom+1):
        for x in range(col, right+1):
            if slots[(y, x)] != "OCCUPIED":
                return 0
    return (bottom-1)*(24 if layout == "QUAD" else 12)+right

def guild_before_hover(inputs, previous, clear):
    if clear:
        park(dict(expectedProcessId=inputs["expectedProcessId"], x=440, y=1136))
    panel = check_grid(inputs["layout"], inputs["expectedProcessId"], previous, inputs["expectedTab"], stash_kind="GUILD")
    return panel["capturedAt"]

def read_interior(layout, pid, entry, dest, index, copied, inputs, previous, corners):
    if inputs.get("stashKind"):
        previous = guild_before_hover(inputs, previous, True)
    progress("INTERIOR_HOVER", index, copied)
    point = {"expectedProcessId": pid, "x": dest["x"], "y": dest["y"]}
    action.call(id="poe2/stash-move", inputs=point)
    # Even with the pointer inside the item, measure from the original
    # top-left. Both the boundaries and the highlight must still agree.
    request = dict(layout=layout, row=entry["row"], column=entry["column"], checkOrigin=True)
    if corners:
        request["cornerCheck"] = True
    box = action.call(id="poe2/stash-footprint", inputs=request)
    stamp = hover_time(box, pid, previous)
    proof = {"originCopy": "NO_UPDATE", "originAt": previous, "index": index,
             "capturedAt": stamp, "status": "UNRESOLVED"}
    entry["interiorProbe"] = proof
    if not box["width"] or not box["height"]:
        return {"status": "NO_UPDATE"}, stamp
    if (box["width"], box["height"]) != (entry["width"], entry["height"]):
        fail("Stash interior footprint changed")
    result = copy_slot(point, inputs, index, copied, "INTERIOR_COPY")
    proof["status"] = result["status"]
    return result, stamp

def data_claim(result, entry, index, size, mask, dimensions, covered, conflicts):
    if result["status"] != "FRESH":
        return False
    kind = result["fields"][0]
    if kind not in dimensions:
        dimensions[kind] = action.call(id="poe2/item-dimensions", inputs=dict(itemClass=kind))
    shape = dimensions[kind]
    if shape["source"] == "MEASURE" or kind in conflicts:
        return False
    area = action.call(id="poe2/stash-coverage", inputs=dict(size=size, index=index,
        width=shape["width"], height=shape["height"], mask="".join(mask)))
    if area["result"] != "CLAIM":
        return False
    for j in area["indices"]:
        covered[((j-1)//size+1, (j-1)%size+1)] = True
    entry.update(width=shape["width"], height=shape["height"], dataExtent=True)
    return True

def main(ctx):
    mode, layout = ctx.inputs["mode"], ctx.inputs["layout"]
    progress("INITIAL", 0, 0)
    grid = layout in ["NORMAL", "QUAD"]
    expected = ctx.inputs.get("expectedTab")
    panel = check_grid(layout, ctx.inputs.get("expectedProcessId"), "", expected, stash_kind=ctx.inputs.get("stashKind")) if grid else None
    if expected and (panel["selected"] != expected["index"] or panel["tabCount"] != expected["count"]):
        fail("Unexpected stash selection")
    detailed_tab = expected["index"] if ctx.inputs.get("itemDetails") else 0
    policy = ctx.inputs.get("extentPolicy")
    ml = policy == "ML_GRID"
    data = policy == "DATA_GRID"
    first = sweep(layout, panel=panel, profiles=ml)
    pid = first["processId"]
    if mode == "ITEMS" and pid != ctx.inputs["expectedProcessId"]:
        fail("Unexpected stash PID")
    if ml:
        planned, plan = landing_plan(layout, first)
    # ITEMS starts with a clear view and an off-grid pointer. Its initial
    # sweep is already the baseline. COPY accepts an arbitrary starting hover.
    moving = mode == "COPY" or (mode == "ITEMS" and any([s["state"] != "EMPTY" for s in first["cells"]]))
    if moving:
        footer = {"expectedProcessId": pid, "x": 440, "y": 1136}
        action.on_failure(id="poe2/stash-move", inputs=footer)
        if mode == "COPY":
            park(footer)
            first = sweep(layout, first)
    cells = []
    occupied, unknown, copied = 0, 0, 0
    covered, probes = {}, 0
    witnesses, conflicts, last_origin = {}, {}, None
    interior_left = ctx.inputs.get("maxInteriorProbes", 0)
    latest = first["latest"]
    slots = {(s["row"], s["column"]): s["state"] for s in first["cells"]} if mode == "ITEMS" else {}
    dimensions = {}
    if data:
        size = 24 if layout == "QUAD" else 12
        mask = [s["state"][0] for s in first["cells"]]
    partial = False
    for i, slot in enumerate(first["cells"]):
        entry = {"row": slot["row"], "column": slot["column"], "state": slot["state"]}
        if slot["state"] == "UNKNOWN":
            unknown += 1
        if slot["state"] == "OCCUPIED":
            occupied += 1
        inspect = mode == "COPY" and slot["state"] == "OCCUPIED"
        if mode == "ITEMS":
            inspect = slot["state"] != "EMPTY" and (slot["row"], slot["column"]) not in covered
            if inspect and probes >= ctx.inputs["maxProbes"]:
                fail("Snapshot probe budget exhausted")
        if inspect:
            if ctx.inputs.get("stashKind"):
                latest = guild_before_hover(ctx.inputs, latest, probes > 0)
            probes += 1
            progress("HOVER", i+1, copied)
            proposal = planned.get(i+1) if ml else None
            # If a tentative rectangle was too large, the verified walk
            # still probes every uncovered origin at its measured centre.
            landing = proposal if proposal else slot
            point = {"expectedProcessId": pid, "x": landing["x"], "y": landing["y"]}
            action.call(id="poe2/stash-move", inputs=point)
            result = None
            resolved = mode != "ITEMS"
            corners = False
            if data:
                # Preserve the original settle for short moves and uncertain
                # shapes. The guarded clipboard call checks the cursor again.
                near = layout == "QUAD" and last_origin and max(abs(slot["row"]-last_origin[0]), abs(slot["column"]-last_origin[1])) <= 1
                last_origin = (slot["row"],slot["column"])
                task.sleep(milliseconds=140 if near or slot["state"] == "UNKNOWN" or ctx.inputs.get("stashKind") else 90)
                result = copy_slot(point, ctx.inputs, i+1, copied)
                resolved = data_claim(result, entry, i+1, size, mask, dimensions, covered, conflicts)
                progress("DATA_GRID" if resolved else "MEASURE", i+1, copied)
            elif policy:
                # Always confirm the new hover before a short quad step.
                adjacent = layout == "QUAD" and last_origin == (slot["row"], slot["column"]-1)
                last_origin = (slot["row"], slot["column"])
                # An oversized prediction can leave later origins without a
                # proposal. Only a measured singleton can witness these cells.
                use_class = not ml or (not proposal and layout == "NORMAL" and slot["state"] == "OCCUPIED")
                can_copy_first = bool(witnesses) if use_class else eligible_prediction(proposal, slots, covered)
                if can_copy_first and not adjacent:
                    if ml and use_class:
                        task.sleep(milliseconds=140)
                    elif ml and proposal["width"] == 1 and proposal["height"] == 1:
                        task.sleep(milliseconds=140 if layout == "QUAD" else 90)
                    else:
                        task.sleep(milliseconds=60)
                    result = copy_slot(point, ctx.inputs, i+1, copied)
                    if result["status"] == "FRESH":
                        kind = result["fields"][0]
                        if kind in conflicts:
                            # This page no longer supports fixed-size inference for this class.
                            resolved = False
                        elif use_class and kind in witnesses:
                            width, height = FIXED_EXTENTS[kind]
                            resolved = claim(entry, slots, covered, width, height, witnesses[kind])
                        elif not use_class and proposal["predictedClass"] in [kind, "UNKNOWN"] and FIXED_EXTENTS.get(kind) == (proposal["width"], proposal["height"]):
                            resolved = claim(entry, slots, covered, proposal["width"], proposal["height"], predicted=True)
                phase = policy if resolved else "MEASURE"
                if resolved and use_class:
                    phase = "CLASS_GRID"
                elif resolved and proposal["predictedClass"] == "UNKNOWN":
                    phase = "ML_SIZE"
                progress(phase, i+1, copied)
            elif mode == "COPY" or layout == "GEMS_VISIBLE":
                task.sleep(milliseconds=140)
            if not resolved:
                probe_middle = (ml and detailed_tab and layout == "NORMAL" and "胸甲" not in conflicts and
                                armour_candidate(entry, slots, covered))
                # A missing header cannot validate a proposed size. Dense art
                # can hide a whole end cell, so measure both outer corners
                # before marking a smaller solid fragment as a separate item.
                corners = data or bool(ml and detailed_tab and not probe_middle and result and result["status"] == "NO_UPDATE")
                budget = {"left": ctx.inputs["maxProbes"]-probes}
                resolved, latest, gap = measure(layout, pid, entry, slots, covered, i+1, copied, latest, detailed_tab, probe_middle, budget, corners)
                probes = ctx.inputs["maxProbes"]-budget["left"]
                if gap and slots[(slot["row"]+1, slot["column"]+gap-1)] == "OCCUPIED":
                    # Occupancy and hover may be obscured on opposite sides.
                    # Never replay an earlier copy made for a smaller proposal.
                    if result == None:
                        result = copy_slot(point, ctx.inputs, i+1, copied)
                    if result["status"] == "FRESH" and result["fields"][0] == "胸甲" and FIXED_EXTENTS["胸甲"] == (2, 3):
                        resolved = claim(entry, slots, covered, 2, 3)
                        progress("ARMOUR_GAP", i+1, copied)
            if data and resolved:
                for y in range(entry["height"]):
                    for x in range(entry["width"]):
                        mask[i+y*size+x] = "C"
            if not resolved:
                if data:
                    project(entry, result)
                    if result["status"] == "FRESH":
                        copied += 1
                entry["unresolved"] = True
                partial = True
            else:
                if result == None:
                    result = copy_slot(point, ctx.inputs, i+1, copied)
                if interior_left and result["status"] == "NO_UPDATE" and probes < ctx.inputs["maxProbes"]:
                    index = interior_index(layout, entry, slots)
                    if index:
                        dest = first["cells"][index-1]
                        probes += 1
                        interior_left -= 1
                        result, latest = read_interior(layout, pid, entry, dest, index, copied, ctx.inputs, latest, corners)
                        last_origin = (dest["row"], dest["column"])
                if not project(entry, result):
                    partial = True
                if result["status"] == "FRESH":
                    if policy and "dataExtent" not in entry and "classWitness" not in entry and "mlExtent" not in entry:
                        kind = entry["itemClass"]
                        if kind in FIXED_EXTENTS:
                            if (entry["width"], entry["height"]) != FIXED_EXTENTS[kind]:
                                if not ctx.inputs.get("itemDetails"):
                                    fail("Stash class extent mismatch")
                                # Keep the measured region covered to avoid probing it again.
                                # Neither dimension pair establishes an actionable item.
                                expected_w, expected_h = FIXED_EXTENTS[kind]
                                conflict = dict(measuredRow=entry["row"], measuredColumn=entry["column"],
                                                measuredWidth=entry["width"], measuredHeight=entry["height"],
                                                expectedWidth=expected_w, expectedHeight=expected_h, measuredAt=latest)
                                entry.update(unresolved=True, extentConflict=dict(conflict, source="MEASURE"))
                                conflicts[kind] = conflict
                                witnesses.pop(kind, None)
                                partial = True
                            elif kind not in conflicts and (not ml or (slot["state"] == "OCCUPIED" and FIXED_EXTENTS[kind] == (1, 1))):
                                witnesses[kind] = i+1
                    copied += 1
        cells.append(entry)
    if moving:
        park(footer, planned=ml or (data and not ctx.inputs.get("stashKind")))
        action.clear_on_failure()
    elif not ml:
        task.sleep(milliseconds=100)
    progress("VERIFY", len(cells), copied)
    last = sweep(layout, first)
    if last["times"][0][:-1] <= latest[:-1]:
        fail("Stale stash verification after hover")
    if last["cells"] != first["cells"] or last.get("gemContinuationRow") != first.get("gemContinuationRow"):
        if ctx.inputs.get("stashKind") != "GUILD":
            fail("Stash occupancy changed")
        # Only state drift on the same physical grid is recoverable.
        if len(first["cells"]) != len(last["cells"]):
            fail("Stash grid size changed")
        for old, new in zip(first["cells"], last["cells"]):
            if (old["row"], old["column"], old["x"], old["y"]) != (new["row"], new["column"], new["x"], new["y"]):
                fail("Stash grid geometry changed")
        verified = check_grid(layout, pid, last["times"][-1], expected, panel, "GUILD")
        progress("OCCUPANCY_CHANGED", len(cells), copied)
        return dict(schemaVersion=2, mode=mode, layout=layout, processId=pid, source="resident-wgc",
                    result="PARTIAL", reason="OCCUPANCY_CHANGED", probes=probes,
                    times=first["times"], verifiedTimes=last["times"], elapsedMs=task.elapsed_milliseconds(),
                    verifiedGrid={k: verified[k] for k in ["selected", "tabCount", "capturedAt", "stashKind"]})
    if grid:
        verified = check_grid(layout, pid, last["times"][-1], expected, panel, ctx.inputs.get("stashKind"))
    if conflicts:
        # Earlier predictions relying on a contradicted class are uncertain too.
        for cell in cells:
            conflict = conflicts.get(cell.get("itemClass"))
            if conflict and ("mlExtent" in cell or "classWitness" in cell or "dataExtent" in cell):
                source = "DATA_GRID" if "dataExtent" in cell else ("ML_GRID" if "mlExtent" in cell else "CLASS_GRID")
                cell.update(unresolved=True, extentConflict=dict(conflict, source=source))
    result = "PARTIAL" if partial or (unknown and mode != "ITEMS") else "COMPLETE"
    progress(result, len(cells), copied)
    report = {"schemaVersion": 2, "mode": mode, "layout": layout, "processId": pid,
              "result": result, "source": "resident-wgc", "times": first["times"],
              "verifiedTimes": last["times"], "cells": cells, "occupied": occupied,
              "empty": len(cells)-occupied-unknown, "unknown": unknown, "copied": copied,
              "elapsedMs": task.elapsed_milliseconds()}
    if policy:
        report["extentPolicy"] = policy
    if data:
        report["probes"] = probes
    if ml:
        report["landingPlan"] = plan
    if "gemContinuationRow" in first:
        report["gemContinuationRow"] = first["gemContinuationRow"]
    if grid:
        report["verifiedGrid"] = {k: verified[k] for k in ["selected", "tabCount", "capturedAt"]}
    if ctx.inputs.get("stashKind"):
        report["verifiedGrid"]["stashKind"] = verified["stashKind"]
    return report
