X = [1731, 1801, 1871, 1942, 2012, 2082, 2152, 2222, 2293, 2363, 2433, 2503]
Y = [823, 893, 963, 1033, 1103]

def progress(phase, index, copied):
    elapsed = task.elapsed_milliseconds()
    if elapsed >= 60000:
        fail("Inventory scan deadline")
    stream.emit(type="action.inventory.scan", payload={
        "phase": phase, "index": index, "copied": copied, "elapsedMs": elapsed,
    })

def sweep(layout, previous=None):
    args = dict(layout=layout)
    if previous:
        args.update(expectedProcessId=previous["processId"], after=previous["times"][-1])
    obs = action.call(id="poe2/inventory-grid", inputs=args)
    if previous:
        if obs["processId"] != previous["processId"]:
            fail("Inventory PID changed")
        a, b = previous["times"][-1], obs["times"][0]
        if not a.endswith("Z") or not b.endswith("Z") or a[:-1] >= b[:-1]:
            fail("Stale inventory sweep")
    return obs

def park(where):
    action.call(id="poe2/inventory-move", inputs=where)
    task.sleep(milliseconds=180)

def main(ctx):
    mode, layout = ctx.inputs["mode"], ctx.inputs["layout"]
    pad = layout == "CONTROLLER"
    progress("INITIAL", 0, 0)
    first = sweep(layout)
    pid = first["processId"]
    if mode == "COPY":
        footer = {"expectedProcessId": pid, "x": 2170, "y": 1258 if pad else 1170}
        action.on_failure(id="poe2/inventory-move", inputs=footer)
        park(footer)
        first = sweep(layout, first)
    cells = []
    occupied, unknown, copied = 0, 0, 0
    for i, state in enumerate(first["cells"]):
        row, col = i // 12, i % 12
        entry = {"row": row+1, "column": col+1, "state": state}
        if state == "UNKNOWN":
            unknown += 1
        if state == "OCCUPIED":
            occupied += 1
            if mode == "COPY":
                progress("HOVER", i+1, copied)
                point = {"expectedProcessId": pid, "x": X[col] - (16 if pad else 0), "y": Y[row] + (88 if pad else 0)}
                action.call(id="poe2/inventory-move", inputs=point)
                task.sleep(milliseconds=140)
                progress("COPY", i+1, copied)
                result = action.call(id="poe2/inventory-copy", inputs=dict(point, modifier=ctx.inputs["modifier"]))
                entry["copy"] = result["status"]
                if result["status"] == "FRESH":
                    copied += 1
                    entry["itemClass"], entry["rarity"], entry["name"] = result["fields"]
        cells.append(entry)
    if mode == "COPY":
        park(footer)
        action.clear_on_failure()
    else:
        task.sleep(milliseconds=100)
    progress("VERIFY", 60, copied)
    last = sweep(layout, first)
    if last["cells"] != first["cells"]:
        fail("Inventory occupancy changed")
    partial = unknown > 0 or (mode == "COPY" and copied != occupied)
    progress("PARTIAL" if partial else "COMPLETE", 60, copied)
    return {"schemaVersion": 1, "mode": mode, "layout": layout, "processId": pid,
            "result": "PARTIAL" if partial else "COMPLETE", "source": first["source"],
            "times": first["times"], "verifiedTimes": last["times"], "cells": cells,
            "occupied": occupied, "empty": 60-occupied-unknown, "unknown": unknown,
            "copied": copied, "elapsedMs": task.elapsed_milliseconds()}
