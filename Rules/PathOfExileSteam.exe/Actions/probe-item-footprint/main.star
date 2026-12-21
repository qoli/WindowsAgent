def move(pid, x, y):
    observed = action.call(id="poe2/stash-move", inputs=dict(expectedProcessId=pid, x=x, y=y))
    if (observed["observedX"], observed["observedY"]) != (x, y):
        fail("PROBE_CURSOR_CHANGED")
    task.sleep(milliseconds=120)

def main(ctx):
    a = ctx.inputs
    row, col, pid = a["row"], a["column"], a["expectedProcessId"]
    n = 24 if a["layout"] == "QUAD" else 12
    if max(row, col) > n:
        fail("PROBE_OUTSIDE_GRID")
    pitch = 840//n
    x, y = 22+(col-1)*pitch, 168+(row-1)*pitch
    inset = pitch//7
    previous = a["after"]
    points = [("LOWER_LEFT", inset, pitch-inset), ("UPPER_RIGHT", pitch-inset-1, inset)]
    for i in range(a["maxAttempts"]):
        landing, dx, dy = points[i]
        attemptStartMs = task.elapsed_milliseconds()
        move(pid, x+dx, y+dy)
        box = action.call(id="poe2/stash-footprint", inputs=dict(
            layout=a["layout"], row=row, column=col, checkOrigin=True, cornerCheck=True))
        stamp = box["capturedAt"]
        if box["processId"] != pid or not stamp.endswith("Z") or stamp[:-1] <= previous[:-1]:
            fail("PROBE_STALE_OR_FOREIGN")
        previous = stamp
        w, h = box["width"], box["height"]
        issue = box.get("issue", "")
        stream.emit(type="action.poe2.probe-item-footprint", payload=dict(
            landing=landing, row=row, column=col, capturedAt=stamp, issue=issue))
        if w and h and not issue and col+w-1 <= n and row+h-1 <= n:
            break
        if (a.get("readOnlyScan") and not w and not h and
            issue in ["ABOVE_GUARD", "LEFT_GUARD", "BOTH_GUARDS"]):
            # Never re-land past an origin guard. Zero area stays unresolved.
            break
        if w or h or issue not in ["NO_HIGHLIGHT", "NON_RECTANGULAR"]:
            fail("PROBE_CONFLICT: %s" % issue)
    move(pid, x+1+pitch//2, y+(pitch+1)//2)
    return dict(processId=pid, capturedAt=previous, width=w, height=h, attempts=i+1, attemptStartMs=attemptStartMs,
                result="VERIFIED" if w else "UNRESOLVED")
