# Fixed native bounds. The first three boxes verify the HUD, panel and
# selectors. The narrow two-line button rows each map to one reference row.
BASE = {
    "TITLE": (396, 76, 96, 32),
    "ORB": (60, 1300, 152, 8),
    "INDEX": (884, 116, 52, 776),
}
GRID = {
    "RIGHT": (856, 168, 8, 840),
    "LEFT": (24, 168, 4, 840),
    "TOP": (56, 172, 776, 4),
}
SPECIAL = {
    "CURRENCY": (200, 832, 488, 4),
    "GEMS_VISIBLE": (100, 320, 644, 4),
    "FRAGMENTS": (204, 193, 484, 2),
    "SOCKETABLES": (264, 177, 364, 2),
    "WAYSTONES": (116, 205, 656, 2),
}

def read_panel(verify):
    boxes = dict(BASE)
    if not verify or verify in ["NORMAL", "QUAD"]:
        boxes.update(GRID)
    if not verify:
        boxes.update(SPECIAL)
    elif verify in SPECIAL:
        boxes["INDEX"] = (884, 116, 32, 776)
        boxes[verify] = SPECIAL[verify]
    refs = [{"x": x*3//4, "y": (y*3+3)//4, "w": w*3//4, "h": h*3//4} for x, y, w, h in boxes.values()]
    s = observer.screen.read_regions(regions=refs, sampling="native")
    f, regions = s["frame"], s["regions"]
    fg = f["foreground"]
    if fg["executableName"].lower() != "pathofexilesteam.exe" or not fg["processId"]:
        return job.fail(code="SNAPSHOT_PROCESS", message="Steam foreground changed")
    if (f["width"], f["height"]) != (2560, 1440) or s["sampling"] != "native":
        return job.fail(code="SNAPSHOT_PROFILE", message="Expected native 2560x1440")
    if len(regions) != len(boxes):
        return job.fail(code="SNAPSHOT_REGION", message="Incomplete panel batch")
    pixels = {}
    for name, part in zip(boxes.keys(), regions):
        b, im = part["physicalRegion"], part["image"]
        x, y, w, h = boxes[name]
        if (b["left"], b["top"], b["width"], b["height"]) != boxes[name]:
            return job.fail(code="SNAPSHOT_REGION", message="Unexpected bounds for "+name)
        if im["encoding"] != "rgb24-packed" or im["width"] != w or im["height"] != h or len(im["pixels"]) != w*h:
            return job.fail(code="SNAPSHOT_PIXELS", message="Invalid pixels for "+name)
        pixels[name] = im["pixels"]
    return fg["processId"], f["capturedAt"], pixels

def dark(pixels, x, y):
    n = 0
    for i in range((y-76)*96+x-396, (y-76)*96+x-375):
        if pixels[i]//65536 < 90:
            n += 1
    return n

def title(pixels):
    gold = 0
    for p in pixels[:192]:
        if p//65536 >= 190 and p//65536-p%256 >= 24:
            gold += 1
    if gold < 150:
        return "NONE"
    # 角色: horizontal strokes across the first character. 倉庫: bars in the second.
    if dark(pixels, 418, 90) >= 17 and dark(pixels, 418, 102) >= 17 and dark(pixels, 449, 105) < 7:
        return "CHARACTER"
    if dark(pixels, 418, 93) >= 13 and dark(pixels, 449, 94) >= 14 and dark(pixels, 449, 105) >= 17:
        return "STASH"
    return "UNKNOWN"

def brass(p):
    r, g, b = p//65536, p//256%256, p%256
    return r >= 85 and r <= 185 and r-g >= 10 and r-g <= 42 and g-b >= 12 and g-b <= 66

def rail(pixels, y):
    stride = len(pixels)//776
    for dx in range(8, 32, 4):
        if not brass(pixels[(y-116)*stride+dx]):
            return False
    return True

def index_rows(pixels):
    stride = len(pixels)//776
    if not rail(pixels, 120):
        return 0, 0
    selected = 0
    for i in range(24):
        center = 139+i*63//2
        if not brass(pixels[(center-116)*stride+3]):
            return 0, 0
        lit = 0
        for y in range(center-4, center+5, 2):
            for x in range(11, 27):
                p = pixels[(y-116)*stride+x]
                if p//65536 > 95 and p//65536 - p%256 > 18:
                    lit += 1
        if lit >= 35:
            if selected:
                return 0, 0
            selected = i+1
        if rail(pixels, center+18) or rail(pixels, center+19):
            return selected, i+1
    return 0, 0

def gem_dividers(row):
    found = 0
    for x in range(103-100, 103-100+64*11, 64):
        n = 0
        for i in range(x, 644*4, 644):
            if row[i]//65536 > 60 and row[i]//65536 - row[i-1]//65536 > 32:
                n += 1
        if n >= 3:
            found += 1
    return found

def quad_mark(sidebar, selected):
    # All icon columns share the index frame. Only inspect the chosen row.
    center = 139+(selected-1)*63//2
    icon = (center-116)*52 + (916-884)
    for dy in [-5, 4]:
        for dx in [8, 17]:
            gold = 0
            for y in range(dy-2, dy+3):
                for x in range(dx-2, dx+3):
                    p = sidebar[icon+y*52+x]
                    r, g, b = p//65536, p//256%256, p%256
                    if min(r, g) >= 115 and abs(r-g) < 40 and min(r, g)-b > 55:
                        gold += 1
            if gold < 20:
                return False
    # Four squares have a narrow cross through their centre. A solid
    # yellow tab or the premium diamond is not a Quad tab.
    for x in [8, 17]:
        if min([sidebar[icon+dy*52+x]//256%256 for dy in [-1, 0, 1]]) > 112:
            return False
    for y in [-5, 4]:
        if sidebar[icon+y*52+13]//256%256 > 112:
            return False
    return True

def rails(pixels, start, along, across):
    # Record positions, not the number of lines in an item-bearing row.
    shared, intermediate = {}, {}
    for n in range(1, 24):
        hits = 0
        for k in range(4):
            i = start+n*35*along+k*across
            g = pixels[i]//256%256
            if g >= 43 and pixels[i]//65536 > g+4 and g-pixels[i-along]//256%256 > 32:
                hits += 1
        if hits >= 3:
            if n%2:
                intermediate[n] = True
            else:
                shared[n] = True
    return shared, intermediate

def grid_type(samples, selected):
    right = samples["RIGHT"]
    # Independent of frame colour and of the number of occupied cells.
    # Sample the gold perimeter and the gap immediately outside it.
    anchored = 0
    for y in range(16, 840, 35):
        rim, gap = right[8*y+6], right[8*y+7]
        g = rim//256%256
        if g >= 43 and rim//65536 > g+4 and max(gap//65536, gap//256%256, gap%256) <= 12:
            anchored += 1
    if anchored < 20:
        return ""
    if selected and quad_mark(samples["INDEX"], selected):
        return "QUAD"
    # Corroborate pitch across perpendicular edges for ordinary tabs
    # and standalone scans with the tab list closed. A wide or tall item
    # can hide the intermediate lines on one edge.
    ys, halves = rails(right, 0, 8, 1)
    more, other = rails(samples["LEFT"], 0, 4, 1)
    ys.update(more)
    halves.update(other)
    xs, mids = rails(samples["TOP"], 22-56, 1, 776)
    if len(halves) >= 8 or len(mids) >= 8:
        return "QUAD"
    if len(halves) <= 1 and len(mids) <= 1 and len(ys) >= 2 and len(xs) >= 5:
        return "NORMAL"
    return "UNSUPPORTED"

def selected_section(row, centers, left, width):
    matches = []
    for i, x in enumerate(centers):
        # A gold rail across every button, a brighter one on the selection.
        rail = [row[width+x-left+dx] for dx in (-14, 0, 14)]
        if not all([p//65536 >= 145 and p//65536-p%256 >= 35 for p in rail]):
            return 0
        if all([p//65536 >= 210 for p in rail]):
            matches.append(i+1)
    return matches[0] if len(matches) == 1 else 0

def layout(samples, selected, verify):
    if not verify or verify in ["NORMAL", "QUAD"]:
        grid = grid_type(samples, selected)
        if verify and grid != verify:
            return job.fail(code="SNAPSHOT_LAYOUT_CHANGED", message="Requested grid does not match the selected page")
        if grid:
            return grid, 0
    if "CURRENCY" in samples:
        row = samples["CURRENCY"]
        if all([row[x-200]//65536 >= 145 and row[976+x-200]//65536 <= 35 for x in range(201, 688, 81)]):
            return "CURRENCY", 0
    if "GEMS_VISIBLE" in samples and gem_dividers(samples["GEMS_VISIBLE"]) >= 9:
        return "GEMS_VISIBLE", 0
    for key, centers in [("FRAGMENTS", [218, 445, 670]), ("SOCKETABLES", [279, 362, 445, 528, 610])]:
        if key in samples:
            active = selected_section(samples[key], centers, SPECIAL[key][0], SPECIAL[key][2])
            if active:
                return key, active
    if "WAYSTONES" in samples:
        row = samples["WAYSTONES"]
        if all([row[x-116]//65536 < 45 and row[656+x-116]//65536 >= 140
                for x in [116, 210, 303, 397, 491, 584, 678, 771]]):
            return "WAYSTONES", 1
    if verify:
        return job.fail(code="SNAPSHOT_LAYOUT_CHANGED", message="Missing page signature during verification")
    return "UNSUPPORTED", 0

def main(ctx):
    verify = ctx.inputs.get("verifyLayout")
    pid, stamp, samples = read_panel(verify)
    panel = title(samples["TITLE"])
    selected, count, kind, section = 0, 0, "NONE", 0
    if panel == "NONE":
        red = len([v for v in samples["ORB"] if v//65536 > max(v//256%256, v%256)+28])
        panel = "HUD" if red >= 520 else "UNKNOWN"
    if panel == "STASH":
        sidebar = samples["INDEX"]
        selected, count = index_rows(sidebar)
        if not selected and (verify not in ["NORMAL", "QUAD"] or rail(sidebar, 120)):
            return job.fail(code="SNAPSHOT_TABS", message="Require a visible pinned stash list and one selected row")
        kind, section = layout(samples, selected, verify)
    return {"processId": pid, "capturedAt": stamp, "panel": panel,
            "selected": selected, "tabCount": count, "layout": kind, "section": section}
