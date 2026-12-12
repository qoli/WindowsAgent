def progress(phase, index, copied):
    elapsed = task.elapsed_milliseconds()
    if elapsed >= 210000:
        fail("Stash scan deadline")
    stream.emit(type="action.stash.scan", payload={
        "phase": phase, "index": index, "copied": copied, "elapsedMs": elapsed,
    })

def sweep(layout, previous=None):
    parts = ["QUAD_TOP", "QUAD_BOTTOM"] if layout == "QUAD" else [layout]
    pid = previous["processId"] if previous else None
    last = previous["times"][-1] if previous else None
    cells, times = [], []
    for part in parts:
        obs = action.call(id="poe2/stash-grid", inputs={"layout": part})
        if pid and obs["processId"] != pid:
            fail("Stash PID changed")
        pid = obs["processId"]
        stamps = obs["times"]
        if last and (not last.endswith("Z") or not stamps[0].endswith("Z") or last[:-1] >= stamps[0][:-1]):
            fail("Stale stash sweep")
        last = stamps[-1]
        cells.extend(obs["cells"])
        times.extend(stamps)
    expected = {"NORMAL": 144, "QUAD": 576, "CURRENCY": 51, "GEMS_FIRST_ROW": 12}
    if len(cells) != expected[layout]:
        fail("Incomplete stash layout")
    return {"processId": pid, "times": times, "cells": cells}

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

def main(ctx):
    mode, layout = ctx.inputs["mode"], ctx.inputs["layout"]
    progress("INITIAL", 0, 0)
    first = sweep(layout)
    pid = first["processId"]
    if mode == "COPY":
        footer = {"expectedProcessId": pid, "x": 440, "y": 1136}
        action.on_failure(id="poe2/stash-move", inputs=footer)
        park(footer)
        first = sweep(layout, first)
    cells = []
    occupied, unknown, copied = 0, 0, 0
    partial = False
    for i, slot in enumerate(first["cells"]):
        entry = {"row": slot["row"], "column": slot["column"], "state": slot["state"]}
        if slot["state"] == "UNKNOWN":
            unknown += 1
        if slot["state"] == "OCCUPIED":
            occupied += 1
            if mode == "COPY":
                progress("HOVER", i+1, copied)
                point = {"expectedProcessId": pid, "x": slot["x"], "y": slot["y"]}
                action.call(id="poe2/stash-move", inputs=point)
                task.sleep(milliseconds=140)
                progress("COPY", i+1, copied)
                result = action.call(id="poe2/stash-copy", inputs=dict(point, modifier=ctx.inputs["modifier"]))
                if not project(entry, result):
                    partial = True
                if result["status"] == "FRESH":
                    copied += 1
        cells.append(entry)
    if mode == "COPY":
        park(footer)
        action.clear_on_failure()
    else:
        task.sleep(milliseconds=100)
    progress("VERIFY", len(cells), copied)
    last = sweep(layout, first)
    if last["cells"] != first["cells"]:
        fail("Stash occupancy changed")
    result = "PARTIAL" if partial or unknown else "COMPLETE"
    progress(result, len(cells), copied)
    return {"schemaVersion": 1, "mode": mode, "layout": layout, "processId": pid,
            "result": result, "source": "resident-wgc", "times": first["times"],
            "verifiedTimes": last["times"], "cells": cells, "occupied": occupied,
            "empty": len(cells)-occupied-unknown, "unknown": unknown, "copied": copied,
            "elapsedMs": task.elapsed_milliseconds()}
