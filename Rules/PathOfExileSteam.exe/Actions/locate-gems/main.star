CLASSES = {"SKILL": "未切割的技能寶石", "SUPPORT": "未切割的輔助寶石", "SPIRIT": "未切割的精魂寶石"}

def header(gem):
    if gem["kind"] == "CUT_SUPPORT":
        return ["輔助寶石", "寶石", gem["name"]]
    kind = CLASSES[gem["kind"]]
    return [kind, "通貨", "%s（等級 %d）" % (kind, gem["level"])]


def deadline():
    if task.elapsed_milliseconds() >= 600000:
        fail("LOCATE_DEADLINE")

def event(s, phase):
    deadline()
    stream.emit(type="action.poe2.locate-gems", payload=dict(
        phase=phase, matched=len(s["found"]), capturedAt=s["at"]))

def total(s):
    deadline()
    obs = action.call(id="poe2/gem-window", inputs=dict(mode="COUNT", expectedProcessId=s["pid"], after=s["at"]))
    deadline()
    if obs["count"] != s["count"]:
        fail("LOCATE_FOOTER_CHANGED")
    s["at"] = obs["at"]

def window(s, direction="READ", previous=None):
    event(s, direction)
    args = dict(expectedProcessId=s["pid"], tabIndex=s["index"], tabCount=s["tabs"],
                after=s["at"], mode=direction)
    if previous:
        args["previous"] = {k: previous[k] for k in ["thumb", "rows", "states", "stop"]}
    obs = action.call(id="poe2/gem-window", inputs=args)
    deadline()
    if obs["unknown"]:
        fail("LOCATE_UNCERTAIN")
    s["at"] = obs["at"]
    return obs

def same(a, b):
    return all([a[k] == b[k] for k in ["thumb", "rows", "states", "stop"]])

def top(s, view):
    for _ in range(64):
        if view["stop"] not in ["MIDDLE", "BOTTOM"]:
            break
        view = window(s, "UP", view)
    if view["stop"] not in ["TOP", "OTHER"] or view["rows"][0] != 322:
        fail("LOCATE_TOP")
    return dict(view, overlap=0)

def probe(s, row, col, y, group):
    point = dict(expectedProcessId=s["pid"], x=72+64*col, y=y, gemViewport=True)
    deadline()
    action.call(id="poe2/stash-move", inputs=point)
    task.sleep(milliseconds=140)
    deadline()
    copy = action.call(id="poe2/stash-copy", inputs=dict(point, modifier=s["modifier"]))
    deadline()
    if copy["status"] != "FRESH":
        s["unread"] += 1
        return
    for i, gem in enumerate(s["requests"]):
        if i not in s["found"] and copy["fields"] == header(gem)+["-"]:
            s["found"][i] = dict(gem, sourceRow=row, sourceColumn=col+1, group=group)
            event(s, "MATCH")
            break

def inspect(s, view):
    # Record global row occupancy and group boundaries, including every
    # continuation after a full row. Never infer kind from other cells.
    copied = False
    for r in range(view["overlap"], len(view["rows"])):
        n = len([v for v in view["states"][r] if v == "OCCUPIED"])
        if not n or len(s["lines"]) >= 64 or s["seen"]+n > s["count"]:
            fail("LOCATE_GEOMETRY")
        s["seen"] += n
        wrap = r > 0 and view["rows"][r]-view["rows"][r-1] < 106
        if wrap:
            s["groups"][-1] += n
        else:
            s["groups"].append(n)
        s["lines"].append((n, wrap))
        for col in range(n):
            if len(s["found"]) == len(s["requests"]):
                break
            if not copied:
                action.on_failure(id="poe2/stash-move", inputs=s["park"])
                copied = True
            probe(s, len(s["lines"]), col, view["rows"][r], len(s["groups"]))
    if copied:
        deadline()
        action.call(id="poe2/stash-move", inputs=s["park"])
        task.sleep(milliseconds=180)
        action.clear_on_failure()
    checked = window(s)
    if not same(view, checked):
        fail("LOCATE_VIEW_CHANGED")
    return checked

def verify_lines(s, view, first):
    if first < 0 or first+len(view["rows"]) > len(s["lines"]):
        fail("LOCATE_POSITION")
    for r, y in enumerate(view["rows"]):
        n, wrap = s["lines"][first+r]
        if view["states"][r] != ["OCCUPIED"]*n+["EMPTY"]*(12-n):
            fail("LOCATE_VIEW_CHANGED")
        if r and (y-view["rows"][r-1] < 106) != wrap:
            fail("LOCATE_GROUP_CHANGED")

def traverse(s, initial):
    current = inspect(s, initial)
    for _ in range(64):
        if current["stop"] in ["BOTTOM", "OTHER"]:
            break
        current = inspect(s, window(s, "DOWN", current))
    if current["stop"] not in ["BOTTOM", "OTHER"] or s["seen"] != s["count"]:
        fail("LOCATE_INCOMPLETE")
    first = len(s["lines"])-len(current["rows"])
    for _ in range(64):
        if current["stop"] in ["TOP", "OTHER"]:
            break
        current = window(s, "UP", current)
        first -= len(current["rows"])-current["overlap"]
        verify_lines(s, current, first)
    if first or not same(initial, current):
        fail("LOCATE_RESTORE")
    event(s, "RESTORED")
    return current

def focus(s, view, item):
    first = 0
    row = item["sourceRow"]-1
    for _ in range(64):
        if first <= row and row < first+len(view["rows"]):
            event(s, "FOCUS")
            return dict(x=72+64*(item["sourceColumn"]-1), y=view["rows"][row-first])
        if view["stop"] not in ["TOP", "MIDDLE"]:
            break
        new = window(s, "DOWN", view)
        first += len(view["rows"])-new["overlap"]
        verify_lines(s, new, first)
        view = new
    fail("LOCATE_POSITION")

def main(ctx):
    a = ctx.inputs
    pid = a["expectedProcessId"]
    tab = dict(index=a["tabIndex"], count=a["tabCount"])
    deadline()
    p = action.call(id="poe2/snapshot-panel", inputs=dict(expectedTab=tab, verifyLayout="GEMS_VISIBLE", gemViewport=True))
    if (p["panel"] != "STASH" or p["layout"] != "GEMS_VISIBLE" or p["inputMode"] != "KEYBOARD" or
        p["processId"] != pid or p["selected"] != tab["index"] or p["tabCount"] != tab["count"]):
        fail("LOCATE_SELECTION")
    if not p["capturedAt"].endswith("Z") or p["capturedAt"][:-1] <= a.get("after", "")[:-1]:
        fail("LOCATE_STALE")
    s = dict(pid=pid, index=tab["index"], tabs=tab["count"], at=p["capturedAt"], count=a["expectedCount"],
             requests=a.get("gems", []), modifier=a.get("modifier"), unread=0, found={}, lines=[], groups=[], seen=0,
             park=dict(expectedProcessId=pid, x=440, y=1136))
    deadline()
    action.call(id="poe2/stash-move", inputs=s["park"])
    task.sleep(milliseconds=180)
    total(s)
    initial = window(s)
    if a["mode"] != "AUDIT" and initial["stop"] not in ["TOP", "OTHER"]:
        fail("LOCATE_TOP")
    first = traverse(s, top(s, initial))
    total(s)
    if len(s["requests"]) != len(s["found"]):
        fail("LOCATE_UNRESOLVED" if s["unread"] else "LOCATE_MISSING")
    items = [s["found"][i] for i in range(len(s["requests"]))]
    result = dict(mode=a["mode"], processId=pid, source="resident-wgc", tabIndex=s["index"],
                  tabCount=s["tabs"], groups=s["groups"], count=s["count"], unread=s["unread"], items=items)
    checked = window(s)
    if not same(first, checked):
        fail("LOCATE_VIEW_CHANGED")
    if a["mode"] == "FOCUS":
        result["focus"] = focus(s, checked, items[0])
    deadline()
    return dict(result, verifiedAt=s["at"])
