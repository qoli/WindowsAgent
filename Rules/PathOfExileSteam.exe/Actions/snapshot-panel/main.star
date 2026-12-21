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

def tab_center(index):
    return 139+(index-1)*63//2

def regions(verify, panel_only, tab):
    if panel_only:
        return {k: BASE[k] for k in ["TITLE", "ORB"]}
    boxes = dict(BASE)
    if not verify or verify in ["NORMAL", "QUAD"]:
        boxes.update(GRID)
    if not verify:
        boxes.update(SPECIAL)
    elif verify in SPECIAL:
        boxes["INDEX"] = (884, 116, 32, 776)
        boxes[verify] = SPECIAL[verify]
    if tab:
        # Read both possible bottom-rail scanlines and all selectors.
        bottom = tab_center(tab["count"])+19
        boxes["INDEX"] = (884, 116, 32, (bottom-116+4)//4*4)
        if "RIGHT" in boxes:
            center = tab_center(tab["index"])
            boxes["ICON"] = (916, (center-7)//4*4, 20, 20)
    return boxes

def read_panel(boxes):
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

def rail(pixels, stride, y):
    for dx in range(8, 32, 4):
        if not brass(pixels[(y-116)*stride+dx]):
            return False
    return True

def index_rows(pixels, stride, limit):
    if not rail(pixels, stride, 120):
        return 0, 0, "TOP_RAIL", 0
    selected, gap = 0, 0
    for i in range(limit):
        center = tab_center(i+1)
        if not gap and not brass(pixels[(center-116)*stride+3]):
            # Continue for diagnostics only. A broken rail cannot authorize a page.
            gap = i+1
        # Fire can show through the index gutter. Both halves of the
        # opaque selector have bright strokes even over a dark background.
        lit, upper, lower = 0, 0, 0
        for y in range(center-4, center+5, 2):
            for x in range(11, 27):
                p = pixels[(y-116)*stride+x]
                if p//65536 > 95 and p//65536 - p%256 > 18:
                    lit += 1
                    if p//65536 >= 165:
                        if y < center:
                            upper += 1
                        elif y > center:
                            lower += 1
        # The dark channel between the two strokes excludes solid bright flames.
        dark = 0
        for x in range(15, 21):
            if pixels[(center-116)*stride+x]//65536 < 75:
                dark += 1
        if lit >= 35 and upper >= 3 and lower >= 3 and dark >= 5:
            if selected:
                return selected, 0, "DUPLICATE_SELECTOR", i+1
            selected = i+1
        if rail(pixels, stride, center+18) or rail(pixels, stride, center+19):
            return selected, i+1, "SIDE_RAIL" if gap else ("OK" if selected else "NO_SELECTOR"), gap
    return selected, 0, "SIDE_RAIL" if gap else "BOTTOM_RAIL", gap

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

def gem_rows(samples):
    # The list clips at both ends. Only a complete band of slot dividers
    # gives a centre. A level label consumes the 43 px difference in pitch.
    dividers = [samples["GEM%d" % i] for i in range(11)]
    rows, start = [], 0
    for y in range(255, 997):
        hits = 0
        if y < 996:
            k = (y-252)*4+3
            for strip in dividers:
                red = strip[k]//65536
                if red > 60 and red-strip[k-1]//65536 > 36:
                    hits += 1
        if hits >= 9:
            if not start:
                start = y
        elif start:
            # Subpixel scrolling can cost one scanline. At a clipped
            # boundary the shorter band cannot prove a complete slot.
            if y-start == 61 or (y-start == 60 and start > 255 and y < 996):
                center = start+29
                if rows and center-rows[-1] not in [63, 64, 65, 106, 107, 108]:
                    return job.fail(code="SNAPSHOT_GEM_ROWS", message="Unexpected gem row pitch")
                rows.append(center)
            elif y-start > 61 or (start != 255 and y != 996):
                return job.fail(code="SNAPSHOT_GEM_ROWS", message="Incomplete interior gem row")
            start = 0
    if not rows:
        return job.fail(code="SNAPSHOT_GEM_ROWS", message="No complete gem row")
    return rows

def quad_mark(samples, selected):
    center = tab_center(selected)
    if "ICON" in samples:
        sidebar, stride = samples["ICON"], 20
        icon = (center-(center-7)//4*4)*stride
    else:
        sidebar, stride = samples["INDEX"], 52
        icon = (center-116)*stride + (916-884)
    for dy in [-5, 4]:
        for dx in [8, 17]:
            gold = 0
            for y in range(dy-2, dy+3):
                for x in range(dx-2, dx+3):
                    p = sidebar[icon+y*stride+x]
                    r, g, b = p//65536, p//256%256, p%256
                    if min(r, g) >= 115 and abs(r-g) < 40 and min(r, g)-b > 55:
                        gold += 1
            if gold < 20:
                return False
    # Four squares have a narrow cross through their centre. A solid
    # yellow tab or the premium diamond is not a Quad tab.
    for x in [8, 17]:
        if min([sidebar[icon+dy*stride+x]//256%256 for dy in [-1, 0, 1]]) > 112:
            return False
    for y in [-5, 4]:
        if sidebar[icon+y*stride+13]//256%256 > 112:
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
    if selected and quad_mark(samples, selected):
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

def hud_mode(orb):
    # Both layouts have red life on the left. Only the controller has
    # mana on the right of this same orb. Ignore the divider and rim.
    life, red, blue = 0, 0, 0
    for i, v in enumerate(orb):
        r, g, b = v//65536, v//256%256, v%256
        if r > max(g, b)+28:
            life += 1
            if i%152 >= 108:
                red += 1
        elif i%152 >= 108 and b > max(r, g)+25:
            blue += 1
    if life >= 520:
        if red >= 280:
            return "KEYBOARD"
        if blue >= 280:
            return "CONTROLLER"
    return "UNKNOWN"

def guild_tabs(strip):
    # Horizontal green tabs, each separated by a gutter. Require both ends
    # of the centred strip and the gold + button past its final tab.
    starts, start = [], -1
    for i in range(848):
        p = strip[8*848+i]
        r, g, b = p//65536, p//256%256, p%256
        if g > 95 and g > r+12 and b < 25:
            if start < 0:
                start = i
        elif start >= 0:
            if abs(i-start-64) > 2 or (starts and abs(start-starts[-1]-80) > 2):
                return job.fail(code="GUILD_TAB_WIDTH", message="Incomplete horizontal tabs")
            starts.append(start)
            start = -1
    if start >= 0 or not starts or abs(starts[0]+starts[-1]+64-848) > 4 or starts[-1]+100 >= 848:
        return job.fail(code="GUILD_TAB_RANGE", message="Unbounded guild tabs")
    plus = starts[-1]+95
    for dx, dy in [(0, -10), (0, 10), (-10, 0), (10, 0), (0, 0)]:
        p = strip[(15+dy)*848+plus+dx]
        if p//65536 < 200 or p//256%256 < 140 or p%256 > 190:
            return job.fail(code="GUILD_TAB_END", message="Missing add-tab marker")
    active = []
    for n, left in enumerate(starts):
        # Both lower shoulders brighten on the selected tab.
        levels = [strip[32*848+left+x]//256%256 for x in [8, 12, 50, 54]]
        if min(levels) >= 155:
            active.append(n+1)
        elif min(levels) < 90 or max(levels) > 130:
            return job.fail(code="GUILD_TAB_STATE", message="Unclear tab %d" % (n+1))
    if len(active) != 1:
        return job.fail(code="GUILD_TAB_SELECTION", message="Expected one guild selection")
    return active[0], len(starts)

def guild_panel(tab, verify):
    boxes = dict(GRID, TITLE=BASE["TITLE"], TABS=(20, 128, 848, 36))
    pid, stamp, samples = read_panel(boxes)
    pixels = samples["TITLE"]
    # 公會倉庫 puts 會 and 倉 where the personal title shows 倉 and 庫.
    if (title(pixels) != "UNKNOWN" or dark(pixels, 418, 92) < 17 or dark(pixels, 418, 98) < 17 or
        dark(pixels, 418, 104) < 13 or dark(pixels, 449, 93) < 13 or dark(pixels, 449, 96) < 13 or
        dark(pixels, 449, 105) > 6):
        return job.fail(code="SNAPSHOT_STASH_KIND_CHANGED", message="Expected keyboard guild stash title")
    selected, count = guild_tabs(samples["TABS"])
    if tab and (selected != tab["index"] or count != tab["count"]):
        return job.fail(code="SNAPSHOT_TAB_CHANGED", message="Guild tab %d/%d" % (selected, count))
    kind, section = layout(samples, 0, verify)
    return dict(processId=pid, capturedAt=stamp, panel="STASH", stashKind="GUILD", inputMode="KEYBOARD",
                selected=selected, tabCount=count, layout=kind, section=section)

def main(ctx):
    verify = ctx.inputs.get("verifyLayout")
    panel_only = ctx.inputs.get("verifyPanel")
    tab = ctx.inputs.get("expectedTab")
    if tab and tab["index"] > tab["count"]:
        return job.fail(code="SNAPSHOT_TAB_RANGE", message="Selected row outside pinned list")
    if ctx.inputs.get("stashKind") == "GUILD":
        return guild_panel(tab, verify)
    boxes = regions(verify, panel_only, tab)
    viewport = ctx.inputs.get("gemViewport")
    if viewport:
        boxes.pop("GEMS_VISIBLE")
        for i in range(11):
            boxes["GEM%d" % i] = (100+i*64, 252, 4, 744)
    pid, stamp, samples = read_panel(boxes)
    panel = title(samples["TITLE"])
    selected, count, kind, section = 0, 0, "NONE", 0
    mode = "KEYBOARD" if panel in ["CHARACTER", "STASH"] else "UNKNOWN"
    if panel == "NONE":
        mode = hud_mode(samples["ORB"])
        panel = "HUD" if mode != "UNKNOWN" else "UNKNOWN"
    if (panel_only and panel != panel_only) or (tab and panel != "STASH"):
        return job.fail(code="SNAPSHOT_PANEL_MISMATCH", message="Unexpected panel")
    if panel == "STASH":
        sidebar = samples["INDEX"]
        stride = boxes["INDEX"][2]
        selected, count, reason, row = index_rows(sidebar, stride, tab["count"] if tab else 24)
        if tab:
            if ctx.inputs.get("probeSideRail") and reason == "SIDE_RAIL" and selected == tab["index"] and not count:
                return dict(processId=pid, capturedAt=stamp, panel="UNKNOWN", inputMode="UNKNOWN",
                            layout="NONE", section=0, selected=0, tabCount=0, obstructedRow=row)
            if reason == "OK":
                if count != tab["count"]:
                    reason = "TAB_COUNT"
                elif selected != tab["index"]:
                    reason = "WRONG_SELECTOR"
            if reason != "OK":
                detail = "reason=%s expected=%d/%d selected=%d count=%d row=%d at=%s" % (
                    reason, tab["index"], tab["count"], selected, count, row, stamp)
                return job.fail(code="SNAPSHOT_TAB_CHANGED", message=detail)
        elif reason != "OK" and not (reason == "TOP_RAIL" and verify in ["NORMAL", "QUAD"]):
            return job.fail(code="SNAPSHOT_TABS", message="reason=%s selected=%d count=%d row=%d" % (reason, selected, count, row))
        if viewport:
            rows = gem_rows(samples)
            kind = "GEMS_VISIBLE"
        else:
            kind, section = layout(samples, selected, verify)
    result = {"processId": pid, "capturedAt": stamp, "panel": panel, "inputMode": mode,
              "selected": selected, "tabCount": count, "layout": kind, "section": section}
    if viewport:
        result["gemRows"] = rows
    return result
