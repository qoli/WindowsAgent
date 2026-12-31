"""Collect reviewed visible settings and submit one personal stash stream."""
import json
import os
import sys
from pathlib import Path

from poe2_evidence import StateError, fields, number, read_input, require

ACTION = "poe2/stash-organize"
CATEGORIES = set("Currency Delirium Essence Fragment Waystone Breach Unique Flask Gem Augment Expedition Ritual Abyss Relics".split())


def load_private(path):
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW), "rb") as f:
        return read_input(f, limit=32 << 20)


def capture_settings(request):
    """Use reviewed checkbox centres from matched, immutable native captures."""
    import hashlib
    import io
    from PIL import Image
    fields(request, ["global", "pages", "tabCount", "matches"])
    require(number(request["tabCount"], 1, 24), "TAB_COUNT")
    bound = set()
    tabs = [[] for _ in range(request["tabCount"])]
    categories = "Currency Delirium Essence Fragment Waystone Breach Unique Flask Gem Augment Expedition Ritual Abyss Relics".split()

    def image(path):
        cap = load_private(path)
        raw = Path(cap["image_path"]).read_bytes()
        require(cap["foreground"]["executable_name"] == cap["rule"]["id"] == "PathOfExileSteam.exe"
                and cap["rule"]["status"] == "matched" and cap["rule"]["schemaVersion"] == 7
                and hashlib.sha256(raw).hexdigest() == cap["sha256"], "SETTINGS_CAPTURE")
        bound.add((cap["foreground"]["process_id"], cap["rule"]["generation"]))
        require(len(bound) == 1, "SETTINGS_CHANGED")
        im = Image.open(io.BytesIO(raw))
        require(im.size == (2560, 1440), "PROFILE")
        return im.convert("RGB")

    def mark(im, x, y):
        require(number(x, 3, 2557) and number(y, 3, 1437))
        pixels = list(im.crop((x-3, y-3, x+3, y+3)).getdata())
        if sum(r >= 155 and g >= 145 and r-b >= 20 for r, g, b in pixels) >= 24:
            return "ON"
        if sum(90 <= r < 155 and 85 <= g < 145 and r-b >= 12 for r, g, b in pixels) >= 23:
            return "OTHER"
        if sum(max(rgb) < 100 for rgb in pixels) >= 30:
            return "OFF"
        raise StateError("SETTINGS_UNKNOWN")

    im = image(request["global"])
    flags = [mark(im, 1273, y) for y in (44, 96)]
    require("OTHER" not in flags, "GLOBAL_UNKNOWN")
    expected, assigned, seen = None, set(), set()
    for page in request["pages"]:
        fields(page, ["capture", "tab", "x", "y", "grid"])
        idx = page["tab"]
        require(number(idx, 1, len(tabs)) and idx not in seen, "TAB_INDEX")
        seen.add(idx)
        im = image(page["capture"])
        full = page["grid"] == "ALL"
        require(full or page["grid"] in CATEGORIES, "GRID")
        active = set()
        for j, name in enumerate(categories if full else [page["grid"]]):
            state = mark(im, page["x"] + 269*(j % 3), page["y"] + 55*(j // 3))
            if state != "OFF":
                active.add(name)
            if state == "ON":
                require(name not in assigned, "DUPLICATE_OWNER")
                assigned.add(name)
                tabs[idx-1].append(name)
        if full:
            require(expected is None or active == expected, "SETTINGS_CHANGED")
            expected = active
    require(expected is not None and expected == assigned, "SETTINGS_INCOMPLETE")
    return dict(enabled=flags[0] == "ON", autoNavigate=flags[1] == "ON",
                tabs=tabs, matches=request["matches"])


def settings(data):
    fields(data, ["enabled", "autoNavigate", "tabs", "matches"])
    require(type(data["enabled"]) is bool and type(data["autoNavigate"]) is bool)
    tabs = data["tabs"]
    require(isinstance(tabs, list) and 1 <= len(tabs) <= 24)
    routes = {}
    for index, checked in enumerate(tabs, 1):
        require(isinstance(checked, list), "UNREVIEWED_TAB")
        for category in checked:
            require(category in CATEGORIES and category not in routes, "INVALID_AFFINITY")
            routes[category] = index
    matches = data["matches"]
    require(isinstance(matches, list) and len(matches) <= 256)
    for match in matches:
        fields(match, ["metadataKey", "rarity", "category"])
        require(match["category"] in CATEGORIES and match["rarity"] in
                ("ANY", "NORMAL", "MAGIC", "RARE", "UNIQUE"))
        key = match["metadataKey"]
        require(isinstance(key, str) and 0 < len(key) <= 200 and not key.startswith("QuestItems/"))
    return dict(enabled=data["enabled"], autoNavigate=data["autoNavigate"],
                tabCount=len(tabs), matches=matches,
                routes=[dict(category=k, tab=v) for k, v in routes.items()])


def history_mask(tab):
    n = {"QUAD": 24, "NORMAL": 12}[tab["layout"]]
    require(tab["result"] == "COMPLETE" and not tab.get("unresolved")
            and tab["source"] == "process-memory" and tab["items"], "INCOMPLETE_HISTORY")
    cells = ["E"] * (n*n)
    for it in tab["items"]:
        r, c, w, h = (it[k] for k in ("row", "column", "width", "height"))
        require(number(w, 1, 2) and number(h, 1, 4) and number(r, 1, n-h+1)
                and number(c, 1, n-w+1), "HISTORY_RECTANGLE")
        for y in range(r-1, r-1+h):
            for x in range(c-1, c-1+w):
                require(cells[y*n+x] == "E", "HISTORY_OVERLAP")
                cells[y*n+x] = "O"
    require(cells.count("O") == tab["occupied"], "HISTORY_COUNT")
    return "".join(cells)


def prepare(request):
    fields(request, ["capture", "settings", "pages", "modifier", "mode"], ["history", "confirmation"])
    args = settings(load_private(request["settings"]))
    require(request["mode"] in ("PLAN", "APPLY") and request["modifier"] in ("CTRL", "WIN_AS_CTRL"))
    args.update(mode=request["mode"], modifier=request["modifier"], pages=[])
    if request["mode"] == "APPLY":
        require(request.get("confirmation") == "STORE_NON_QUEST", "STORE_AUTHORIZATION")
        args["confirmation"] = request["confirmation"]
    history = {}
    if "history" in request:
        s = load_private(request["history"])
        require(s["tabCount"] == args["tabCount"] and
                [t["index"] for t in s["tabs"]] == list(range(1, args["tabCount"]+1)), "HISTORY_ORDER")
        history = {t["index"]: t for t in s["tabs"]}
    seen = set()
    require(isinstance(request["pages"], list) and request["pages"])
    for page in request["pages"]:
        fields(page, ["tab", "layout"])
        i = page["tab"]
        require(number(i, 1, args["tabCount"]) and i not in seen and
                page["layout"] in ("NORMAL", "QUAD"), "INVALID_PAGE")
        seen.add(i)
        if history:
            require(history[i]["layout"] == page["layout"], "HISTORY_LAYOUT")
        args["pages"].append(dict(page, mask=history_mask(history[i]) if history else ""))
    if history:
        args["history"] = [
            dict(tab=i, layout=t["layout"], mask=history_mask(t),
                 keys=[it["metadataKey"] for it in t["items"]])
            for i, t in history.items() if t["layout"] in ("NORMAL", "QUAD")
            and t["result"] == "COMPLETE" and not t.get("unresolved")
            and t["source"] == "process-memory" and t["items"]
        ]
    return args


def main():
    req = read_input(sys.stdin.buffer)
    if sys.argv[1:] == ["collect"]:
        fields(req, ["output"], ["settings", "observations"])
        require(("settings" in req) != ("observations" in req))
        if "observations" in req:
            req["settings"] = capture_settings(req["observations"])
        profile = settings(req["settings"])
        path = Path(req["output"]).expanduser()
        require(path.is_absolute() and path.parent.is_dir())
        with os.fdopen(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "w") as f:
            json.dump(req["settings"], f)
        print(json.dumps(dict(path=str(path), routes=profile["routes"])))
        return
    import poe2_ui as ui
    import poe2_stream as stream
    if "profile" in req:
        fields(req, ["profile", "capture", "mode"], ["confirmation"])
        defaults = load_private(req.pop("profile"))
        fields(defaults, ["settings", "pages", "modifier"], ["history"])
        req.update(defaults)
    args = prepare(req)
    _, inputs, rule, created = ui.bind_capture(ACTION, args, req["capture"])
    ui.check_catalog(ACTION, rule, created)

    def progress(event, ref):
        if event["type"] == "action.poe2.stash-organize":
            print(json.dumps(dict(invocationId=ref, progress=event["payload"])), file=sys.stderr, flush=True)

    report = stream.invoke(ACTION, inputs, reviewed_rule=rule, on_event=progress,
                           on_accepted=lambda ref, *_: print(ref, file=sys.stderr, flush=True))
    result = report["output"]
    require(result["processId"] == inputs["expectedProcessId"] and
            result["result"] == ("PLAN" if inputs["mode"] == "PLAN" else "BAG_VERIFIED")
            and result["sent"] == (0 if inputs["mode"] == "PLAN" else len(result["moves"])), "STORE_RESULT")
    print(json.dumps(dict(invocationId=report["invocationId"], output=result)))


if __name__ == "__main__":
    try:
        main()
    except (StateError, ValueError, OSError, KeyError, TypeError) as exc:
        sys.exit("Stash organize stopped: " + str(exc))
