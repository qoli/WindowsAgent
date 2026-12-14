def progress(phase, index, copied):
    elapsed = task.elapsed_milliseconds()
    if elapsed >= 210000:
        fail("Stash scan deadline")
    stream.emit(type="action.stash.scan", payload={
        "phase": phase, "index": index, "copied": copied, "elapsedMs": elapsed,
    })

def check_grid(layout, pid, after, previous=None):
    # One owner for tab geometry, shared with the all-tabs navigator.
    panel = action.call(id="poe2/snapshot-panel", inputs={"verifyLayout": layout})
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

def sweep(layout, previous=None, panel=None):
    parts = ["QUAD_TOP", "QUAD_BOTTOM"] if layout == "QUAD" else [layout]
    pid = previous["processId"] if previous else panel["processId"] if panel else None
    last = previous["times"][-1] if previous else panel["capturedAt"] if panel else None
    cells, times = [], []
    for part in parts:
        obs = action.call(id="poe2/stash-grid", inputs={"layout": part})
        if pid and obs["processId"] != pid:
            fail("Stash PID changed")
        pid = obs["processId"]
        stamps = obs["times"]
        if len(stamps) != 1 or not stamps[0].endswith("Z") or (last and last[:-1] >= stamps[0][:-1]):
            fail("Stale stash sweep")
        last = stamps[0]
        cells.extend(obs["cells"])
        times.extend(stamps)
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
    result = {"processId": pid, "times": times, "cells": cells}
    if layout == "GEMS_VISIBLE" and "gemContinuationRow" in obs:
        result["gemContinuationRow"] = obs["gemContinuationRow"]
    return result

def park(footer):
    action.call(id="poe2/stash-move", inputs=footer)
    task.sleep(milliseconds=180)

def project(entry, result):
    entry["copy"] = result["status"]
    if result["status"] != "FRESH":
        return False
    item_class, rarity, name, fraction = result["fields"]
    entry.update(itemClass=item_class, rarity=rarity, name=name)
    if fraction == "-":
        return item_class not in ["可堆疊通貨", "Stackable Currency"]
    numerator, denominator = fraction.split("/")
    size, limit = int(numerator.strip()), int(denominator.strip())
    if size < 1 or size > limit:
        fail("Invalid stash stack fraction")
    entry.update(stackSize=size, stackLimit=limit)
    return True

def measure(layout, pid, entry, slots, covered, index, copied):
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
        previous = ""
        for attempt in range(2):
            if attempt:
                progress("SETTLE", index, copied)
                task.sleep(milliseconds=120)
            box = action.call(id="poe2/stash-footprint", inputs={
                "layout": layout, "row": row, "column": col, "scanRows": scan_rows,
            })
            if box["processId"] != pid:
                fail("Stash PID changed during hover")
            stamp = box["capturedAt"]
            if not stamp.endswith("Z") or (previous and stamp[:-1] <= previous[:-1]):
                fail("Stale stash hover")
            previous = stamp
            width, height = box["width"], box["height"]
            if width and height:
                break
        if not width or not height:
            return False
    for y in range(row, row+height):
        for x in range(col, col+width):
            cell = (y, x)
            if cell in covered or slots.get(cell, "EMPTY") == "EMPTY":
                fail("Stash footprint conflicts with grid")
            covered[cell] = True
    entry.update(width=width, height=height)
    return True

def main(ctx):
    mode, layout = ctx.inputs["mode"], ctx.inputs["layout"]
    progress("INITIAL", 0, 0)
    grid = layout in ["NORMAL", "QUAD"]
    panel = check_grid(layout, ctx.inputs.get("expectedProcessId"), "") if grid else None
    expected = ctx.inputs.get("expectedTab")
    if expected and (panel["selected"] != expected["index"] or panel["tabCount"] != expected["count"]):
        fail("Unexpected stash selection")
    first = sweep(layout, panel=panel)
    pid = first["processId"]
    if mode == "ITEMS" and pid != ctx.inputs["expectedProcessId"]:
        fail("Unexpected stash PID")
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
    slots = {(s["row"], s["column"]): s["state"] for s in first["cells"]} if mode == "ITEMS" else {}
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
            probes += 1
            progress("HOVER", i+1, copied)
            point = {"expectedProcessId": pid, "x": slot["x"], "y": slot["y"]}
            action.call(id="poe2/stash-move", inputs=point)
            task.sleep(milliseconds=140 if mode == "COPY" else 60 if layout == "GEMS_VISIBLE" else 45)
            if mode == "ITEMS" and not measure(layout, pid, entry, slots, covered, i+1, copied):
                entry["unresolved"] = True
                partial = True
            else:
                progress("COPY", i+1, copied)
                result = action.call(id="poe2/stash-copy", inputs=dict(point, modifier=ctx.inputs["modifier"]))
                if not project(entry, result):
                    partial = True
                if result["status"] == "FRESH":
                    copied += 1
        cells.append(entry)
    if moving:
        park(footer)
        action.clear_on_failure()
    else:
        task.sleep(milliseconds=100)
    progress("VERIFY", len(cells), copied)
    last = sweep(layout, first)
    if last["cells"] != first["cells"] or last.get("gemContinuationRow") != first.get("gemContinuationRow"):
        fail("Stash occupancy changed")
    if grid:
        verified = check_grid(layout, pid, last["times"][-1], panel)
    result = "PARTIAL" if partial or (unknown and mode != "ITEMS") else "COMPLETE"
    progress(result, len(cells), copied)
    report = {"schemaVersion": 2, "mode": mode, "layout": layout, "processId": pid,
              "result": result, "source": "resident-wgc", "times": first["times"],
              "verifiedTimes": last["times"], "cells": cells, "occupied": occupied,
              "empty": len(cells)-occupied-unknown, "unknown": unknown, "copied": copied,
              "elapsedMs": task.elapsed_milliseconds()}
    if "gemContinuationRow" in first:
        report["gemContinuationRow"] = first["gemContinuationRow"]
    if grid:
        report["verifiedGrid"] = {k: verified[k] for k in ["selected", "tabCount", "capturedAt"]}
    return report
